package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shhapka/vps-lens/internal/tested/cpubench"
	testedlong "github.com/shhapka/vps-lens/internal/tested/long"
	"github.com/shhapka/vps-lens/internal/tested/netbench"
)

func TestReferenceCPUFullIncludesAllKernelsAndSustainedSample(t *testing.T) {
	result := cpubench.RunSuite(t.Context(), cpubench.Options{
		SingleDur: 100 * time.Millisecond, MultiDur: 120 * time.Millisecond,
		SustainedDur: 2400 * time.Millisecond,
	})
	if len(result.Single) != 3 || len(result.Multi) != 3 || result.Sustained == nil || len(result.Sustained.Samples) < 2 {
		t.Fatalf("full CPU report lost a kernel or the sustained series: %+v", result)
	}
}

func TestReferenceNetworkAndMonitoringOnLoopback(t *testing.T) {
	payload := make([]byte, 256<<10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = io.Copy(io.Discard, r.Body)
			return
		}
		_, _ = w.Write(payload)
	}))
	defer server.Close()
	host, portText, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	target := netbench.Target{ID: "local", City: "Loopback", CC: "--", Region: "EU", Host: host, Port: port, DL: server.URL, UL: server.URL}
	options := netbench.SpeedOptions{Streams: 2, Duration: 250 * time.Millisecond, Warmup: 60 * time.Millisecond, MaxBytes: 2 << 20, Probe: true, IdleRTT: 0.1}
	download := netbench.Run(t.Context(), target, false, options)
	upload := netbench.Run(t.Context(), target, true, options)
	if download.Error != "" || upload.Error != "" || download.Mbps <= 0 || upload.Mbps <= 0 {
		t.Fatalf("loopback transfers did not complete: download=%+v upload=%+v", download, upload)
	}
	bench := &netbench.Result{Speeds: []netbench.Speed{download, upload}}
	network := networkFromBenchmark(bench, false)
	if network.Download == nil || network.Details.Upload.Transfer == nil || network.Download.Bytes != download.Bytes || network.Download.megabitsPerSecond() != download.Mbps || network.BaselineRTTMS == nil {
		t.Fatalf("reference data was not preserved: %+v", network)
	}
	monitor := testedlong.Run(t.Context(), testedlong.Options{
		Duration: 650 * time.Millisecond, CPUEvery: 100 * time.Millisecond, CPUBurst: 25 * time.Millisecond,
		PingEvery: 75 * time.Millisecond, Targets: []netbench.Target{target},
	})
	if len(monitor.CPU) == 0 || len(monitor.Targets) != 1 || monitor.Targets[0].Sent < 2 || monitor.Targets[0].LossPct != 0 {
		t.Fatalf("missing monitoring results: %+v", monitor)
	}
}

func TestFullBenchmarkCoverageIncludesSkippedDNSMirrors(t *testing.T) {
	failed := map[string]string{
		"fra-fdc":   "dns: lookup speedtest.fr8.fdcservers.net: i/o timeout",
		"sin-simba": "dns: lookup speedtest-sg1.simba.sg: i/o timeout",
	}
	bench := &netbench.Result{}
	for _, target := range netbench.Mirrors {
		ping := netbench.Ping{ID: target.ID, City: target.City, CC: target.CC, Host: target.Host, Recv: 1}
		if reason := failed[target.ID]; reason != "" {
			ping.Recv, ping.Error = 0, reason
		} else {
			bench.Speeds = append(bench.Speeds, netbench.Speed{
				ID: target.ID, City: target.City, CC: target.CC, Dir: "download",
				Mbps: 600, Bytes: 75_000_000, Seconds: 1, IdleRTT: 8,
			})
		}
		bench.Pings = append(bench.Pings, ping)
	}
	bench.Speeds = append(bench.Speeds, netbench.Speed{Dir: "upload", Mbps: 300, Bytes: 37_500_000, Seconds: 1})
	network := networkFromBenchmark(bench, true)
	if got := len(network.Details.Locations); got != 19 {
		t.Fatalf("expected all 19 mirrors, got %d", got)
	}
	result := gradeNetwork(network)
	if result.Grade != gradeB || result.Checks[3].Name != "Доступность зеркал" || result.Checks[3].Value != "17 из 19 точек" || result.Checks[3].Grade != gradeB {
		t.Fatalf("expected failed DNS attempts to affect coverage: %+v", result)
	}
	for _, check := range result.Checks[4:6] {
		if check.Grade != "" || !strings.Contains(check.Reason, "тайм-аут DNS") {
			t.Errorf("the verdict must give the reason and omit the speed grade: %+v", check)
		}
	}
	text := (textDisplay{width: 110}).renderVerdict(&runVerdict{Sections: []sectionVerdict{result}})
	for _, marker := range []string{"17 из 19 точек", "Frankfurt, DE · fra-fdc · Нет замера · тайм-аут DNS", "Singapore, SG · sin-simba · Нет замера · тайм-аут DNS"} {
		if !strings.Contains(text, marker) {
			t.Errorf("verdict hides %q: %s", marker, text)
		}
	}
	quickBench := &netbench.Result{Pings: bench.Pings, Speeds: bench.Speeds[:2]}
	if quick := networkFromBenchmark(quickBench, false); len(quick.Details.Locations) != 2 {
		t.Fatalf("quick run included mirrors without a scheduled download: %+v", quick.Details)
	}
}
