package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCatalogSelectionAndMenu(t *testing.T) {
	all, err := selectCatalogTests("")
	if err != nil || len(all) != 12 {
		t.Fatalf("all tests = %v, %v", all, err)
	}
	selected, err := selectCatalogTests("ssh-ru,1, 4-6,5")
	if err != nil || !slices.Equal(selected, []int{0, 3, 4, 5, 11}) {
		t.Fatalf("unexpected selection %v, %v", selected, err)
	}
	for _, invalid := range []string{"0", "10-7", "4-13", "unknown", ","} {
		if _, err := selectCatalogTests(invalid); err == nil {
			t.Errorf("accepted invalid selection %q", invalid)
		}
	}
	for _, width := range []int{32, 74, 105} {
		report := (textDisplay{width: width, panels: true}).renderCatalogMenu()
		for _, test := range testCatalog {
			if !strings.Contains(report, test.duration) {
				t.Errorf("missing duration of %q at width %d", test.id, width)
			}
		}
		for _, row := range strings.Split(strings.TrimSuffix(report, "\n"), "\n") {
			if cellWidth(row) > width {
				t.Errorf("catalog line overflows width %d: %s", width, row)
			}
		}
	}
}

func TestCatalogCLIAndMissingTool(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("PATH", directory)
	var stdout, stderr bytes.Buffer
	args := []string{"--tests", "sysbench-cpu", "--json"}
	read := func() catalogResult {
		t.Helper()
		var report catalogReport
		if err := json.Unmarshal(stdout.Bytes(), &report); err != nil || report.Profile != "multitest" || len(report.Tests) != 1 {
			t.Fatalf("invalid catalog JSON: %s, %v", &stdout, err)
		}
		return report.Tests[0]
	}
	if code := run(t.Context(), args, &stdout, &stderr); code != 1 {
		t.Fatalf("missing dependency exit code = %d · %s", code, &stderr)
	}
	if result := read(); result.Status != catalogSkipped || !strings.Contains(result.Reason, "sysbench") {
		t.Fatalf("expected the missing dependency to be reported: %+v", result)
	}

	script := "#!/bin/sh\n[ \"$*\" = 'cpu run --threads=1' ] || exit 7\nprintf '\\033[32mevents per second: 4220\\033[0m\\n'\n"
	if err := os.WriteFile(filepath.Join(directory, "sysbench"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run(t.Context(), args, &stdout, &stderr); code != 0 {
		t.Fatalf("sysbench test exit code = %d · %s", code, &stderr)
	}
	if result := read(); result.Status != catalogCompleted || result.Output != "events per second: 4220" {
		t.Fatalf("expected the output of the one-thread command: %+v", result)
	}
}

func TestCatalogCheckHostParsesTCPAndPing(t *testing.T) {
	const (
		russianNode  = "ru1.node.check-host.net"
		europeanNode = "de1.node.check-host.net"
	)
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, request *http.Request) {
		out.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/nodes/hosts":
			_, _ = out.Write([]byte(`{"nodes":{"ru1.node.check-host.net":{"asn":"AS64500","location":["ru","Russia","Moscow"]},"de1.node.check-host.net":{"asn":"AS64501","location":["de","Germany","Frankfurt"]}}}`))
		case "/check-tcp":
			if request.URL.Query().Get("host") != "192.0.2.1:2222" || !slices.Equal(request.URL.Query()["node"], []string{russianNode}) {
				t.Errorf("unexpected TCP request: %s", request.URL)
			}
			_, _ = out.Write([]byte(`{"ok":1,"request_id":"tcp-job","nodes":{"ru1.node.check-host.net":[]}}`))
		case "/check-ping":
			if request.URL.Query().Get("host") != "192.0.2.1" || !slices.Equal(request.URL.Query()["node"], []string{russianNode, europeanNode}) {
				t.Errorf("unexpected ping request: %s", request.URL)
			}
			_, _ = out.Write([]byte(`{"ok":1,"request_id":"ping-job","nodes":{"ru1.node.check-host.net":[],"de1.node.check-host.net":[]}}`))
		case "/check-result/tcp-job":
			_, _ = out.Write([]byte(`{"ru1.node.check-host.net":[{"error":"Connection refused"}]}`))
		case "/check-result/ping-job":
			_, _ = out.Write([]byte(`{"de1.node.check-host.net":[[["OK",0.028],["TIMEOUT",3],["MALFORMED",0.041],["OK",0.030]]],"ru1.node.check-host.net":[[null]]}`))
		default:
			http.NotFound(out, request)
		}
	}))
	defer server.Close()
	for _, check := range []struct{ mode, target, wanted string }{
		{"tcp", "192.0.2.1:2222", "TCP недоступен · Connection refused"},
		{"ping", "192.0.2.1", "ответов 2/4 · потери 50 % · среднее 29.0 мс"},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		var view reportCard
		output, err := runCheckHost(ctx, server.URL, check.mode, check.target, nil, &view)
		cancel()
		if err != nil || !strings.Contains(output, check.wanted) {
			t.Errorf("%s output: %s · %v", check.mode, output, err)
		}
		if len(view.tables) != 1 || len(view.tables[0].rows) == 0 {
			t.Errorf("%s results were absent from the terminal table", check.mode)
		}
	}
}
