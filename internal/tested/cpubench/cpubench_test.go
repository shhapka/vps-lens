package cpubench

import (
	"context"
	"testing"
	"time"
)

func TestSieve(t *testing.T) {
	if n := Sieve(make([]bool, 100)); n != 25 {
		t.Fatalf("primes below 100 = %d", n)
	}
}

func TestParseProcStatDelta(t *testing.T) {
	a := ParseProcStat("cpu  100 0 50 800 10 0 0 40 0 0\ncpu0 1 2 3\n")
	b := ParseProcStat("cpu  200 0 50 850 10 0 0 90 0 0\n")
	u := Delta(a, b)
	if !u.OK || u.Steal != 25 || u.Busy != 50 {
		t.Fatalf("%+v", u)
	}
	if Delta(CPUTimes{}, b).OK {
		t.Fatal("expected !OK")
	}
}

func TestExecAndScore(t *testing.T) {
	r := Exec(context.Background(), Workloads[0], 1, 300*time.Millisecond, 100*time.Millisecond, true, nil)
	if r.Rate <= 0 || len(r.Samples) == 0 {
		t.Fatalf("%+v", r)
	}
	s := Score([]Run{{Workload: "sha256", Rate: 1600}, {Workload: "primes", Rate: 1300}}, false)
	if s != 1000 {
		t.Fatalf("score %v", s)
	}
}

func TestSummarizeDrop(t *testing.T) {
	var ss []Sample
	for i := 1; i <= 40; i++ {
		rate := 100.0
		if i > 20 {
			rate = 70
		}
		ss = append(ss, Sample{T: float64(i), Rate: rate, StealPct: float64(i % 3)})
	}
	s := Summarize(Run{Workload: "primes", Samples: ss})
	if s.FirstRate != 100 || s.LastRate != 70 || s.DropPct != 30 || s.StealMax != 2 {
		t.Fatalf("%+v", s)
	}
}

func TestComputeCoreFreqs(t *testing.T) {
	samples := [][]float64{
		{4500, 4400},
		{4500, 4400},
		{4300, 4200},
		{4100, 4000},
		{3900, 3800},
		{3900, 3800},
		{3800, 3700},
		{3800, 3700},
	}
	freqs, avgStart, avgEnd := computeCoreFreqs(samples, 0, 0)
	if len(freqs) != 2 || freqs[0].StartMHz != 4500 || freqs[0].EndMHz != 3800 || freqs[1].StartMHz != 4400 || freqs[1].EndMHz != 3700 {
		t.Fatalf("freqs=%+v", freqs)
	}
	if avgStart != 4450 || avgEnd != 3750 {
		t.Fatalf("avg start=%v end=%v", avgStart, avgEnd)
	}
}
