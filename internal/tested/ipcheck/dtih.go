package ipcheck

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"sort"
	"strings"
)

const (
	dtihFeedURL     = "https://dtih.kinetio.cc/feeds/v1/public?format=json"
	ripePrefixesURL = "https://stat.ripe.net/data/announced-prefixes/data.json?resource=AS%d"
)

type dtihRawDoc struct {
	Feed    string `json:"feed"`
	Entries []struct {
		Network     string   `json:"network"`
		Family      int      `json:"family"`
		Scope       string   `json:"scope"`
		Rung        string   `json:"rung"`
		AttackTypes []string `json:"attack_types"`
		Confidence  float64  `json:"confidence"`
	} `json:"entries"`
}

type dtihEntry struct {
	Raw         string
	Prefix      netip.Prefix
	Rung        string
	AttackTypes []string
}

func parseNetPrefix(s string) (netip.Prefix, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return netip.Prefix{}, false
	}
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return netip.Prefix{}, false
		}
		return p.Masked(), true
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, false
	}
	a = a.Unmap()
	bits := 32
	if a.Is6() {
		bits = 128
	}
	return netip.PrefixFrom(a, bits), true
}

// ParseDTIHFeed parses the Kinetio DTIH public JSON feed.
func ParseDTIHFeed(b []byte) ([]dtihEntry, error) {
	var doc dtihRawDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("parse dtih: %w", err)
	}
	if doc.Entries == nil {
		return nil, fmt.Errorf("dtih: missing entries")
	}
	out := make([]dtihEntry, 0, len(doc.Entries))
	for _, e := range doc.Entries {
		p, ok := parseNetPrefix(e.Network)
		if !ok {
			continue
		}
		if e.Family == 4 && !p.Addr().Is4() || e.Family == 6 && !p.Addr().Is6() {
			continue
		}
		rung := e.Rung
		if rung == "" {
			if p.IsSingleIP() {
				rung = "address"
			} else {
				rung = "subnet"
			}
		}
		out = append(out, dtihEntry{
			Raw:         e.Network,
			Prefix:      p,
			Rung:        rung,
			AttackTypes: e.AttackTypes,
		})
	}
	return out, nil
}

// FetchDTIH downloads and parses the Kinetio DTIH public feed.
func FetchDTIH(ctx context.Context) ([]dtihEntry, error) {
	r, err := fetch(ctx, dtihFeedURL, reqOpt{limit: 32 << 20})
	if err != nil {
		return nil, err
	}
	if r.Status >= 400 {
		return nil, fmt.Errorf("HTTP %d", r.Status)
	}
	return ParseDTIHFeed([]byte(r.Body))
}

// FetchASNPrefixes fetches announced IP prefixes for an ASN from RIPEstat.
func FetchASNPrefixes(ctx context.Context, asn int) ([]netip.Prefix, error) {
	if asn <= 0 {
		return nil, nil
	}
	r, err := fetch(ctx, fmt.Sprintf(ripePrefixesURL, asn), reqOpt{limit: 8 << 20})
	if err != nil {
		return nil, err
	}
	if r.Status >= 400 {
		return nil, fmt.Errorf("HTTP %d", r.Status)
	}
	var doc struct {
		Data struct {
			Prefixes []struct {
				Prefix string `json:"prefix"`
			} `json:"prefixes"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(r.Body), &doc); err != nil {
		return nil, err
	}
	seen := make(map[netip.Prefix]struct{}, len(doc.Data.Prefixes))
	out := make([]netip.Prefix, 0, len(doc.Data.Prefixes))
	for _, x := range doc.Data.Prefixes {
		if p, ok := parseNetPrefix(x.Prefix); ok {
			if _, dup := seen[p]; !dup {
				seen[p] = struct{}{}
				out = append(out, p)
			}
		}
	}
	return out, nil
}

// EvaluateDTIH checks the host IPs, their /24 subnet, and ASN prefixes against DTIH entries.
func EvaluateDTIH(entries []dtihEntry, ipv4, ipv6 string, asn int, asnPrefixes []netip.Prefix) *DTIH {
	res := &DTIH{
		TotalEntries: len(entries),
		ASN:          asn,
		ASNPrefixes:  len(asnPrefixes),
	}

	var addr4, addr6 netip.Addr
	var has4, has6 bool
	var sub24 netip.Prefix
	if a, err := netip.ParseAddr(strings.TrimSpace(ipv4)); err == nil {
		a = a.Unmap()
		if a.Is4() {
			addr4, has4 = a, true
			sub24 = netip.PrefixFrom(a, 24).Masked()
			res.Subnet24 = sub24.String()
		}
	}
	if a, err := netip.ParseAddr(strings.TrimSpace(ipv6)); err == nil {
		a = a.Unmap()
		if a.Is6() {
			addr6, has6 = a, true
		}
	}

	v4ByBits := map[int]map[netip.Prefix]struct{}{}
	v6ByBits := map[int]map[netip.Prefix]struct{}{}
	var v4All, v6All []netip.Prefix
	for _, p := range asnPrefixes {
		if p.Addr().Is4() {
			v4All = append(v4All, p)
			m := v4ByBits[p.Bits()]
			if m == nil {
				m = map[netip.Prefix]struct{}{}
				v4ByBits[p.Bits()] = m
			}
			m[p] = struct{}{}
		} else {
			v6All = append(v6All, p)
			m := v6ByBits[p.Bits()]
			if m == nil {
				m = map[netip.Prefix]struct{}{}
				v6ByBits[p.Bits()] = m
			}
			m[p] = struct{}{}
		}
	}

	inASN := func(p netip.Prefix) bool {
		if len(asnPrefixes) == 0 {
			return false
		}
		if p.Addr().Is4() {
			if p.IsSingleIP() {
				a := p.Addr()
				for bits, m := range v4ByBits {
					if _, ok := m[netip.PrefixFrom(a, bits).Masked()]; ok {
						return true
					}
				}
				return false
			}
			for _, ap := range v4All {
				if p.Overlaps(ap) {
					return true
				}
			}
			return false
		}
		if p.IsSingleIP() {
			a := p.Addr()
			for bits, m := range v6ByBits {
				if _, ok := m[netip.PrefixFrom(a, bits).Masked()]; ok {
					return true
				}
			}
			return false
		}
		for _, ap := range v6All {
			if p.Overlaps(ap) {
				return true
			}
		}
		return false
	}

	selfTypes := map[string]bool{}
	for _, e := range entries {
		matchedSelf := (has4 && e.Prefix.Contains(addr4)) || (has6 && e.Prefix.Contains(addr6))
		if matchedSelf {
			res.Listed = true
			if res.MatchNetwork == "" || e.Prefix.IsSingleIP() {
				res.MatchNetwork = e.Raw
				res.MatchRung = e.Rung
			}
			for _, t := range e.AttackTypes {
				if t != "" {
					selfTypes[t] = true
				}
			}
		}
		if has4 && e.Prefix.Addr().Is4() && e.Prefix.Overlaps(sub24) {
			res.Subnet24Hits++
			if res.Subnet24Types == nil {
				res.Subnet24Types = map[string]int{}
			}
			addTypes(res.Subnet24Types, e.AttackTypes)
		}
		if inASN(e.Prefix) {
			res.ASNHits++
			if res.ASNTypes == nil {
				res.ASNTypes = map[string]int{}
			}
			addTypes(res.ASNTypes, e.AttackTypes)
			if len(res.ASNSample) < 5 {
				res.ASNSample = append(res.ASNSample, e.Raw)
			}
		}
	}
	if len(selfTypes) > 0 {
		for t := range selfTypes {
			res.AttackTypes = append(res.AttackTypes, t)
		}
		sort.Strings(res.AttackTypes)
	}
	return res
}

func addTypes(dst map[string]int, ts []string) {
	if len(ts) == 0 {
		dst["unknown"]++
		return
	}
	for _, t := range ts {
		if t != "" {
			dst[t]++
		}
	}
}
