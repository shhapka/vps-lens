package main

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shhapka/vps-lens/internal/tested/disk"
	"github.com/shhapka/vps-lens/internal/tested/ipcheck"
	"github.com/shhapka/vps-lens/internal/tested/netbench"
	"github.com/shhapka/vps-lens/internal/tested/sysinfo"
)

func TestCatalogDiskProfilesMeasureAndCleanUp(t *testing.T) {
	dir := t.TempDir()
	if _, available := sysinfo.DiskUsage(dir); available < (1<<30)+(64<<20) {
		t.Skip("the test volume needs 64 MiB and the disk benchmark's 1 GiB reserve")
	}
	for _, profile := range []disk.Profile{disk.MixedProfile, disk.SequentialWriteProfile} {
		result := measureCatalogDisk(t.Context(), dir, disk.Options{
			Profile: profile, TargetBytes: 64 << 20, WriteCap: 10 * time.Second, PhaseDur: 120 * time.Millisecond,
		})
		var output strings.Builder
		var view reportCard
		if err := writeCatalogDisk(&output, result, profile, &view); err != nil {
			t.Fatalf("profile %d did not measure the disk: %v\n%s", profile, err, output.String())
		}
		switch profile {
		case disk.MixedProfile:
			if len(result.Mixed) != 4 || len(view.tables) != 1 || len(view.tables[0].rows) != 8 {
				t.Fatalf("expected four mixed block sizes: got %d", len(result.Mixed))
			}
			for i, size := range []int{4096, 65536, 524288, 1048576} {
				phase := result.Mixed[i]
				if phase.Read.Block != size || phase.Write.Block != size || phase.Read.Ops <= 0 || phase.Write.Ops <= 0 {
					t.Errorf("missing mixed results for block size %d: %+v", size, phase)
				}
			}
		case disk.SequentialWriteProfile:
			if len(result.WriteRuns) != 3 || len(view.tables) != 1 || len(view.tables[0].rows) != 3 || !strings.Contains(output.String(), "Средняя скорость") {
				t.Fatalf("missing three writes or the mean: %s", output.String())
			}
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 0 {
			t.Fatalf("disk test left temporary files: %v, %v", entries, err)
		}
	}
}

func TestCatalogDoHReadsARecordsAndDNSFailures(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Accept") != "application/dns-json" || request.URL.Query().Get("type") != "A" {
			t.Errorf("wrong DoH query: %v, %v", request.URL, request.Header)
		}
		switch request.URL.Query().Get("name") {
		case "example.com.":
			fmt.Fprintln(out, `{"Status":0,"Answer":[{"type":5,"data":"alias.example.com."},{"type":1,"data":"192.0.2.34"}]}`)
		case "missing.example.com.":
			fmt.Fprintln(out, `{"Status":3}`)
		default:
			t.Errorf("wrong name: %s", request.URL)
		}
	}))
	defer server.Close()
	addresses, err := catalogDoH(t.Context(), server.URL, "example.com.")
	if err != nil || !slices.Equal(addresses, []netip.Addr{netip.MustParseAddr("192.0.2.34")}) {
		t.Fatalf("unexpected DNS replies: %v, %v", addresses, err)
	}
	if _, err := catalogDoH(t.Context(), server.URL, "missing.example.com."); err == nil || !strings.Contains(err.Error(), "код DNS 3") {
		t.Fatalf("expected an explicit DNS error, got %v", err)
	}
}

func TestCatalogBenchmarkMeasuresDiskAndLoopbackNetwork(t *testing.T) {
	dir := t.TempDir()
	if _, available := sysinfo.DiskUsage(dir); available < (1<<30)+(64<<20) {
		t.Skip("the test volume needs 64 MiB and the disk benchmark's 1 GiB reserve")
	}
	payload := make([]byte, 128<<10)
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, _ *http.Request) {
		_, _ = out.Write(payload)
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
	plan := catalogBenchmark{
		disk: disk.Options{Profile: disk.SequentialWriteProfile, TargetBytes: 64 << 20, WriteCap: 10 * time.Second},
		net: netbench.SuiteOptions{
			Full: true, Targets: []netbench.Target{{ID: "loopback", City: "Local", CC: "--", Region: "EU", Host: host, Port: port, DL: server.URL}},
			Speed: &netbench.SpeedOptions{Streams: 1, Duration: 500 * time.Millisecond, MaxBytes: 1 << 20},
		},
	}
	var view reportCard
	output, err := runCatalogBenchmark(t.Context(), dir, nil, plan, &view)
	if err != nil {
		t.Fatalf("native benchmark failed: %v\n%s", err, output)
	}
	for _, field := range []string{"Средняя скорость", "loopback", "HTTP(S)"} {
		if !strings.Contains(output, field) {
			t.Errorf("benchmark output is missing %q: %s", field, output)
		}
	}
	shown := strings.Join(view.render(textDisplay{width: 80, panels: true}, 80), "\n")
	for _, field := range []string{"Средняя запись", "loopback", "Последовательная запись с синхронизацией"} {
		if !strings.Contains(shown, field) {
			t.Errorf("benchmark card is missing %q: %s", field, shown)
		}
	}
}

func TestCatalogGeoReportsTiesAndDNSBLCountsOnlyReplies(t *testing.T) {
	var output strings.Builder
	n := writeCatalogGeo(&output, []ipcheck.Geo{
		{Source: "a", Country: "DE"}, {Source: "b", Country: "PL"},
		{Source: "c", Country: "DE", Error: "тайм-аут"},
	}, nil, "Геобазы")
	if n != 2 || !strings.Contains(output.String(), "нет единого ответа") || !strings.Contains(output.String(), "DE 1 · PL 1") {
		t.Fatalf("ambiguous location was misreported: %s", output.String())
	}
	output.Reset()
	if n := writeCatalogDNSBL(&output, &ipcheck.DNSBL{Checked: 4, Errors: 4, Refused: []string{"bad.example"}}, nil); n != 0 {
		t.Fatalf("DNSBL failures counted as replies: %s", output.String())
	}
}
