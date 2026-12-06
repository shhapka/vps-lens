//go:build amd64 || arm64

package main

import testeddisk "github.com/shhapka/vps-lens/internal/tested/disk"

type diskResult struct {
	Directory       string             `json:"directory"`
	Write           *sample            `json:"write,omitempty"`
	Read            *sample            `json:"read,omitempty"`
	ReadCacheAdvice string             `json:"read_cache_advice,omitempty"`
	RandomRead      *randomDiskResult  `json:"random_read,omitempty"`
	RandomWrite     *randomDiskResult  `json:"random_write,omitempty"`
	Error           string             `json:"error,omitempty"`
	Benchmark       *testeddisk.Result `json:"benchmarks,omitempty"`
}
