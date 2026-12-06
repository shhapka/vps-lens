// Package disk measures storage honestly: O_DIRECT (or a durable fallback), 4K random and 1M sequential.
package disk

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/shhapka/vps-lens/internal/tested/cleanup"
	"github.com/shhapka/vps-lens/internal/tested/stats"
)

const (
	align = 4096
	mib   = 1 << 20
)

// Phase is one access pattern.
type Phase struct {
	Name    string  `json:"name"`
	Block   int     `json:"block_bytes"`
	Workers int     `json:"workers"`
	Seconds float64 `json:"seconds"`
	Ops     int64   `json:"ops"`
	IOPS    float64 `json:"iops"`
	MBps    float64 `json:"mb_s"`
	LatP50  float64 `json:"lat_p50_us"`
	LatP95  float64 `json:"lat_p95_us"`
	LatP99  float64 `json:"lat_p99_us"`
	LatMax  float64 `json:"lat_max_us"`
	Error   string  `json:"error,omitempty"`
}

// MixedPhase measures read and write throughput during the same interval.
type MixedPhase struct {
	Read  *Phase `json:"read"`
	Write *Phase `json:"write"`
}

// Result is the Disk section.
type Result struct {
	Dir        string       `json:"dir"`
	FS         string       `json:"fs,omitempty"`
	Mode       string       `json:"cache_bypass"` // O_DIRECT | F_NOCACHE | O_DSYNC+fadvise | none
	Direct     bool         `json:"direct"`
	FileBytes  int64        `json:"file_bytes"`
	FreeBytes  uint64       `json:"free_bytes,omitempty"`
	SeqWrite   *Phase       `json:"seq_write_1m,omitempty"`
	SeqRead    *Phase       `json:"seq_read_1m,omitempty"`
	RandRead1  *Phase       `json:"rand_read_4k_qd1,omitempty"`
	RandWrite1 *Phase       `json:"rand_write_4k_qd1,omitempty"`
	RandRead   *Phase       `json:"rand_read_4k_qd16,omitempty"`
	RandWrite  *Phase       `json:"rand_write_4k_qd16,omitempty"`
	Mixed      []MixedPhase `json:"mixed,omitempty"`
	WriteRuns  []*Phase     `json:"write_runs,omitempty"`
	WriteCurve []float64    `json:"seq_write_curve_mb_s,omitempty"` // per second
	BurstMBps  float64      `json:"burst_mb_s,omitempty"`
	SustMBps   float64      `json:"sustained_mb_s,omitempty"`
	Warnings   []string     `json:"warnings,omitempty"`
	Error      string       `json:"error,omitempty"`
}

type Profile uint8

const (
	DefaultProfile Profile = iota
	MixedProfile
	SequentialWriteProfile
)

// Options controls sizes and durations.
type Options struct {
	Dir         string
	Profile     Profile
	TargetBytes int64         // desired test file size (will be clamped by free space)
	AdaptiveRAM uint64        // full profile: size file to exceed RAM cache (0 = off)
	WriteCap    time.Duration // max time for the sequential write / file creation
	PhaseDur    time.Duration // per random/seq-read phase
	Curve       bool
	Progress    func(string)
}

// ChooseSize picks a file size: target, or ~1.25×RAM when adaptive, never more than
// 40% of free space and always leaving at least 1 GiB free. Minimum 64 MiB.
func ChooseSize(target int64, ram, free uint64) (int64, string) {
	size := target
	note := ""
	if ram > 0 {
		want := int64(float64(ram) * 1.25)
		if want < 1<<30 {
			want = 1 << 30
		}
		if want > 8<<30 {
			want = 8 << 30
		}
		if want > size {
			size = want
		}
	}
	if free > 0 {
		lim := int64(float64(free) * 0.4)
		if keep := int64(free) - (1 << 30); keep < lim {
			lim = keep
		}
		if size > lim {
			size = lim
			note = fmt.Sprintf("file limited to %d MiB by free space", size/mib)
		}
	}
	size = size / mib * mib
	if size < 64*mib {
		return 0, "not enough free space for a disk test (need ≥ 64 MiB + 1 GiB reserve)"
	}
	return size, note
}

// PickDir returns a writable directory that is not tmpfs (RAM) when possible.
func PickDir(pref string) (string, string) {
	cands := []string{}
	if pref != "" {
		return pref, fsType(pref)
	}
	if wd, err := os.Getwd(); err == nil {
		cands = append(cands, wd)
	}
	if h, err := os.UserHomeDir(); err == nil {
		cands = append(cands, h)
	}
	cands = append(cands, "/var/tmp", "/root", os.TempDir())
	for _, d := range cands {
		t := fsType(d)
		if isRAMfs(t) || !writable(d) {
			continue
		}
		return d, t
	}
	d := os.TempDir()
	return d, fsType(d)
}

func isRAMfs(t string) bool { return t == "tmpfs" || t == "ramfs" }

func writable(d string) bool {
	f, err := os.CreateTemp(d, ".tested-probe-")
	if err != nil {
		return false
	}
	n := f.Name()
	f.Close()
	os.Remove(n)
	return true
}

// alignedBuf returns a 4096-aligned slice of n bytes filled with incompressible data.
func alignedBuf(n int, seed uint64) []byte {
	raw := make([]byte, n+align)
	off := align - int(uintptr(unsafe.Pointer(&raw[0]))&(align-1))
	if off == align {
		off = 0
	}
	b := raw[off : off+n]
	r := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	for i := 0; i+8 <= len(b); i += 8 {
		v := r.Uint64()
		for j := 0; j < 8; j++ {
			b[i+j] = byte(v >> (8 * j))
		}
	}
	return b
}

// Run executes the disk suite. The test file is always removed.
func Run(ctx context.Context, o Options) *Result {
	p := o.Progress
	if p == nil {
		p = func(string) {}
	}
	dir, fs := PickDir(o.Dir)
	res := &Result{Dir: dir, FS: fs}
	if isRAMfs(fs) {
		res.Warnings = append(res.Warnings, "test dir is on "+fs+" (RAM) — results do not reflect the disk")
	}
	res.FreeBytes = freeBytes(dir)
	size, note := ChooseSize(o.TargetBytes, o.AdaptiveRAM, res.FreeBytes)
	if note != "" && size == 0 {
		res.Error = note
		return res
	}
	if note != "" {
		res.Warnings = append(res.Warnings, note)
	}
	path := filepath.Join(dir, fmt.Sprintf(".tested-%d.bin", os.Getpid()))
	cleanup.Register(path)
	defer cleanup.Remove(path)

	f, mode, err := openTest(path)
	if err != nil {
		res.Error = "open test file: " + err.Error()
		return res
	}
	res.Mode = mode
	res.Direct = mode == "O_DIRECT" || mode == "F_NOCACHE"
	if o.Profile == SequentialWriteProfile {
		defer f.Close()
		for i := 1; i <= 3 && ctx.Err() == nil; i++ {
			p(fmt.Sprintf("seq write %d/3 · %d MiB", i, size/mib))
			if err := f.Truncate(0); err != nil {
				res.Error = "truncate test file: " + err.Error()
				break
			}
			phase, written, _ := seqWrite(ctx, f, size, o.WriteCap, false, p)
			if phase.Error == "" && written < size {
				phase.Error = fmt.Sprintf("wrote %d of %d MiB", written/mib, size/mib)
			}
			res.WriteRuns = append(res.WriteRuns, phase)
			res.FileBytes = max(res.FileBytes, written)
		}
		return res
	}

	// 1. sequential write = file creation
	p(fmt.Sprintf("seq write 1M → %d MiB", size/mib))
	sw, written, curve := seqWrite(ctx, f, size, o.WriteCap, o.Curve, p)
	f.Close()
	res.SeqWrite = sw
	res.FileBytes = written
	if o.Curve && len(curve) > 0 {
		res.WriteCurve = curve
		res.BurstMBps, res.SustMBps = burstSustained(curve)
	}
	if written < 16*mib || (o.Profile == MixedProfile && sw.Error != "") {
		if sw.Error == "" {
			sw.Error = "too little data written"
		}
		res.Error = "seq write failed: " + sw.Error
		return res
	}
	dropCache(path)
	f, _, err = openTest(path)
	if err != nil {
		res.Error = "reopen: " + err.Error()
		return res
	}
	defer f.Close()

	if o.Profile == MixedProfile {
		for _, block := range []int{4 << 10, 64 << 10, 512 << 10, mib} {
			if ctx.Err() != nil {
				break
			}
			p(fmt.Sprintf("concurrent read/write · %d KiB", block>>10))
			var phase MixedPhase
			var wg sync.WaitGroup
			wg.Go(func() {
				phase.Read = runPhase(ctx, f, "mixed_read", block, 8, written, o.PhaseDur, false, false)
			})
			phase.Write = runPhase(ctx, f, "mixed_write", block, 8, written, o.PhaseDur, true, false)
			wg.Wait()
			res.Mixed = append(res.Mixed, phase)
		}
		return res
	}

	if ctx.Err() == nil {
		p("seq read 1M")
		res.SeqRead = runPhase(ctx, f, "seq_read_1m", mib, 4, written, o.PhaseDur, false, true)
	}
	if ctx.Err() == nil {
		p("4K random read QD1")
		res.RandRead1 = runPhase(ctx, f, "rand_read_4k_qd1", 4096, 1, written, o.PhaseDur, false, false)
	}
	if ctx.Err() == nil {
		p("4K random read QD16")
		res.RandRead = runPhase(ctx, f, "rand_read_4k_qd16", 4096, 16, written, o.PhaseDur, false, false)
	}
	if ctx.Err() == nil {
		p("4K random write QD1")
		res.RandWrite1 = runPhase(ctx, f, "rand_write_4k_qd1", 4096, 1, written, o.PhaseDur, true, false)
	}
	if ctx.Err() == nil {
		p("4K random write QD16")
		res.RandWrite = runPhase(ctx, f, "rand_write_4k_qd16", 4096, 16, written, o.PhaseDur, true, false)
	}
	return res
}

func burstSustained(curve []float64) (float64, float64) {
	if len(curve) == 0 {
		return 0, 0
	}
	n := 3
	if len(curve) < n {
		n = len(curve)
	}
	burst := stats.Mean(curve[:n])
	tail := curve[len(curve)/2:]
	return stats.Round(burst, 1), stats.Round(stats.Mean(tail), 1)
}

func seqWrite(ctx context.Context, f *os.File, size int64, capDur time.Duration, curve bool, p func(string)) (*Phase, int64, []float64) {
	buf := alignedBuf(mib, 1)
	ph := &Phase{Name: "seq_write_1m", Block: mib, Workers: 1}
	var lats []float64
	var pts []float64
	t0 := time.Now()
	lastT := t0
	var lastOff, off int64
	for off < size {
		if ctx.Err() != nil || (capDur > 0 && time.Since(t0) > capDur) {
			break
		}
		s := time.Now()
		n, err := f.WriteAt(buf, off)
		if err != nil {
			ph.Error = err.Error()
			break
		}
		lats = append(lats, float64(time.Since(s).Microseconds()))
		off += int64(n)
		if now := time.Now(); now.Sub(lastT) >= time.Second {
			mbps := float64(off-lastOff) / 1e6 / now.Sub(lastT).Seconds()
			if curve {
				pts = append(pts, stats.Round(mbps, 1))
			}
			p(fmt.Sprintf("seq write 1M  %d/%d MiB  %.0f MB/s", off/mib, size/mib, mbps))
			lastT, lastOff = now, off
		}
	}
	if err := f.Sync(); err != nil && ph.Error == "" {
		ph.Error = "fsync: " + err.Error()
	}
	el := time.Since(t0)
	fill(ph, lats, off/int64(mib), el, mib)
	return ph, off, pts
}

func fill(ph *Phase, lats []float64, ops int64, el time.Duration, bs int) {
	ph.Ops = ops
	ph.Seconds = stats.Round(el.Seconds(), 2)
	if el > 0 {
		ph.IOPS = stats.Round(float64(ops)/el.Seconds(), 0)
		ph.MBps = stats.Round(float64(ops)*float64(bs)/1e6/el.Seconds(), 1)
	}
	sort.Float64s(lats)
	ph.LatP50 = stats.Round(stats.PercentileSorted(lats, 50), 0)
	ph.LatP95 = stats.Round(stats.PercentileSorted(lats, 95), 0)
	ph.LatP99 = stats.Round(stats.PercentileSorted(lats, 99), 0)
	if len(lats) > 0 {
		ph.LatMax = lats[len(lats)-1]
	}
}

// runPhase runs workers doing bs-sized pread/pwrite for d. Sequential phases stripe 1M blocks.
func runPhase(ctx context.Context, f *os.File, name string, bs, workers int, fileSize int64, d time.Duration, write, seq bool) *Phase {
	ph := &Phase{Name: name, Block: bs, Workers: workers}
	blocks := fileSize / int64(bs)
	if blocks < 1 {
		ph.Error = "file too small"
		return ph
	}
	var stop atomic.Bool
	var ops atomic.Int64
	var mu sync.Mutex
	var firstErr error
	all := make([][]float64, workers)
	var wg sync.WaitGroup
	t0 := time.Now()
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			buf := alignedBuf(bs, uint64(w)+7)
			seed := uint64(12345)
			if write {
				seed++
			}
			r := rand.New(rand.NewPCG(uint64(w)+99, seed))
			lats := make([]float64, 0, 4096)
			next := int64(w)
			for !stop.Load() {
				var blk int64
				if seq {
					blk = next % blocks
					next += int64(workers)
				} else {
					blk = r.Int64N(blocks)
				}
				off := blk * int64(bs)
				s := time.Now()
				var err error
				if write {
					_, err = f.WriteAt(buf, off)
				} else {
					_, err = f.ReadAt(buf, off)
				}
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					stop.Store(true)
					break
				}
				lats = append(lats, float64(time.Since(s).Nanoseconds())/1000)
				ops.Add(1)
			}
			all[w] = lats
		}(w)
	}
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
	stop.Store(true)
	wg.Wait()
	el := time.Since(t0)
	if write {
		if err := f.Sync(); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("fsync: %w", err)
		}
	}
	var lats []float64
	for _, l := range all {
		lats = append(lats, l...)
	}
	fill(ph, lats, ops.Load(), el, bs)
	if firstErr != nil {
		ph.Error = firstErr.Error()
	}
	return ph
}

var errNoDirect = errors.New("direct I/O unsupported")
