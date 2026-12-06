//go:build amd64 || arm64

package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	diskChunkBytes = 1 << 20
	diskTestBytes  = 32 * diskChunkBytes
	fullDiskBytes  = 128 * diskChunkBytes
	fadvDontNeed   = 4 // Linux POSIX_FADV_DONTNEED
)

type diskResult struct {
	Directory       string            `json:"directory"`
	Write           *sample           `json:"write,omitempty"`
	Read            *sample           `json:"read,omitempty"`
	ReadCacheAdvice string            `json:"read_cache_advice,omitempty"`
	RandomRead      *randomDiskResult `json:"random_read,omitempty"`
	RandomWrite     *randomDiskResult `json:"random_write,omitempty"`
	Error           string            `json:"error,omitempty"`
}

func checkDisk(ctx context.Context, directory string, full bool, update progressUpdate) diskResult {
	result := diskResult{Directory: directory}
	if absolute, err := filepath.Abs(directory); err == nil {
		result.Directory = absolute
	}
	if err := benchmarkDisk(ctx, &result, full, update); err != nil {
		result.Error = errorMessage(err)
	}
	return result
}

func benchmarkDisk(ctx context.Context, result *diskResult, full bool, update progressUpdate) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	var space syscall.Statfs_t
	if err := syscall.Statfs(result.Directory, &space); err != nil {
		return fmt.Errorf("не удалось проверить свободное место: %w", err)
	}
	blockBytes := uint64(space.Bsize)
	fileBytes := diskTestBytes
	if full {
		fileBytes = fullDiskBytes
	}
	freeMinimum := uint64(2 * fileBytes)
	if blockBytes == 0 || space.Bavail < (freeMinimum+blockBytes-1)/blockBytes {
		return fmt.Errorf("для теста нужно не меньше %d МиБ свободного места", freeMinimum/diskChunkBytes)
	}

	file, err := os.CreateTemp(result.Directory, ".vps-lens-*")
	if err != nil {
		return fmt.Errorf("не удалось создать временный файл: %w", err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("не удалось закрыть временный файл: %w", closeErr))
		}
		if removeErr := os.Remove(file.Name()); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("не удалось удалить временный файл: %w", removeErr))
		}
	}()

	// Generate distinct, incompressible data outside the timed interval.
	update.phase("Последовательная запись")
	data := make([]byte, diskTestBytes)
	var writeElapsed time.Duration
	for written := 0; written < fileBytes; written += len(data) {
		if _, err := rand.Read(data); err != nil {
			return fmt.Errorf("не удалось подготовить тестовые данные: %w", err)
		}
		writeStart := time.Now()
		for offset := 0; offset < len(data); offset += diskChunkBytes {
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, err := file.Write(data[offset : offset+diskChunkBytes]); err != nil {
				return fmt.Errorf("запись временного файла: %w", err)
			}
		}
		writeElapsed += time.Since(writeStart)
	}
	syncStart := time.Now()
	if err := file.Sync(); err != nil {
		return fmt.Errorf("синхронизация записи: %w", err)
	}
	write := newSample(int64(fileBytes), writeElapsed+time.Since(syncStart))
	result.Write = &write

	update.phase("Последовательное чтение")
	result.ReadCacheAdvice = discardFileCache(file)
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("подготовка к чтению: %w", err)
	}

	readStart := time.Now()
	buffer := data[:diskChunkBytes]
	for offset := 0; offset < fileBytes; offset += len(buffer) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := io.ReadFull(file, buffer); err != nil {
			return fmt.Errorf("чтение временного файла: %w", err)
		}
	}
	read := newSample(int64(fileBytes), time.Since(readStart))
	result.Read = &read
	if full {
		return benchmarkRandomDisk(ctx, file, fileBytes, result, update)
	}
	return nil
}

func discardFileCache(file *os.File) string {
	// This advice applies only to the temporary file. The kernel may keep cached pages.
	_, _, errno := syscall.Syscall6(syscall.SYS_FADVISE64, file.Fd(), 0, 0, fadvDontNeed, 0, 0)
	if errno != 0 {
		return "unavailable"
	}
	return "requested"
}
