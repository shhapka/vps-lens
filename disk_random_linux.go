package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	random "math/rand/v2"
	"os"
	"slices"
	"time"
)

const (
	randomBlockBytes = 4 << 10
	randomOperations = 256
	randomTimeBudget = 3 * time.Second
)

type randomDiskResult struct {
	BlockBytes  int     `json:"block_bytes"`
	Operations  int     `json:"operations"`
	IOPS        float64 `json:"iops"`
	P50MS       float64 `json:"p50_ms"`
	P95MS       float64 `json:"p95_ms"`
	P99MS       float64 `json:"p99_ms"`
	CacheAdvice string  `json:"cache_advice,omitempty"`
	Sync        bool    `json:"sync,omitempty"`
}

func benchmarkRandomDisk(ctx context.Context, file *os.File, fileBytes int, result *diskResult, update progressUpdate) error {
	// The same unique block offsets make repeated runs comparable.
	rng := random.New(random.NewPCG(21, 64))
	blocks := rng.Perm(fileBytes / randomBlockBytes)[:randomOperations]
	buffer := make([]byte, randomBlockBytes)
	update.phase("Случайное чтение 4 КиБ")
	advice := discardFileCache(file)
	read, readErr := measureRandomIO(ctx, blocks, func(_ int, offset int64) error {
		_, err := file.ReadAt(buffer, offset)
		return err
	})
	if read != nil {
		read.CacheAdvice = advice
		result.RandomRead = read
	}
	if readErr != nil {
		readErr = fmt.Errorf("случайное чтение: %w", readErr)
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(readErr, err)
	}

	data := make([]byte, len(blocks)*randomBlockBytes)
	update.phase("Случайная запись 4 КиБ")
	if _, err := rand.Read(data); err != nil {
		return errors.Join(readErr, fmt.Errorf("подготовка случайной записи: %w", err))
	}
	write, writeErr := measureRandomIO(ctx, blocks, func(index int, offset int64) error {
		start := index * randomBlockBytes
		if _, err := file.WriteAt(data[start:start+randomBlockBytes], offset); err != nil {
			return err
		}
		return file.Sync()
	})
	if write != nil {
		write.Sync = true
		result.RandomWrite = write
	}
	if writeErr != nil {
		writeErr = fmt.Errorf("случайная запись: %w", writeErr)
	}
	return errors.Join(readErr, writeErr)
}

func measureRandomIO(ctx context.Context, blocks []int, operation func(int, int64) error) (*randomDiskResult, error) {
	latencies := make([]time.Duration, 0, len(blocks))
	started := time.Now()
	var err error
	for i, block := range blocks {
		if err = ctx.Err(); err != nil || time.Since(started) >= randomTimeBudget {
			break
		}
		begin := time.Now()
		if err = operation(i, int64(block)*randomBlockBytes); err != nil {
			break
		}
		latencies = append(latencies, time.Since(begin))
	}
	elapsed := max(time.Since(started), time.Nanosecond)
	if len(latencies) == 0 {
		return nil, err
	}
	slices.Sort(latencies)
	n := len(latencies)
	return &randomDiskResult{
		BlockBytes: randomBlockBytes,
		Operations: n,
		IOPS:       float64(n) / elapsed.Seconds(),
		P50MS:      milliseconds(latencies[(n*50+99)/100-1]),
		P95MS:      milliseconds(latencies[(n*95+99)/100-1]),
		P99MS:      milliseconds(latencies[(n*99+99)/100-1]),
	}, err
}
