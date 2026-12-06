package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	cpuTestDuration = time.Second
	cpuWindows      = 8
	cpuWindow       = cpuTestDuration / cpuWindows
)

type cpuResult struct {
	Model        string      `json:"model,omitempty"`
	Architecture string      `json:"architecture"`
	VCPUs        int         `json:"vcpus"`
	SHA256       []cpuSample `json:"sha256,omitempty"`
	StealPercent *float64    `json:"steal_percent,omitempty"`
	Error        string      `json:"error,omitempty"`
}

type cpuSample struct {
	Workers int `json:"workers"`
	sample
	windows [cpuWindows]int64
}

func checkCPU(ctx context.Context, update progressUpdate) cpuResult {
	result := cpuResult{
		Model:        cpuModel(),
		Architecture: runtime.GOARCH,
		VCPUs:        runtime.NumCPU(),
	}
	before, hasBefore := cpuTicks()
	update.phase("SHA-256 · 1 поток")
	result.SHA256 = append(result.SHA256, benchmarkCPU(ctx, 1))
	workers := min(result.VCPUs, runtime.GOMAXPROCS(0))
	if workers > 1 && ctx.Err() == nil {
		update.phase("SHA-256 · несколько потоков")
		result.SHA256 = append(result.SHA256, benchmarkCPU(ctx, workers))
	}
	if err := ctx.Err(); err != nil {
		result.Error = errorMessage(err)
		return result
	}
	for _, measurement := range result.SHA256 {
		if measurement.Bytes == 0 {
			result.Error = "процессор не успел обработать данные за время замера"
			return result
		}
	}
	if after, ok := cpuTicks(); hasBefore && ok && after.total > before.total && after.steal >= before.steal {
		totalDelta, stealDelta := after.total-before.total, after.steal-before.steal
		if stealDelta <= totalDelta {
			steal := float64(stealDelta) * 100 / float64(totalDelta)
			result.StealPercent = &steal
		}
	}
	return result
}

func benchmarkCPU(ctx context.Context, workers int) cpuSample {
	// Each worker hashes the same in-memory buffer to measure CPU work without disk I/O.
	block := make([]byte, 256<<10)
	started := time.Now()
	deadline := started.Add(cpuTestDuration)
	completed := make(chan [cpuWindows]int64, workers)
	for range workers {
		go func() {
			var windows [cpuWindows]int64
			for ctx.Err() == nil {
				now := time.Now()
				if !now.Before(deadline) {
					break
				}
				sha256.Sum256(block)
				window := int(now.Sub(started) / cpuWindow)
				windows[window] += int64(len(block))
			}
			completed <- windows
		}()
	}
	var bytes int64
	var windows [cpuWindows]int64
	for range workers {
		for i, measured := range <-completed {
			windows[i] += measured
			bytes += measured
		}
	}
	return cpuSample{Workers: workers, sample: newSample(bytes, time.Since(started)), windows: windows}
}

func cpuModel() string {
	file, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	defer file.Close()

	var hardware string
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		key, value, found := strings.Cut(lines.Text(), ":")
		if !found || strings.TrimSpace(value) == "" {
			continue
		}
		switch strings.TrimSpace(key) {
		case "model name":
			return strings.TrimSpace(value)
		case "Hardware", "Processor":
			hardware = strings.TrimSpace(value)
		}
	}
	return hardware
}

type cpuCounters struct {
	total uint64
	steal uint64
}

func cpuTicks() (cpuCounters, bool) {
	file, err := os.Open("/proc/stat")
	if err != nil {
		return cpuCounters{}, false
	}
	defer file.Close()
	lines := bufio.NewScanner(file)
	if !lines.Scan() {
		return cpuCounters{}, false
	}
	fields := strings.Fields(lines.Text())
	if len(fields) < 9 || fields[0] != "cpu" {
		return cpuCounters{}, false
	}
	var result cpuCounters
	// Guest ticks are already included in user/nice and must not be added again.
	for index, field := range fields[1:9] {
		ticks, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return cpuCounters{}, false
		}
		result.total += ticks
		if index == 7 {
			result.steal = ticks
		}
	}
	return result, true
}
