package ipcheck

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// Options controls the IP section.
type Options struct {
	Full         bool
	DPI          string // auto (only for RU IPs), on, off
	SkipServices bool
	Progress     func(string)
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

	if o.SkipServices {
		p("geolocation databases, DNSBL, DTIH")
	} else {
		p("geolocation databases, service regions, DNSBL, DTIH")
	}
	var wg sync.WaitGroup
	var dtihEntries []dtihEntry
	var dtihErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		c, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		dtihEntries, dtihErr = FetchDTIH(c)
	}()
	ipv6 := r.IPv4 == ""
	wg.Go(func() {
		r.Geo = collectGeo(withIPv6(ctx, ipv6), "", o.Full)
	})
	if !o.SkipServices {
		wg.Go(func() {
			r.Services = ProbeServices(ctx, ipv6, o.Full)
		})
	}
	// rDNS + DNSBL
	if r.IPv4 != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if names, err := net.DefaultResolver.LookupAddr(c, r.IPv4); err == nil && len(names) > 0 {
				r.RDNS = strings.TrimSuffix(names[0], ".")
			}
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.DNSBL = CheckDNSBL(ctx, r.IPv4, o.Full)
		}()
	}
	wg.Wait()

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

// LookupGeo checks the egress address of one IP family against the GeoIP providers.
func LookupGeo(ctx context.Context, address netip.Addr, full bool) []Geo {
	address = address.Unmap()
	if !address.IsValid() {
		return nil
	}
	return collectGeo(withIPv6(ctx, address.Is6()), address.String(), full)
}

func collectGeo(ctx context.Context, address string, full bool) []Geo {
	sources := make([]geoSource, 0, len(GeoSources))
	for _, source := range GeoSources {
		if !source.full || full {
			sources = append(sources, source)
		}
	}
	result := make([]Geo, len(sources))
	var wg sync.WaitGroup
	for index, source := range sources {
		wg.Go(func() {
			query, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			reading := source.fn(query, address)
			if address != "" && reading.Error == "" && reading.IP != "" {
				reply, err := netip.ParseAddr(reading.IP)
				if err != nil || reply.Unmap().String() != address {
					reading.Error = "источник вернул другой IP"
				}
			}
			result[index] = reading
		})
	}
	wg.Wait()
	return result
}

// ProbeServices measures service reachability and region over a chosen IP family.
func ProbeServices(ctx context.Context, ipv6, full bool) []Service {
	ctx = withIPv6(ctx, ipv6)
	probes := make([]serviceProbe, 0, len(ServiceProbes))
	for _, probe := range ServiceProbes {
		if !probe.full || full {
			probes = append(probes, probe)
		}
	}
	result := make([]Service, len(probes))
	var wg sync.WaitGroup
	for index, probe := range probes {
		wg.Go(func() {
			query, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			service := probe.fn(query)
			service.Name = probe.name
			result[index] = service
		})
	}
	wg.Wait()
	return result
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
		trace, stopTrace := context.WithTimeout(c, 2500*time.Millisecond)
		r, err := fetch(trace, "https://[2606:4700:4700::1111]/cdn-cgi/trace", reqOpt{v6: true})
		stopTrace()
		if err == nil && r.Status == 200 {
			if ip := ParseTrace(r.Body)["ip"]; net.ParseIP(ip) != nil && net.ParseIP(ip).To4() == nil {
				v6 = ip
				return
			}
		}
		if r, err := fetch(c, "https://api6.ipify.org", reqOpt{v6: true}); err == nil && r.Status == 200 {
			if ip := net.ParseIP(strings.TrimSpace(r.Body)); ip != nil && ip.To4() == nil {
				v6 = ip.String()
			}
		}
	}()
	wg.Wait()
	return
}
