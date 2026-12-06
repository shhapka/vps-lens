package main

import (
	"bufio"
	"os"
	"strconv"
	"strings"

	testedcpu "github.com/shhapka/vps-lens/internal/tested/cpubench"
)

type cpuResult struct {
	Model        string            `json:"model,omitempty"`
	Architecture string            `json:"architecture"`
	VCPUs        int               `json:"vcpus"`
	SHA256       []cpuSample       `json:"sha256,omitempty"`
	StealPercent *float64          `json:"steal_percent,omitempty"`
	Error        string            `json:"error,omitempty"`
	Benchmark    *testedcpu.Result `json:"benchmarks,omitempty"`
}

type cpuSample struct {
	Workers int `json:"workers"`
	sample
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
