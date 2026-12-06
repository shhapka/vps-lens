// Package long runs the extended monitoring phase: periodic CPU samples (noisy neighbours)
// and a mini-smokeping to a few targets, summarized per interval.
package long

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/shhapka/vps-lens/internal/tested/cpubench"
	"github.com/shhapka/vps-lens/internal/tested/netbench"
	"github.com/shhapka/vps-lens/internal/tested/stats"
)

// Options for the long phase.
type Options struct {
	Duration  time.Duration
	CPUEvery  time.Duration
	CPUBurst  time.Duration
	PingEvery time.Duration
	Targets   []netbench.Target
	Progress  func(string)
}

// CPUSample is one short single-thread burst.
type CPUSample struct {
	T     float64 `json:"t_sec"`
	Rate  float64 `json:"ops_s"`
	Steal float64 `json:"steal_pct"`
}

// PingPoint is a single probe; RTT < 0 means lost.
type PingPoint struct {
	T   float64 `json:"t_sec"`
	RTT float64 `json:"rtt_ms"`
}

// TargetSummary summarizes the smokeping series of one target.
type TargetSummary struct {
	ID         string  `json:"id"`
	City       string  `json:"city"`
	Sent       int     `json:"sent"`
	LossPct    float64 `json:"loss_pct"`
	P50        float64 `json:"p50_ms"`
	P95        float64 `json:"p95_ms"`
	P99        float64 `json:"p99_ms"`
	Max        float64 `json:"max_ms"`
	Jitter     float64 `json:"jitter_ms"`
	Spikes     int     `json:"spikes"`
	LossBursts int     `json:"loss_bursts"`
}

// IntervalTarget is per-interval ping stats.
type IntervalTarget struct {
	ID      string  `json:"id"`
	P50     float64 `json:"p50_ms"`
	P95     float64 `json:"p95_ms"`
	Max     float64 `json:"max_ms"`
	LossPct float64 `json:"loss_pct"`
	Jitter  float64 `json:"jitter_ms"`
}

// Interval aggregates one time bucket.
type Interval struct {
	From     float64          `json:"from_sec"`
	To       float64          `json:"to_sec"`
	CPUAvg   float64          `json:"cpu_ops_avg"`
	CPUMin   float64          `json:"cpu_ops_min"`
	StealAvg float64          `json:"steal_avg_pct"`
	StealMax float64          `json:"steal_max_pct"`
	Targets  []IntervalTarget `json:"targets"`
}

// Event is a notable anomaly.
type Event struct {
	T      float64 `json:"t_sec"`
	Kind   string  `json:"kind"` // cpu_drop, steal_spike, rtt_spike, loss_burst
	Target string  `json:"target,omitempty"`
	Value  float64 `json:"value"`
	Detail string  `json:"detail"`
}

// Result is the Long section.
type Result struct {
	Seconds   float64                `json:"seconds"`
	BucketSec float64                `json:"bucket_sec"`
	CPUMedian float64                `json:"cpu_ops_median"`
	CPUMin    float64                `json:"cpu_ops_min"`
	CPUCV     float64                `json:"cpu_cv_pct"`
	StealAvg  float64                `json:"steal_avg_pct"`
	StealMax  float64                `json:"steal_max_pct"`
	Targets   []TargetSummary        `json:"targets"`
	Intervals []Interval             `json:"intervals"`
	Events    []Event                `json:"events"`
	CPU       []CPUSample            `json:"cpu_samples"`
	Pings     map[string][]PingPoint `json:"ping_samples"`
}

// BucketFor picks the summary interval length for a duration.
func BucketFor(d time.Duration) time.Duration {
	switch {
	case d <= 15*time.Minute:
		return time.Minute
	case d <= 2*time.Hour+time.Minute:
		return 10 * time.Minute
	}
	return 30 * time.Minute
}

// Run executes the long phase until Duration elapses or ctx is cancelled.
func Run(ctx context.Context, o Options) *Result {
	if o.CPUEvery == 0 {
		o.CPUEvery = 30 * time.Second
	}
	if o.CPUBurst == 0 {
		o.CPUBurst = 2 * time.Second
	}
	if o.PingEvery == 0 {
		o.PingEvery = time.Second
	}
	p := o.Progress
	if p == nil {
		p = func(string) {}
	}
	ctx, cancel := context.WithTimeout(ctx, o.Duration)
	defer cancel()
	t0 := time.Now()
	res := &Result{Pings: map[string][]PingPoint{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	last := map[string]float64{}
	for _, t := range o.Targets {
		wg.Add(1)
		go func(t netbench.Target) {
			defer wg.Done()
			ip := t.Host
			if a, err := net.DefaultResolver.LookupHost(ctx, t.Host); err == nil && len(a) > 0 {
				ip = a[0]
				for _, x := range a {
					if net.ParseIP(x).To4() != nil {
						ip = x
						break
					}
				}
			}
			port := t.Port
			if port == 0 {
				port = 443
			}
			addr := net.JoinHostPort(ip, strconv.Itoa(port))
			tk := time.NewTicker(o.PingEvery)
			defer tk.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tk.C:
				}
				rtt, err := netbench.TCPPing(ctx, addr, 2*time.Second)
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					rtt = -1
				}
				mu.Lock()
				res.Pings[t.ID] = append(res.Pings[t.ID], PingPoint{T: stats.Round(time.Since(t0).Seconds(), 1), RTT: stats.Round(rtt, 2)})
				last[t.ID] = rtt
				mu.Unlock()
			}
		}(t)
	}
	primes := cpubench.Workloads[2]
	for ctx.Err() == nil {
		r := cpubench.Exec(ctx, primes, 1, o.CPUBurst, 500*time.Millisecond, false, nil)
		if ctx.Err() != nil {
			break
		}
		el := time.Since(t0)
		mu.Lock()
		res.CPU = append(res.CPU, CPUSample{T: stats.Round(el.Seconds(), 1), Rate: r.Rate, Steal: r.StealPct})
		msg := fmt.Sprintf("long %s/%s · cpu %.0f ops/s steal %.1f%%", fmtDur(el), fmtDur(o.Duration), r.Rate, r.StealPct)
		for _, t := range o.Targets {
			if v, ok := last[t.ID]; ok {
				if v < 0 {
					msg += " · " + t.ID + " lost"
				} else {
					msg += fmt.Sprintf(" · %s %.0fms", t.ID, v)
				}
			}
		}
		mu.Unlock()
		p(msg)
		select {
		case <-ctx.Done():
		case <-time.After(o.CPUEvery - o.CPUBurst):
		}
	}
	wg.Wait()
	res.Seconds = stats.Round(time.Since(t0).Seconds(), 1)
	Analyze(res, o.Targets, BucketFor(o.Duration))
	return res
}

func fmtDur(d time.Duration) string {
	d = d.Round(time.Second)
	if d >= time.Hour {
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

// Analyze fills summaries, intervals and events from raw samples.
func Analyze(res *Result, targets []netbench.Target, bucket time.Duration) {
	res.BucketSec = bucket.Seconds()
	var rates, steals []float64
	for _, c := range res.CPU {
		rates = append(rates, c.Rate)
		steals = append(steals, c.Steal)
	}
	res.CPUMedian = stats.Round(stats.Percentile(rates, 50), 1)
	res.CPUMin, _ = stats.MinMax(rates)
	res.CPUCV = stats.Round(stats.CV(rates), 1)
	res.StealAvg = stats.Round(stats.Mean(steals), 2)
	_, res.StealMax = stats.MinMax(steals)
	res.Events = nil
	for _, c := range res.CPU {
		if res.CPUMedian > 0 && c.Rate < 0.85*res.CPUMedian {
			res.Events = append(res.Events, Event{T: c.T, Kind: "cpu_drop", Value: c.Rate, Detail: fmt.Sprintf("%.0f ops/s (%.0f%% below median)", c.Rate, (1-c.Rate/res.CPUMedian)*100)})
		}
		if c.Steal >= 5 {
			res.Events = append(res.Events, Event{T: c.T, Kind: "steal_spike", Value: c.Steal, Detail: fmt.Sprintf("steal %.1f%%", c.Steal)})
		}
	}
	res.Targets = nil
	for _, t := range targets {
		pts := res.Pings[t.ID]
		ts := TargetSummary{ID: t.ID, City: t.City, Sent: len(pts)}
		var ok []float64
		lost, run := 0, 0
		for _, pt := range pts {
			if pt.RTT < 0 {
				lost++
				run++
				if run == 3 {
					ts.LossBursts++
					res.Events = append(res.Events, Event{T: pt.T, Kind: "loss_burst", Target: t.ID, Value: 3, Detail: "≥3 consecutive probes lost"})
				}
				continue
			}
			run = 0
			ok = append(ok, pt.RTT)
		}
		if len(pts) > 0 {
			ts.LossPct = stats.Round(float64(lost)/float64(len(pts))*100, 2)
		}
		ts.P50 = stats.Round(stats.Percentile(ok, 50), 2)
		ts.P95 = stats.Round(stats.Percentile(ok, 95), 2)
		ts.P99 = stats.Round(stats.Percentile(ok, 99), 2)
		_, ts.Max = stats.MinMax(ok)
		ts.Jitter = stats.Round(stats.Jitter(ok), 2)
		thr := SpikeThreshold(ts.P50)
		for _, pt := range pts {
			if pt.RTT >= 0 && pt.RTT > thr {
				ts.Spikes++
				if ts.Spikes <= 20 {
					res.Events = append(res.Events, Event{T: pt.T, Kind: "rtt_spike", Target: t.ID, Value: pt.RTT, Detail: fmt.Sprintf("%.0f ms (p50 %.0f ms)", pt.RTT, ts.P50)})
				}
			}
		}
		res.Targets = append(res.Targets, ts)
	}
	sort.SliceStable(res.Events, func(i, j int) bool { return res.Events[i].T < res.Events[j].T })
	// intervals
	res.Intervals = nil
	b := bucket.Seconds()
	if res.Seconds <= 0 || b <= 0 {
		return
	}
	for from := 0.0; from < res.Seconds; from += b {
		to := from + b
		iv := Interval{From: from, To: minf(to, res.Seconds)}
		var r, s []float64
		for _, c := range res.CPU {
			if c.T >= from && c.T < to {
				r = append(r, c.Rate)
				s = append(s, c.Steal)
			}
		}
		iv.CPUAvg = stats.Round(stats.Mean(r), 1)
		iv.CPUMin, _ = stats.MinMax(r)
		iv.StealAvg = stats.Round(stats.Mean(s), 2)
		_, iv.StealMax = stats.MinMax(s)
		for _, t := range targets {
			var ok []float64
			sent, lost := 0, 0
			for _, pt := range res.Pings[t.ID] {
				if pt.T < from || pt.T >= to {
					continue
				}
				sent++
				if pt.RTT < 0 {
					lost++
				} else {
					ok = append(ok, pt.RTT)
				}
			}
			it := IntervalTarget{ID: t.ID}
			if sent > 0 {
				it.LossPct = stats.Round(float64(lost)/float64(sent)*100, 1)
			}
			it.P50 = stats.Round(stats.Percentile(ok, 50), 1)
			it.P95 = stats.Round(stats.Percentile(ok, 95), 1)
			_, it.Max = stats.MinMax(ok)
			it.Jitter = stats.Round(stats.Jitter(ok), 1)
			iv.Targets = append(iv.Targets, it)
		}
		res.Intervals = append(res.Intervals, iv)
	}
}

// SpikeThreshold: an RTT is a spike if it exceeds max(2×p50, p50+30 ms).
func SpikeThreshold(p50 float64) float64 {
	a, b := 2*p50, p50+30
	if a > b {
		return a
	}
	return b
}

func minf(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
