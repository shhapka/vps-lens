package long

import (
	"testing"
	"time"

	"github.com/shhapka/vps-lens/internal/tested/netbench"
)

func TestAnalyze(t *testing.T) {
	res := &Result{Seconds: 120, Pings: map[string][]PingPoint{}}
	for i := 0; i < 8; i++ {
		res.CPU = append(res.CPU, CPUSample{T: float64(i * 15), Rate: 1000, Steal: 0.1})
	}
	res.CPU[5].Rate = 600
	res.CPU[6].Steal = 9
	var pts []PingPoint
	for i := 0; i < 120; i++ {
		rtt := 10.0
		if i == 50 {
			rtt = 200
		}
		if i >= 90 && i < 94 {
			rtt = -1
		}
		pts = append(pts, PingPoint{T: float64(i), RTT: rtt})
	}
	res.Pings["msk"] = pts
	Analyze(res, []netbench.Target{{ID: "msk", City: "Moscow"}}, time.Minute)
	if len(res.Intervals) != 2 {
		t.Fatalf("intervals %d", len(res.Intervals))
	}
	ts := res.Targets[0]
	if ts.Spikes != 1 || ts.LossBursts != 1 || ts.P50 != 10 {
		t.Fatalf("%+v", ts)
	}
	kinds := map[string]int{}
	for _, e := range res.Events {
		kinds[e.Kind]++
	}
	if kinds["cpu_drop"] != 1 || kinds["steal_spike"] != 1 || kinds["rtt_spike"] != 1 || kinds["loss_burst"] != 1 {
		t.Fatalf("events %v", kinds)
	}
	if res.Intervals[1].Targets[0].LossPct == 0 {
		t.Fatal("loss not attributed to second interval")
	}
}

func TestBucketFor(t *testing.T) {
	if BucketFor(10*time.Minute) != time.Minute || BucketFor(2*time.Hour) != 10*time.Minute || BucketFor(6*time.Hour) != 30*time.Minute {
		t.Fatal("bucket")
	}
}
