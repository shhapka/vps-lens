package main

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
