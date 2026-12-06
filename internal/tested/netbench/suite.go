package netbench

import (
	"context"
	"fmt"
	"time"

	"github.com/shhapka/vps-lens/internal/tested/stats"
)

// SuiteOptions selects quick or full network testing.
type SuiteOptions struct {
	Full     bool
	Targets  []Target // nil = built-in Mirrors
	Speed    *SpeedOptions
	Progress func(string)
}

// Suite runs pings, then download/upload tests with latency-under-load probes.
func Suite(ctx context.Context, o SuiteOptions) *Result {
	p := o.Progress
	if p == nil {
		p = func(string) {}
	}
	ts := o.Targets
	if ts == nil {
		ts = Mirrors
	}
	res := &Result{}
	n := 6
	if o.Full {
		n = 12
	}
	p(fmt.Sprintf("TCP RTT to %d targets", len(ts)))
	res.Pings = PingAll(ctx, ts, n, 200*time.Millisecond)
	idle := map[string]float64{}
	for _, pg := range res.Pings {
		if pg.Recv > 0 {
			idle[pg.ID] = pg.P50
		}
	}
	sorted := Nearest(ts, res.Pings)
	dl, ul := PickSpeedTargets(sorted, idle, o.Full)
	so := SpeedOptions{Streams: 6, Duration: 4 * time.Second, Warmup: time.Second, MaxBytes: 1 << 30, Probe: true}
	if o.Full {
		so = SpeedOptions{Streams: 8, Duration: 7 * time.Second, Warmup: 1500 * time.Millisecond, MaxBytes: 3 << 30, Probe: true}
	}
	if o.Speed != nil {
		so = *o.Speed
	}
	runOne := func(t Target, up bool) Speed {
		dir := "↓"
		if up {
			dir = "↑"
		}
		x := so
		x.IdleRTT = idle[t.ID]
		p(fmt.Sprintf("%s %s %s", dir, t.ID, t.City))
		x.Tick = func(mbps float64, el time.Duration) {
			p(fmt.Sprintf("%s %s %s  %.0f Mbps  %.0fs", dir, t.ID, t.City, mbps, el.Seconds()))
		}
		return Run(ctx, t, up, x)
	}
	for i, t := range dl {
		if ctx.Err() != nil {
			break
		}
		s := runOne(t, false)
		res.Speeds = append(res.Speeds, s)
		if s.Mbps > res.BestDL {
			res.BestDL = s.Mbps
		}
		if i == 0 && s.Error == "" {
			res.BloatMs = s.BloatMs
		}
	}
	for i, t := range ul {
		if ctx.Err() != nil {
			break
		}
		s := runOne(t, true)
		res.Speeds = append(res.Speeds, s)
		if s.Mbps > res.BestUL {
			res.BestUL = s.Mbps
		}
		if i == 0 && s.Error == "" && s.BloatMs > res.BloatMs {
			res.BloatMs = s.BloatMs
		}
	}
	res.BloatMs = stats.Round(res.BloatMs, 1)
	if len(res.Speeds) > 0 {
		res.BloatGrade = BloatGrade(res.BloatMs)
	}
	return res
}

// PickSpeedTargets: quick = nearest mirror + nearest in the other macro-region (RU vs rest)
// + nearest upload sink; full = every reachable mirror both ways.
func PickSpeedTargets(sorted []Target, idle map[string]float64, full bool) (dl, ul []Target) {
	reach := func(t Target) bool { _, ok := idle[t.ID]; return ok }
	if full {
		// every reachable mirror, both directions
		for _, t := range sorted {
			if !reach(t) {
				continue
			}
			if t.DL != "" {
				dl = append(dl, t)
			}
			if t.UL != "" {
				ul = append(ul, t)
			}
		}
		return
	}
	var first *Target
	for i, t := range sorted {
		if reach(t) && t.DL != "" && !t.Anycast {
			first = &sorted[i]
			dl = append(dl, t)
			break
		}
	}
	if first != nil {
		wantRU := first.Region != "RU"
		for _, t := range sorted {
			if reach(t) && t.DL != "" && !t.Anycast && (t.Region == "RU") == wantRU {
				dl = append(dl, t)
				break
			}
		}
	}
	for _, t := range sorted {
		if reach(t) && t.UL != "" {
			ul = append(ul, t)
			break
		}
	}
	if len(dl) == 0 {
		for _, t := range sorted {
			if reach(t) && t.DL != "" {
				dl = append(dl, t)
				break
			}
		}
	}
	return
}

// LongTargets picks up to 4 smokeping targets: the nearest reachable one per region.
func LongTargets(r *Result) []Target {
	byID := map[string]Target{}
	for _, t := range Mirrors {
		byID[t.ID] = t
	}
	var out []Target
	seen := map[string]bool{}
	if r != nil {
		sorted := Nearest(Mirrors, r.Pings)
		ok := map[string]bool{}
		for _, p := range r.Pings {
			if p.Recv > 0 {
				ok[p.ID] = true
			}
		}
		for _, t := range sorted {
			if ok[t.ID] && !t.Anycast && !seen[t.Region] {
				seen[t.Region] = true
				out = append(out, t)
			}
		}
	}
	if len(out) == 0 {
		for _, t := range Mirrors {
			if !t.Anycast && !seen[t.Region] {
				seen[t.Region] = true
				out = append(out, t)
			}
		}
	}
	if len(out) > 4 {
		out = out[:4]
	}
	return out
}
