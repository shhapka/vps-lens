package main

import (
	"time"

	testedlong "github.com/shhapka/vps-lens/internal/tested/long"
	"github.com/shhapka/vps-lens/internal/tested/sysinfo"
)

type sample struct {
	Bytes        int64    `json:"bytes"`
	DurationMS   float64  `json:"duration_ms"`
	MeasuredMbps *float64 `json:"measured_mbps,omitempty"`
}

func newSample(bytes int64, elapsed time.Duration) sample {
	return sample{Bytes: bytes, DurationMS: milliseconds(max(elapsed, time.Nanosecond))}
}

func milliseconds(elapsed time.Duration) float64 {
	return float64(elapsed) / float64(time.Millisecond)
}

func (s sample) mibPerSecond() float64 {
	return float64(s.Bytes) / (s.DurationMS / 1000) / (1 << 20)
}

func (s sample) megabitsPerSecond() float64 {
	if s.MeasuredMbps != nil {
		return *s.MeasuredMbps
	}
	return float64(s.Bytes) * 8 / (s.DurationMS / 1000) / 1_000_000
}

type report struct {
	SchemaVersion      int                `json:"schema_version"`
	Version            string             `json:"version"`
	Profile            string             `json:"profile,omitempty"`
	StartedAt          time.Time          `json:"started_at"`
	BenchmarkReference string             `json:"benchmark_reference,omitempty"`
	System             *sysinfo.Info      `json:"system,omitempty"`
	CPU                cpuResult          `json:"cpu,omitzero"`
	Disk               diskResult         `json:"disk,omitzero"`
	Network            networkResult      `json:"network,omitzero"`
	IP                 ipResult           `json:"ip,omitzero"`
	Monitoring         *testedlong.Result `json:"monitoring,omitempty"`
	MonitoringError    string             `json:"monitoring_error,omitempty"`
	Verdict            *runVerdict        `json:"verdict,omitempty"`
	plan               testPlan
}

func (r report) completedChecks() int {
	completed := 0
	for _, test := range []struct {
		choice testChoice
		error  string
	}{{testCPU, r.CPU.Error}, {testDisk, r.Disk.Error}, {testNetwork, r.Network.Error}, {testIP, r.IP.Error}} {
		if r.plan.includes(test.choice) && test.error == "" {
			completed++
		}
	}
	if r.plan.monitor && r.Monitoring != nil && r.MonitoringError == "" {
		completed++
	}
	return completed
}
