package report

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/shhapka/vps-lens/internal/tested/ipcheck"
	"github.com/shhapka/vps-lens/internal/tested/netbench"
)

func TestReportRenderAndJSON(t *testing.T) {
	r := &Report{SchemaVersion: 1, Tool: "tested", Version: "test", Profile: "quick", Timings: map[string]float64{}}
	r.Net = &netbench.Result{
		Pings:  []netbench.Ping{{ID: "waw", City: "Warsaw", CC: "PL", Recv: 6, Sent: 6, P50: 2}},
		Speeds: []netbench.Speed{{ID: "waw", City: "Warsaw", Dir: "download", Streams: 6, Mbps: 900, PeakMbps: 950, IdleRTT: 2, LoadedRTT: 2}, {ID: "cf", Dir: "download", Mbps: 100, Note: "server stopped sending"}},
		BestDL: 900, BloatGrade: "A+",
	}
	r.IP = &ipcheck.Result{IPv4: "1.2.3.4", Country: "DE", Score: 92, Services: []ipcheck.Service{{Name: "Google", Status: "ok", Region: "DE"}}}
	r.Grade()
	var b bytes.Buffer
	for _, tb := range r.Tables() {
		tb.Text(&b)
	}
	r.WriteVerdict(&b, false)
	out := b.String()
	for _, want := range []string{"Warsaw", "+0 ms", "server stopped sending", "Google", "Verdict"} {
		if !strings.Contains(out, want) {
			t.Errorf("text output lacks %q", want)
		}
	}
	var j bytes.Buffer
	if err := r.WriteJSON(&j); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(j.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m["schema_version"].(float64) != 1 || m["verdict"] == nil {
		t.Fatalf("json: %v", m)
	}
	var md bytes.Buffer
	r.WriteMarkdown(&md)
	if !strings.Contains(md.String(), "| area | grade | summary |") {
		t.Fatal("markdown verdict table missing")
	}
}
