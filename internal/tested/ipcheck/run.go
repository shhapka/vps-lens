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
	Full           bool
	DPI            string // auto (only for RU IPs), on, off
	SkipServices   bool
	SkipGeo        bool
	SkipReputation bool
	Progress       func(string)
}

// Run collects identity, geolocation, flags, service regions, DNSBL and (optionally) DPI.
func Run(ctx context.Context, o Options) *Result {
	if o.Progress != nil {
		o.Progress("public IPv4/IPv6")
	}
	r := &Result{}
	r.IPv4, r.IPv6 = PublicIPs(ctx)
	if r.IPv4 == "" && r.IPv6 == "" {
		r.Notes = append(r.Notes, "no public IP detected (offline?)")
		return r
	}
	return inspect(ctx, ctx, o, r, "")
}

// RunAddress looks up the named address and attributes service probes only when
// the external address observed on a bound connection matches it.
func RunAddress(ctx context.Context, o Options, address netip.Addr, bind bool) (*Result, netip.Addr) {
	r := &Result{}
	if address.Is4() {
		r.IPv4 = address.String()
	} else {
		r.IPv6 = address.String()
	}
	serviceCtx, observed := ctx, address
	if bind {
		var closeConnections func()
		serviceCtx, closeConnections = WithSource(ctx, address)
		defer closeConnections()
		observed = PublicAddress(serviceCtx, address.Is6())
	}
	if observed != address {
		o.SkipServices, o.DPI = true, "off"
	}
	return inspect(ctx, serviceCtx, o, r, address.String()), observed
}

func inspect(ctx, serviceCtx context.Context, o Options, r *Result, geoAddress string) *Result {
	if ctx.Err() != nil {
		return r
	}
	p := o.Progress
	if p == nil {
		p = func(string) {}
	}

	if o.SkipServices {
		p("geolocation databases, DNSBL, DTIH")
	} else {
		p("geolocation databases, service regions, DNSBL, DTIH")
	}
	var wg sync.WaitGroup
	var dtihEntries []dtihEntry
	var dtihErr error
	ipv6 := r.IPv4 == ""
	if !o.SkipGeo {
		wg.Go(func() {
			r.Geo = collectGeo(withIPv6(ctx, ipv6), geoAddress, o.Full)
		})
	}
	if !o.SkipServices {
		wg.Go(func() {
			r.Services = ProbeServices(serviceCtx, ipv6, o.Full)
		})
	}
	// PTR supports both families. The configured DNSBLs take IPv4 queries.
	if !o.SkipReputation {
		wg.Go(func() {
			c, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			dtihEntries, dtihErr = dtihForRun(c)
		})
	}
	if !o.SkipReputation && (!ipv6 || geoAddress != "") {
		lookupAddress := r.IPv4
		if ipv6 {
			lookupAddress = r.IPv6
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if names, err := net.DefaultResolver.LookupAddr(c, lookupAddress); err == nil && len(names) > 0 {
				r.RDNS = strings.TrimSuffix(names[0], ".")
			}
		}()
	}
	if !o.SkipReputation && r.IPv4 != "" {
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
		r.DPI = RunDPI(serviceCtx, reason, o.Full)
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

// PublicIPs discovers the default public egress of both address families.
func PublicIPs(ctx context.Context) (v4, v6 string) {
	var wg sync.WaitGroup
	wg.Go(func() {
		if address := PublicAddress(ctx, false); address.IsValid() {
			v4 = address.String()
		}
	})
	if address := PublicAddress(ctx, true); address.IsValid() {
		v6 = address.String()
	}
	wg.Wait()
	return
}

// PublicAddress uses the same clients as service probes, including any binding.
func PublicAddress(ctx context.Context, ipv6 bool) netip.Addr {
	urls := []string{"https://1.1.1.1/cdn-cgi/trace", "https://www.cloudflare.com/cdn-cgi/trace", "https://api.ipify.org"}
	if ipv6 {
		urls = []string{"https://[2606:4700:4700::1111]/cdn-cgi/trace", "https://api6.ipify.org"}
	}
	for _, url := range urls {
		probe, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		reply, err := fetch(probe, url, reqOpt{v6: ipv6, limit: 4096})
		cancel()
		if err != nil || reply.Status != 200 {
			continue
		}
		value := strings.TrimSpace(reply.Body)
		if strings.HasSuffix(url, "/cdn-cgi/trace") {
			value = ParseTrace(value)["ip"]
		}
		if address, err := netip.ParseAddr(value); err == nil {
			address = address.Unmap()
			if address.Zone() == "" && address.Is6() == ipv6 && address.IsGlobalUnicast() && !address.IsPrivate() {
				return address
			}
		}
	}
	return netip.Addr{}
}

type dtihRunKey struct{}

type dtihRun struct {
	once    sync.Once
	entries []dtihEntry
	err     error
}

// ShareDTIH lets checks in this run reuse the public reputation dataset.
func ShareDTIH(ctx context.Context) context.Context {
	return context.WithValue(ctx, dtihRunKey{}, &dtihRun{})
}

func dtihForRun(ctx context.Context) ([]dtihEntry, error) {
	if run, ok := ctx.Value(dtihRunKey{}).(*dtihRun); ok {
		run.once.Do(func() { run.entries, run.err = FetchDTIH(ctx) })
		return run.entries, run.err
	}
	return FetchDTIH(ctx)
}
