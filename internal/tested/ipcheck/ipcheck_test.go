package ipcheck

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestParseASN(t *testing.T) {
	cases := map[string]int{"AS200954 Andrey": 200954, "AS13335": 13335, "15169": 15169, "": 0, "Google": 0}
	for in, want := range cases {
		if got, _ := ParseASN(in); got != want {
			t.Errorf("ParseASN(%q)=%d want %d", in, got, want)
		}
	}
	if _, org := ParseASN("AS1 Foo Bar"); org != "Foo Bar" {
		t.Errorf("org=%q", org)
	}
}

func TestReverseAndClassify(t *testing.T) {
	if r, ok := ReverseIPv4("1.2.3.4"); !ok || r != "4.3.2.1" {
		t.Fatal(r)
	}
	if _, ok := ReverseIPv4("::1"); ok {
		t.Fatal("v6 must not reverse")
	}
	if ClassifyAnswer("zen", []string{"127.255.255.254"}) != "refused" {
		t.Fatal("refused")
	}
	if ClassifyAnswer("zen", []string{"127.0.0.2"}) != "listed" {
		t.Fatal("listed")
	}
	if ClassifyAnswer("zen", []string{"10.0.0.1"}) != "ignore" {
		t.Fatal("ignore")
	}
}

func TestAggregateMismatchFlags(t *testing.T) {
	r := &Result{Geo: []Geo{
		{Source: "a", Country: "PL", ASN: 200954, Org: "Alterra", Hosting: bp(true), Proxy: bp(true)},
		{Source: "b", Country: "PL", ASN: 200954},
		{Source: "c", Country: "IQ", ASN: 48407, Tor: bp(true)},
		{Source: "d", Error: "rate limited", Country: "US"},
	}}
	Aggregate(r)
	if r.Country != "PL" || !r.Mismatch || r.ASN != 200954 || r.Org != "Alterra" || !r.Hosting {
		t.Fatalf("%+v", r)
	}
	if strings.Join(r.Flags, ",") != "tor" { // proxy needs 2 votes
		t.Fatalf("flags %v", r.Flags)
	}
	s, notes := Score(r)
	if s >= 100 || len(notes) == 0 {
		t.Fatalf("score %d %v", s, notes)
	}
}

func TestScoreClean(t *testing.T) {
	r := &Result{Country: "DE", Services: []Service{{Name: "x", Status: "ok", Region: "DE"}}, DNSBL: &DNSBL{Checked: 10}}
	if s, _ := Score(r); s != 100 {
		t.Fatalf("clean score %d", s)
	}
	r.Services = append(r.Services, Service{Name: "y", Status: "unsupported"}, Service{Name: "z", Status: "ok", Region: "US"})
	if s, _ := Score(r); s != 100-6-3 {
		t.Fatalf("score %d", s)
	}
}

func TestDPIVerdict(t *testing.T) {
	ok := DPIProbe{Kind: "sni", Status: "ok"}
	if v, b, n := DPIVerdict([]DPIProbe{ok, {Kind: "tcp16", Status: "error"}}); v != "none" || b != 0 || n != 1 {
		t.Fatal(v, b, n)
	}
	if v, _, _ := DPIVerdict([]DPIProbe{ok, {Kind: "tcp16", Status: "throttled"}}); v != "tcp16-freeze" {
		t.Fatal(v)
	}
	if v, _, _ := DPIVerdict([]DPIProbe{{Kind: "sni", Status: "blocked"}, {Kind: "mtproto", Status: "blocked"}}); v != "mixed" {
		t.Fatal(v)
	}
}

func TestMTProtoHeader(t *testing.T) {
	for i := 0; i < 200; i++ {
		h := MTProtoHeader(4)
		if len(h) != 64 || h[0] == 0xef || binary.LittleEndian.Uint32(h[4:8]) == 0 {
			t.Fatal("bad header")
		}
		if binary.LittleEndian.Uint32(h[56:60]) != 0xeeeeeeee || binary.LittleEndian.Uint16(h[60:62]) != 4 {
			t.Fatal("tag/dc")
		}
	}
}

func TestDigAndTrace(t *testing.T) {
	v := []any{[]any{"x", nil, []any{[]any{[]any{"pl", "PL"}}}}}
	if dig(v, 0, 2, 0, 0, 1) != "PL" || dig(v, 5) != nil {
		t.Fatal("dig")
	}
	m := ParseTrace("fl=1\nip=1.2.3.4\nloc=PL\n")
	if m["ip"] != "1.2.3.4" || m["loc"] != "PL" {
		t.Fatal(m)
	}
}

func TestMask(t *testing.T) {
	r := &Result{
		IPv4:     "81.90.20.65",
		IPv6:     "2a0d:d940:1234:5678::1",
		RDNS:     "ip-81-90-20-65.alterra.host",
		Geo:      []Geo{{IP: "81.90.20.65"}, {IP: "2a0d:d940:1234:5678::1"}},
		Services: []Service{{Detail: "seen 81.90.20.65 and 2a0d:d940:1234:5678::1"}},
	}
	Mask(r)
	if r.IPv4 != "81.90.20.0/24" || r.IPv6 != "2a0d:d940:1234::/48" {
		t.Fatalf("masked IPs mismatch: v4=%q v6=%q", r.IPv4, r.IPv6)
	}
	if r.Geo[0].IP != "81.90.20.0/24" || r.Geo[1].IP != "2a0d:d940:1234::/48" {
		t.Fatalf("geo IPs mismatch: %+v", r.Geo)
	}
	if strings.Contains(r.Services[0].Detail, ".65") || strings.Contains(r.Services[0].Detail, "5678") {
		t.Fatalf("service detail leaked IP: %q", r.Services[0].Detail)
	}
	if r.RDNS != "ip-81-90-20-*.alterra.host" {
		t.Fatalf("rDNS mismatch: %q", r.RDNS)
	}
	// Non-IP rDNS is preserved as-is.
	r2 := &Result{IPv4: "81.90.20.65", RDNS: "mail.example.com"}
	Mask(r2)
	if r2.RDNS != "mail.example.com" {
		t.Fatalf("non-IP rDNS changed: %q", r2.RDNS)
	}
	// Idempotent when called twice.
	Mask(r)
	if r.IPv4 != "81.90.20.0/24" || r.IPv6 != "2a0d:d940:1234::/48" {
		t.Fatalf("idempotency failed: v4=%q v6=%q", r.IPv4, r.IPv6)
	}
}

func TestTCP16Probe(t *testing.T) {
	full := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write(make([]byte, 128<<10))
	}))
	defer full.Close()
	stall := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000000")
		w.Write(make([]byte, 16<<10))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(20 * time.Second):
		}
	}))
	defer stall.Close()
	if p := probeTCP16(context.Background(), "full", full.URL); p.Status != "ok" {
		t.Fatalf("full: %+v", p)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if p := probeTCP16(ctx, "stall", stall.URL); p.Status != "throttled" || p.Bytes < 8<<10 {
		t.Fatalf("stall: %+v", p)
	}
}

func TestDTIHParseAndEvaluate(t *testing.T) {
	raw := []byte(`{"feed":"public","entries":[
		{"network":"81.90.24.10","family":4,"scope":"global","rung":"address","attack_types":["scanner"],"confidence":0},
		{"network":"81.90.24.20","family":4,"scope":"global","rung":"address","attack_types":["bruteforce","scanner"],"confidence":0},
		{"network":"81.90.25.0/24","family":4,"scope":"global","rung":"subnet","attack_types":["recon"],"confidence":0},
		{"network":"1.2.3.4","family":4,"scope":"global","rung":"address","attack_types":["scanner"],"confidence":0}
	]}`)
	entries, err := ParseDTIHFeed(raw)
	if err != nil || len(entries) != 4 {
		t.Fatalf("ParseDTIHFeed: %v, len=%d", err, len(entries))
	}
	asnPfx := []netip.Prefix{
		netip.MustParsePrefix("81.90.24.0/23"),
	}
	d := EvaluateDTIH(entries, "81.90.24.10", "", 200954, asnPfx)
	if !d.Listed || d.MatchNetwork != "81.90.24.10" || len(d.AttackTypes) != 1 || d.AttackTypes[0] != "scanner" {
		t.Fatalf("listed mismatch: %+v", d)
	}
	if d.Subnet24 != "81.90.24.0/24" || d.Subnet24Hits != 2 || d.Subnet24Types["scanner"] != 2 || d.Subnet24Types["bruteforce"] != 1 {
		t.Fatalf("subnet24 mismatch: %+v", d)
	}
	if d.ASNHits != 3 || d.ASNPrefixes != 1 || d.ASNTypes["recon"] != 1 {
		t.Fatalf("asn mismatch: %+v", d)
	}

	r := &Result{IPv4: "81.90.24.10", Country: "PL", DTIH: d}
	if s, _ := Score(r); s != 75 {
		t.Fatalf("expected score 75 for DTIH-listed IP, got %d", s)
	}
	Mask(r)
	if r.DTIH.MatchNetwork != "81.90.24.0/24" || r.DTIH.Subnet24 != "81.90.24.0/24" {
		t.Fatalf("mask failed: %+v", r.DTIH)
	}
}
