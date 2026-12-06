package main

import "time"

type sample struct {
	Bytes      int64   `json:"bytes"`
	DurationMS float64 `json:"duration_ms"`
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
	return float64(s.Bytes) * 8 / (s.DurationMS / 1000) / 1_000_000
}

type report struct {
	SchemaVersion int           `json:"schema_version"`
	Version       string        `json:"version"`
	StartedAt     time.Time     `json:"started_at"`
	CPU           cpuResult     `json:"cpu"`
	Disk          diskResult    `json:"disk"`
	Network       networkResult `json:"network"`
	IP            ipResult      `json:"ip"`
}

func (r report) completedChecks() int {
	completed := 0
	for _, err := range []string{r.CPU.Error, r.Disk.Error, r.Network.Error, r.IP.Error} {
		if err == "" {
			completed++
		}
	}
	return completed
}
