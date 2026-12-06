package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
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
	network := networkFromBenchmark(bench)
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
