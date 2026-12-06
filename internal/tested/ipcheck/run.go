package ipcheck

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"
)

// Options controls the IP section.
type Options struct {
	Full     bool
	DPI      string // auto (only for RU IPs), on, off
	Progress func(string)
}

// Run collects identity, geolocation, flags, service regions, DNSBL and (optionally) DPI.
func Run(ctx context.Context, o Options) *Result {
	p := o.Progress
	if p == nil {
		p = func(string) {}
	}
	r := &Result{}
	p("public IPv4/IPv6")
	r.IPv4, r.IPv6 = publicIPs(ctx)
	if r.IPv4 == "" && r.IPv6 == "" {
		r.Notes = append(r.Notes, "no public IP detected (offline?)")
		return r
	}
	if ctx.Err() != nil {
		return r
	}

	p("geolocation databases, service regions, DNSBL, DTIH")
	var wg sync.WaitGroup
	var mu sync.Mutex
	var dtihEntries []dtihEntry
	var dtihErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		c, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		dtihEntries, dtihErr = FetchDTIH(c)
	}()
	// geo databases
	for _, s := range GeoSources {
		if s.full && !o.Full {
			continue
		}
		wg.Add(1)
		go func(s geoSource) {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			g := s.fn(c, "")
			mu.Lock()
			r.Geo = append(r.Geo, g)
			mu.Unlock()
		}(s)
	}
	// services
	for _, s := range ServiceProbes {
		if s.full && !o.Full {
			continue
		}
		wg.Add(1)
		go func(s serviceProbe) {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			sv := s.fn(c)
			sv.Name = s.name
			mu.Lock()
			r.Services = append(r.Services, sv)
			mu.Unlock()
		}(s)
	}
	// rDNS + DNSBL
	if r.IPv4 != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if names, err := net.DefaultResolver.LookupAddr(c, r.IPv4); err == nil && len(names) > 0 {
				mu.Lock()
				r.RDNS = strings.TrimSuffix(names[0], ".")
				mu.Unlock()
			}
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			b := CheckDNSBL(ctx, r.IPv4, o.Full)
			mu.Lock()
			r.DNSBL = b
			mu.Unlock()
		}()
	}
	wg.Wait()

	sort.SliceStable(r.Geo, func(i, j int) bool { return geoOrder(r.Geo[i].Source) < geoOrder(r.Geo[j].Source) })
	sort.SliceStable(r.Services, func(i, j int) bool { return svcOrder(r.Services[i].Name) < svcOrder(r.Services[j].Name) })
	Aggregate(r)

	if dtihErr != nil {
		r.DTIH = &DTIH{ASN: r.ASN, Error: shortErr(dtihErr)}
	} else if len(dtihEntries) > 0 {
		var asnPfx []netip.Prefix
		if r.ASN > 0 && ctx.Err() == nil {
			c, cancel := context.WithTimeout(ctx, 6*time.Second)
			asnPfx, _ = FetchASNPrefixes(c, r.ASN)
			cancel()
		}
		r.DTIH = EvaluateDTIH(dtihEntries, r.IPv4, r.IPv6, r.ASN, asnPfx)
	}

	// DPI: auto = only when the IP is Russian (where TSPU is relevant).
	reason := ""
	switch o.DPI {
	case "on":
		reason = "forced (--dpi)"
	case "off":
	default:
		if r.Country == "RU" {
			reason = "auto: RU IP"
		}
	}
	if reason != "" && ctx.Err() == nil {
		p("DPI / censorship probes")
		r.DPI = RunDPI(ctx, reason, o.Full)
	}
	r.Score, r.Notes = Score(r)
	if r.DPI != nil && r.DPI.Verdict != "none" {
		r.Notes = append(r.Notes, fmt.Sprintf("DPI: %s (%d/%d probes)", r.DPI.Verdict, r.DPI.Blocked, r.DPI.Total))
	}
	return r
}

// Aggregate derives ASN/org, consensus country, mismatch and flags from the geo answers.
func Aggregate(r *Result) {
	asns := map[int]int{}
	orgs := map[int]string{}
	votes := map[string]int{}
	for _, g := range r.Geo {
		if g.Error != "" {
			continue
		}
		if g.ASN > 0 {
			asns[g.ASN]++
			if orgs[g.ASN] == "" && g.Org != "" {
				orgs[g.ASN] = g.Org
			}
		}
		yes := func(b *bool, f string) {
			if b == nil {
				return
			}
			if *b {
				votes[f]++
			}
		}
		yes(g.Hosting, "hosting")
		yes(g.Proxy, "proxy")
		yes(g.VPN, "vpn")
		yes(g.Tor, "tor")
		yes(g.Abuser, "abuser")
		if g.Type == "hosting" || g.Type == "datacenter" {
			votes["hosting"]++
		}
	}
	best := 0
	for a, n := range asns {
		if n > asns[best] || (n == asns[best] && a < best) {
			best = a
		}
	}
	if best > 0 {
		r.ASN, r.Org = best, orgs[best]
	}
	r.Country, r.Countries, r.Mismatch = Consensus(r.Geo)
	r.Hosting = votes["hosting"] > 0
	r.Flags = nil
	for _, f := range []string{"proxy", "vpn", "tor", "abuser"} {
		// tor/abuser: one database is enough; proxy/vpn: false positives are common, require 2
		need := 1
		if f == "proxy" || f == "vpn" {
			need = 2
		}
		if votes[f] >= need {
			r.Flags = append(r.Flags, f)
		}
	}
}

func geoOrder(s string) int {
	for i, g := range GeoSources {
		if g.name == s {
			return i
		}
	}
	return 99
}

func svcOrder(s string) int {
	for i, g := range ServiceProbes {
		if g.name == s {
			return i
		}
	}
	return 99
}

// publicIPs asks Cloudflare's trace endpoint over IPv4 and IPv6 separately.
func publicIPs(ctx context.Context) (v4, v6 string) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		for _, u := range []string{"https://1.1.1.1/cdn-cgi/trace", "https://www.cloudflare.com/cdn-cgi/trace"} {
			if r, err := fetch(c, u, reqOpt{}); err == nil && r.Status == 200 {
				if ip := ParseTrace(r.Body)["ip"]; net.ParseIP(ip) != nil {
					v4 = ip
					return
				}
			}
		}
		if r, err := fetch(c, "https://api.ipify.org", reqOpt{}); err == nil {
			if ip := strings.TrimSpace(r.Body); net.ParseIP(ip) != nil {
				v4 = ip
			}
		}
	}()
	go func() {
		defer wg.Done()
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if r, err := fetch(c, "https://[2606:4700:4700::1111]/cdn-cgi/trace", reqOpt{v6: true}); err == nil && r.Status == 200 {
			if ip := ParseTrace(r.Body)["ip"]; net.ParseIP(ip) != nil && net.ParseIP(ip).To4() == nil {
				v6 = ip
			}
		}
	}()
	wg.Wait()
	return
}
