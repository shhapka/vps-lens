package main

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	testedcpu "github.com/shhapka/vps-lens/internal/tested/cpubench"
	testeddisk "github.com/shhapka/vps-lens/internal/tested/disk"
	testedip "github.com/shhapka/vps-lens/internal/tested/ipcheck"
	"github.com/shhapka/vps-lens/internal/tested/netbench"
	"github.com/shhapka/vps-lens/internal/tested/sysinfo"
)

const benchmarkReference = "tested-cli v0.2.9 (4f75656)"

func checkBenchmarkCPU(ctx context.Context, full bool, host *sysinfo.Info, update progressUpdate) cpuResult {
	options := testedcpu.Options{SingleDur: time.Second, MultiDur: 1500 * time.Millisecond, Progress: update.phase}
	if full {
		options.SingleDur, options.MultiDur, options.SustainedDur = 3*time.Second, 4*time.Second, 75*time.Second
	}
	bench := testedcpu.RunSuite(ctx, options)
	result := cpuResult{Model: host.CPUModel, Architecture: runtime.GOARCH, VCPUs: bench.Threads, Benchmark: bench}
	for _, group := range [][]testedcpu.Run{bench.Single, bench.Multi} {
		for _, run := range group {
			if run.Workload == "sha256" && run.Rate > 0 && run.Seconds > 0 {
				result.SHA256 = append(result.SHA256, cpuSample{Workers: run.Threads, sample: throughputSample(run.Rate, run.Seconds, 1e6)})
			}
		}
	}
	if _, ok := cpuTicks(); ok {
		steal := bench.StealAvg
		result.StealPercent = &steal
	}
	if ctx.Err() != nil {
		result.Error = errorMessage(ctx.Err())
	} else if bench.ScoreSingle <= 0 {
		result.Error = "не удалось измерить производительность процессора"
	}
	return result
}

func checkBenchmarkDisk(ctx context.Context, directory string, full bool, ram uint64, update progressUpdate) diskResult {
	dir, _ := testeddisk.PickDir(directory)
	result := diskResult{Directory: dir}
	if absolute, err := filepath.Abs(dir); err == nil {
		result.Directory = absolute
	}
	if ctx.Err() != nil {
		result.Error = errorMessage(ctx.Err())
		return result
	}
	// An exclusive directory keeps the reference engine's temporary file isolated.
	private, err := os.MkdirTemp(result.Directory, ".vps-lens-")
	if err != nil {
		result.Error = errorMessage(err)
		return result
	}
	options := testeddisk.Options{
		Dir: private, TargetBytes: 256 << 20, WriteCap: 6 * time.Second,
		PhaseDur: 1500 * time.Millisecond, Progress: update.phase,
	}
	if full {
		options.AdaptiveRAM, options.TargetBytes = ram, 1<<30
		options.WriteCap, options.PhaseDur, options.Curve = 60*time.Second, 5*time.Second, true
	}
	bench := testeddisk.Run(ctx, options)
	bench.Dir = result.Directory
	result.Benchmark = bench
	result.Error = bench.Error
	if cleanupErr := os.Remove(private); cleanupErr != nil && result.Error == "" {
		result.Error = "удаление каталога замера: " + errorMessage(cleanupErr)
	}
	result.Read, result.Write = diskTransfer(bench.SeqRead), diskTransfer(bench.SeqWrite)
	result.RandomRead, result.RandomWrite = diskLatency(bench.RandRead1), diskLatency(bench.RandWrite1)
	if result.RandomWrite != nil {
		result.RandomWrite.Sync = bench.Mode == "O_DSYNC+fadvise"
	}
	if result.Error == "" && ctx.Err() != nil {
		result.Error = errorMessage(ctx.Err())
	}
	return result
}

func diskTransfer(phase *testeddisk.Phase) *sample {
	if phase == nil || phase.Error != "" || phase.MBps <= 0 || phase.Seconds <= 0 {
		return nil
	}
	result := throughputSample(phase.MBps, phase.Seconds, 1e6)
	return &result
}

func diskLatency(phase *testeddisk.Phase) *randomDiskResult {
	if phase == nil || phase.Error != "" || phase.Ops <= 0 {
		return nil
	}
	return &randomDiskResult{
		BlockBytes: phase.Block, Operations: int(phase.Ops), IOPS: phase.IOPS,
		P50MS: phase.LatP50 / 1000, P95MS: phase.LatP95 / 1000, P99MS: phase.LatP99 / 1000,
	}
}

func throughputSample(rate, seconds, bytesPerUnit float64) sample {
	return sample{Bytes: int64(math.Round(rate * seconds * bytesPerUnit)), DurationMS: seconds * 1000}
}

func checkBenchmarkNetwork(ctx context.Context, full bool, update progressUpdate) networkResult {
	bench := netbench.Suite(ctx, netbench.SuiteOptions{Full: full, Progress: update.phase})
	result := networkFromBenchmark(bench, full)
	if ctx.Err() != nil {
		result.Error = errorMessage(ctx.Err())
	}
	return result
}

func networkFromBenchmark(bench *netbench.Result, full bool) networkResult {
	result := networkResult{Benchmark: bench, Details: &networkDetails{}}
	attemptedDownloads := make(map[string]bool, len(bench.Pings))
	for _, speed := range bench.Speeds {
		probe := downloadResult{Target: speed.City + ", " + speed.CC + " · " + speed.ID, Error: speed.Error}
		if speed.Error == "" && speed.Bytes > 0 && speed.Seconds > 0 && speed.Mbps > 0 {
			mbps := speed.Mbps
			transfer := sample{Bytes: speed.Bytes, DurationMS: speed.Seconds * 1000, MeasuredMbps: &mbps}
			probe.Download = &transfer
		}
		if speed.Dir == "upload" {
			if result.Details.Upload.Target == "" || (result.Details.Upload.Transfer == nil && probe.Download != nil) {
				result.Details.Upload = uploadResult{Target: probe.Target, Transfer: probe.Download, Error: probe.Error}
			}
			continue
		}
		attemptedDownloads[speed.ID] = true
		// Keep the first successful download as the primary route, as the suite orders by RTT.
		if result.Download == nil && probe.Download != nil {
			result.downloadResult = probe
			if speed.IdleRTT > 0 {
				latency := speed.IdleRTT
				result.BaselineRTTMS = &latency
			}
		}
		result.Details.Locations = append(result.Details.Locations, networkLocation{Name: probe.Target, downloadResult: probe})
	}
	if full {
		// Every configured mirror has an RTT result, including DNS failures.
		for _, ping := range bench.Pings {
			if attemptedDownloads[ping.ID] {
				continue
			}
			location := networkLocation{
				Name: ping.City + ", " + ping.CC + " · " + ping.ID,
				downloadResult: downloadResult{
					Target: ping.Host,
					Error:  skippedMirrorReason(ping),
				},
			}
			result.Details.Locations = append(result.Details.Locations, location)
		}
	}
	if result.Download == nil {
		result.Error = "загрузка не завершилась ни на одной выбранной точке"
	}
	return result
}

func skippedMirrorReason(ping netbench.Ping) string {
	if ping.Recv > 0 {
		return "замер загрузки не выполнен"
	}
	if reason, ok := strings.CutPrefix(ping.Error, "dns: "); ok {
		if strings.Contains(strings.ToLower(reason), "timeout") {
			return "тайм-аут DNS · " + reason
		}
		return "ошибка DNS · " + reason
	}
	if ping.Error != "" {
		return "ошибка TCP · " + ping.Error
	}
	if ping.Sent > 0 {
		return "точка не ответила на TCP-подключения"
	}
	return "замер TCP RTT не выполнен"
}

func checkBenchmarkIP(ctx context.Context, full bool, dpi string, update progressUpdate) ipResult {
	if sources := assignedPublicIPs(); len(sources) > 1 {
		return checkAssignedIPs(ctx, sources, testedip.Options{Full: full, DPI: dpi}, update)
	}
	bench := testedip.Run(ctx, testedip.Options{Full: full, DPI: dpi, Progress: update.phase})
	ipv4 := ipProbe{Target: "ipify", Address: bench.IPv4, Family: "IPv4"}
	ipv6 := ipProbe{Target: "ipify", Address: bench.IPv6, Family: "IPv6"}
	primary := ipv4
	if primary.Address == "" {
		primary = ipv6
	}
	if primary.Address == "" {
		primary.Error = "публичный IP не получен"
	}
	if ctx.Err() != nil {
		primary.Error = errorMessage(ctx.Err())
	}
	return ipResult{ipProbe: primary, IPv4: &ipv4, IPv6: &ipv6, Benchmark: bench}
}
