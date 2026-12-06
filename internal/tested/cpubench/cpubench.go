// Package cpubench runs deterministic pure-Go CPU workloads and watches steal time / frequency.
package cpubench

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shhapka/vps-lens/internal/tested/stats"
	"github.com/shhapka/vps-lens/internal/tested/sysinfo"
)

// Workload is one benchmark kernel. Op processes OpBytes (0 for non-throughput kernels).
type Workload struct {
	Name    string
	Unit    string // "MB/s" or "ops/s"
	OpBytes int
	New     func() func() // returns a per-goroutine op closure
}

const blk = 64 << 10

// Workloads used by the suite. All deterministic, no allocation in the hot loop.
var Workloads = []Workload{
	{Name: "sha256", Unit: "MB/s", OpBytes: blk, New: func() func() {
		buf := fill(blk)
		h := sha256.New()
		var sum [32]byte
		return func() { h.Reset(); h.Write(buf); h.Sum(sum[:0]) }
	}},
	{Name: "aes-gcm", Unit: "MB/s", OpBytes: blk, New: func() func() {
		key := fill(32)
		b, _ := aes.NewCipher(key)
		g, _ := cipher.NewGCM(b)
		nonce := make([]byte, g.NonceSize())
		src := fill(blk)
		dst := make([]byte, 0, blk+g.Overhead())
		return func() { dst = g.Seal(dst[:0], nonce, src, nil) }
	}},
	{Name: "primes", Unit: "ops/s", New: func() func() {
		sieve := make([]bool, 1<<17)
		return func() { Sieve(sieve) }
	}},
}

func fill(n int) []byte {
	b := make([]byte, n)
	x := uint32(2463534242)
	for i := range b {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		b[i] = byte(x)
	}
	return b
}

// Sieve runs a sieve of Eratosthenes over len(s) and returns the prime count.
func Sieve(s []bool) int {
	for i := range s {
		s[i] = true
	}
	n := len(s)
	cnt := 0
	for i := 2; i < n; i++ {
		if !s[i] {
			continue
		}
		cnt++
		for j := i * i; j < n; j += i {
			s[j] = false
		}
	}
	return cnt
}

// Sample is one interval of a run.
type Sample struct {
	T        float64 `json:"t_sec"`
	Rate     float64 `json:"rate"`
	StealPct float64 `json:"steal_pct"`
	BusyPct  float64 `json:"busy_pct"`
	MHz      float64 `json:"mhz,omitempty"`
}

// Run is the outcome of running one workload with N threads.
type Run struct {
	Workload    string    `json:"workload"`
	Unit        string    `json:"unit"`
	Threads     int       `json:"threads"`
	Seconds     float64   `json:"seconds"`
	Rate        float64   `json:"rate"`
	CV          float64   `json:"cv_pct"`
	StealPct    float64   `json:"steal_pct"`
	BusyPct     float64   `json:"busy_pct"`
	MHz         float64   `json:"mhz,omitempty"`
	CoreMHz     []float64 `json:"core_mhz,omitempty"`
	Samples     []Sample  `json:"samples,omitempty"`
	coreSamples [][]float64
}

// CoreFreq holds start (initial under load) and end frequency (MHz) for one logical CPU during stress.
type CoreFreq struct {
	Core     int     `json:"core"`
	StartMHz float64 `json:"start_mhz,omitempty"`
	EndMHz   float64 `json:"end_mhz,omitempty"`
}

// Exec runs workload w on threads goroutines for d, sampling every step.
func Exec(ctx context.Context, w Workload, threads int, d, step time.Duration, keepSamples bool, tick func(Sample)) Run {
	var ops atomic.Int64
	stop := make(chan struct{})
	var wg sync.WaitGroup
	ready := sync.WaitGroup{}
	ready.Add(threads)
	start := make(chan struct{})
	for i := 0; i < threads; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			op := w.New()
			ready.Done()
			<-start
			local := int64(0)
			for {
				op()
				local++
				if local&3 == 0 {
					ops.Add(4)
					select {
					case <-stop:
						return
					default:
					}
				}
			}
		}()
	}
	ready.Wait()
	scale := 1.0
	if w.OpBytes > 0 {
		scale = float64(w.OpBytes) / 1e6
	}
	r := Run{Workload: w.Name, Unit: w.Unit, Threads: threads}
	t0 := time.Now()
	st0 := ReadTimes()
	close(start)
	tk := time.NewTicker(step)
	var rates []float64
	var mhzs []float64
	var coreSum []float64
	var coreCnt []int
	prevOps, prevT, prevSt := int64(0), t0, st0
	done := time.After(d)
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-done:
			break loop
		case now := <-tk.C:
			cur := ops.Load()
			st := ReadTimes()
			u := Delta(prevSt, st)
			per := sysinfo.CurrentMHzPerCore()
			curMHz := meanNonZero(per)
			if len(per) > 0 {
				r.coreSamples = append(r.coreSamples, per)
			}
			if len(per) > len(coreSum) {
				ns := make([]float64, len(per))
				copy(ns, coreSum)
				coreSum = ns
				nc := make([]int, len(per))
				copy(nc, coreCnt)
				coreCnt = nc
			}
			for i, f := range per {
				if f > 0 {
					coreSum[i] += f
					coreCnt[i]++
				}
			}
			s := Sample{T: stats.Round(now.Sub(t0).Seconds(), 2), Rate: float64(cur-prevOps) * scale / now.Sub(prevT).Seconds(), StealPct: stats.Round(u.Steal, 2), BusyPct: stats.Round(u.Busy, 1), MHz: stats.Round(curMHz, 0)}
			s.Rate = stats.Round(s.Rate, 1)
			rates = append(rates, s.Rate)
			if s.MHz > 0 {
				mhzs = append(mhzs, s.MHz)
			}
			if keepSamples {
				r.Samples = append(r.Samples, s)
			}
			if tick != nil {
				tick(s)
			}
			prevOps, prevT, prevSt = cur, now, st
		}
	}
	tk.Stop()
	total := ops.Load()
	el := time.Since(t0)
	stEnd := ReadTimes()
	close(stop)
	wg.Wait()
	u := Delta(st0, stEnd)
	r.Seconds = stats.Round(el.Seconds(), 2)
	r.Rate = stats.Round(float64(total)*scale/el.Seconds(), 1)
	r.CV = stats.Round(stats.CV(rates), 1)
	r.StealPct = stats.Round(u.Steal, 2)
	r.BusyPct = stats.Round(u.Busy, 1)
	r.MHz = stats.Round(stats.Mean(mhzs), 0)
	if len(coreSum) > 0 {
		cm := make([]float64, len(coreSum))
		anyNZ := false
		for i := range coreSum {
			if coreCnt[i] > 0 {
				cm[i] = stats.Round(coreSum[i]/float64(coreCnt[i]), 0)
				anyNZ = true
			}
		}
		if anyNZ {
			r.CoreMHz = cm
		}
	}
	return r
}

func meanNonZero(xs []float64) float64 {
	var t float64
	n := 0
	for _, x := range xs {
		if x > 0 {
			t += x
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return t / float64(n)
}

// Result is the CPU section of the report.
type Result struct {
	Threads      int        `json:"threads"`
	Single       []Run      `json:"single"`
	Multi        []Run      `json:"multi"`
	ScoreSingle  float64    `json:"score_single"` // ~1000 = reference core (EPYC Milan @ ~2.5-3.5 GHz)
	ScoreMulti   float64    `json:"score_multi"`
	Scaling      float64    `json:"scaling_pct"`   // multi / (single*threads)
	StealPct     float64    `json:"steal_pct"`     // max steal over multi-thread phases
	StealAvg     float64    `json:"steal_avg_pct"` // duration-weighted avg steal across multi-thread + sustained
	StealMax     float64    `json:"steal_max_pct"` // peak steal across multi-thread + sustained samples
	IdleMHz      float64    `json:"idle_mhz,omitempty"`
	LoadMHz      float64    `json:"load_mhz,omitempty"`
	LoadStartMHz float64    `json:"load_start_mhz,omitempty"`
	LoadEndMHz   float64    `json:"load_end_mhz,omitempty"`
	FreqDropPct  float64    `json:"freq_drop_pct,omitempty"`
	CoreFreqs    []CoreFreq `json:"core_freqs,omitempty"`
	Sustained    *Sustained `json:"sustained,omitempty"`
}

// Sustained is the long multi-thread run (full profile) that exposes throttling/oversell.
type Sustained struct {
	Workload    string   `json:"workload"`
	Seconds     float64  `json:"seconds"`
	FirstRate   float64  `json:"first_rate"` // first 10 s
	LastRate    float64  `json:"last_rate"`  // last 20 s
	DropPct     float64  `json:"drop_pct"`
	CV          float64  `json:"cv_pct"`
	StealAvg    float64  `json:"steal_avg_pct"`
	StealMax    float64  `json:"steal_max_pct"`
	MHzFirst    float64  `json:"mhz_first,omitempty"`
	MHzLast     float64  `json:"mhz_last,omitempty"`
	Samples     []Sample `json:"samples"`
	coreSamples [][]float64
}

// reference single-thread rates (one EPYC 7763 KVM vCPU, go1.24, amd64).
var reference = map[string]float64{"sha256": 1600, "aes-gcm": 3000, "primes": 1300}

// Score converts runs to a single number: geometric mean of rate/reference * 1000.
func Score(runs []Run, perThread bool) float64 {
	if len(runs) == 0 {
		return 0
	}
	prod := 1.0
	n := 0
	for _, r := range runs {
		ref := reference[r.Workload]
		if ref == 0 || r.Rate <= 0 {
			continue
		}
		prod *= r.Rate / ref
		n++
	}
	if n == 0 {
		return 0
	}
	return stats.Round(pow(prod, 1/float64(n))*1000, 0)
}

func pow(x, y float64) float64 {
	// tiny wrapper so the import list stays small in callers
	return mathPow(x, y)
}

// Options controls the suite length.
type Options struct {
	SingleDur, MultiDur time.Duration
	SustainedDur        time.Duration // 0 = skip
	Progress            func(string)
}

// RunSuite executes single + multi passes and optional sustained run.
func RunSuite(ctx context.Context, o Options) *Result {
	p := o.Progress
	if p == nil {
		p = func(string) {}
	}
	th := runtime.NumCPU()
	res := &Result{Threads: th}
	idlePer := sysinfo.CurrentMHzPerCore()
	res.IdleMHz = stats.Round(meanNonZero(idlePer), 0)
	step := 250 * time.Millisecond
	for _, w := range Workloads {
		if ctx.Err() != nil {
			return res
		}
		p("single-thread " + w.Name)
		res.Single = append(res.Single, Exec(ctx, w, 1, o.SingleDur, step, true, nil))
	}
	var mhz []float64
	var multiCoreSamples [][]float64
	var stealWeighted, stealSec float64
	for _, w := range Workloads {
		if ctx.Err() != nil {
			return res
		}
		p("multi-thread " + w.Name + " ×" + itoa(th))
		r := Exec(ctx, w, th, o.MultiDur, step, false, nil)
		res.Multi = append(res.Multi, r)
		if r.StealPct > res.StealPct {
			res.StealPct = r.StealPct
		}
		if r.Seconds > 0 {
			stealWeighted += r.StealPct * r.Seconds
			stealSec += r.Seconds
		}
		if r.MHz > 0 {
			mhz = append(mhz, r.MHz)
		}
		multiCoreSamples = append(multiCoreSamples, r.coreSamples...)
	}
	res.ScoreSingle = Score(res.Single, false)
	res.ScoreMulti = Score(res.Multi, false)
	if res.ScoreSingle > 0 && th > 0 {
		res.Scaling = stats.Round(res.ScoreMulti/(res.ScoreSingle*float64(th))*100, 1)
	}
	res.StealMax = res.StealPct
	res.LoadMHz = stats.Round(stats.Mean(mhz), 0)
	res.CoreFreqs, res.LoadStartMHz, res.LoadEndMHz = computeCoreFreqs(multiCoreSamples, 0, 0)
	if o.SustainedDur > 0 && ctx.Err() == nil {
		res.Sustained = RunSustained(ctx, o.SustainedDur, p)
		if res.Sustained.StealMax > res.StealMax {
			res.StealMax = res.Sustained.StealMax
		}
		if res.Sustained.Seconds > 0 {
			stealWeighted += res.Sustained.StealAvg * res.Sustained.Seconds
			stealSec += res.Sustained.Seconds
		}
		if len(res.Sustained.coreSamples) > 0 {
			firstN := 0
			for _, x := range res.Sustained.Samples {
				if x.T <= 10.5 {
					firstN++
				}
			}
			if firstN == 0 {
				firstN = min(10, len(res.Sustained.coreSamples))
			}
			lastN := min(20, len(res.Sustained.coreSamples))
			res.CoreFreqs, res.LoadStartMHz, res.LoadEndMHz = computeCoreFreqs(res.Sustained.coreSamples, firstN, lastN)
		}
	}
	if stealSec > 0 {
		res.StealAvg = stats.Round(stealWeighted/stealSec, 2)
	}
	if res.LoadStartMHz > 0 && res.LoadEndMHz > 0 {
		res.FreqDropPct = stats.Round((res.LoadStartMHz-res.LoadEndMHz)/res.LoadStartMHz*100, 1)
	}
	return res
}

// computeCoreFreqs averages per-core MHz across the initial (firstN) and final (lastN) windows of a stress run.
// When firstN or lastN <= 0, both default to ~25% of samples (min 2 if n >= 4, else 1).
func computeCoreFreqs(samples [][]float64, firstN, lastN int) (freqs []CoreFreq, avgStart, avgEnd float64) {
	n := len(samples)
	if n == 0 {
		return nil, 0, 0
	}
	if firstN <= 0 || lastN <= 0 {
		win := n / 4
		if n >= 4 && win < 2 {
			win = 2
		}
		if win < 1 {
			win = 1
		}
		if firstN <= 0 {
			firstN = win
		}
		if lastN <= 0 {
			lastN = win
		}
	}
	if firstN > n {
		firstN = n
	}
	if lastN > n {
		lastN = n
	}
	ncores := 0
	for _, s := range samples {
		if len(s) > ncores {
			ncores = len(s)
		}
	}
	var starts, ends []float64
	for c := 0; c < ncores; c++ {
		var sSum, eSum float64
		var sCnt, eCnt int
		for i := 0; i < firstN; i++ {
			if c < len(samples[i]) && samples[i][c] > 0 {
				sSum += samples[i][c]
				sCnt++
			}
		}
		for i := n - lastN; i < n; i++ {
			if c < len(samples[i]) && samples[i][c] > 0 {
				eSum += samples[i][c]
				eCnt++
			}
		}
		var sm, em float64
		if sCnt > 0 {
			sm = stats.Round(sSum/float64(sCnt), 0)
			starts = append(starts, sm)
		}
		if eCnt > 0 {
			em = stats.Round(eSum/float64(eCnt), 0)
			ends = append(ends, em)
		}
		if sm > 0 || em > 0 {
			freqs = append(freqs, CoreFreq{Core: c, StartMHz: sm, EndMHz: em})
		}
	}
	return freqs, stats.Round(stats.Mean(starts), 0), stats.Round(stats.Mean(ends), 0)
}

// RunSustained loads all threads with the primes kernel and records a 1 s curve.
func RunSustained(ctx context.Context, d time.Duration, p func(string)) *Sustained {
	w := Workloads[2]
	th := runtime.NumCPU()
	start := time.Now()
	r := Exec(ctx, w, th, d, time.Second, true, func(s Sample) {
		p("sustained ×" + itoa(th) + "  " + itoa(int(s.T)) + "/" + itoa(int(d.Seconds())) + "s  " + itoa(int(s.Rate)) + " ops/s  steal " + ftoa(s.StealPct) + "%")
	})
	_ = start
	return Summarize(r)
}

// Summarize computes throttling indicators from a sampled run.
func Summarize(r Run) *Sustained {
	s := &Sustained{Workload: r.Workload, Seconds: r.Seconds, Samples: r.Samples, coreSamples: r.coreSamples}
	var first, last, all, steal, mf, ml []float64
	n := len(r.Samples)
	for i, x := range r.Samples {
		all = append(all, x.Rate)
		steal = append(steal, x.StealPct)
		if x.T <= 10.5 {
			first = append(first, x.Rate)
			if x.MHz > 0 {
				mf = append(mf, x.MHz)
			}
		}
		if i >= n-20 {
			last = append(last, x.Rate)
			if x.MHz > 0 {
				ml = append(ml, x.MHz)
			}
		}
	}
	s.FirstRate = stats.Round(stats.Mean(first), 1)
	s.LastRate = stats.Round(stats.Mean(last), 1)
	if s.FirstRate > 0 {
		s.DropPct = stats.Round((s.FirstRate-s.LastRate)/s.FirstRate*100, 1)
	}
	s.CV = stats.Round(stats.CV(all), 1)
	s.StealAvg = stats.Round(stats.Mean(steal), 2)
	_, s.StealMax = stats.MinMax(steal)
	s.MHzFirst = stats.Round(stats.Mean(mf), 0)
	s.MHzLast = stats.Round(stats.Mean(ml), 0)
	return s
}
