package ipcheck

import (
	"fmt"
	"net/netip"
	"sort"
	"strings"
)

// Consensus returns the most frequent country and whether databases disagree.
func Consensus(geo []Geo) (string, map[string]int, bool) {
	m := map[string]int{}
	for _, g := range geo {
		if g.Error == "" && g.Country != "" {
			m[strings.ToUpper(g.Country)]++
		}
	}
	best, bn := "", 0
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if m[k] > bn {
			best, bn = k, m[k]
		}
	}
	return best, m, len(m) > 1
}

// Penalty is one deduction from the 100-point cleanliness score.
type Penalty struct {
	Points int    `json:"points"`
	Text   string `json:"text"`
}

// Penalties lists every deduction from 100 with a human explanation.
func Penalties(r *Result) []Penalty {
	var ps []Penalty
	add := func(pts int, f string, a ...any) { ps = append(ps, Penalty{pts, fmt.Sprintf(f, a...)}) }
	if r.DNSBL != nil {
		major, minor := 0, 0
		var zs []string
		for _, h := range r.DNSBL.Listed {
			if h.Major {
				major++
			} else {
				minor++
			}
			zs = append(zs, h.Zone)
		}
		pen := major*25 + minor*8
		if pen > 50 {
			pen = 50
		}
		if major+minor > 0 {
			add(pen, "listed in %d DNSBL (%d major): %s", major+minor, major, strings.Join(zs, ", "))
		}
	}
	if d := r.DTIH; d != nil && d.Error == "" {
		if d.Listed {
			if len(d.AttackTypes) > 0 {
				add(25, "listed in Kinetio DTIH (%s)", strings.Join(d.AttackTypes, ", "))
			} else {
				add(25, "listed in Kinetio DTIH")
			}
		} else if d.Subnet24Hits >= 3 {
			add(5, "noisy /24 in Kinetio DTIH (%d entries)", d.Subnet24Hits)
		}
	}
	flags := map[string]bool{}
	for _, f := range r.Flags {
		flags[f] = true
	}
	if flags["tor"] {
		add(30, "Tor exit")
	}
	if flags["abuser"] {
		add(15, "abuse reports")
	}
	if flags["proxy"] || flags["vpn"] {
		add(10, "marked as proxy/VPN")
	}
	if r.Mismatch {
		add(10, "geo databases disagree (%s)", countries(r.Countries))
	}
	pen := 0
	var bad []string
	for _, sv := range r.Services {
		switch sv.Status {
		case "blocked", "unsupported", "captcha":
			pen += 6
			bad = append(bad, sv.Name+" ("+sv.Status+")")
		}
	}
	if pen > 30 {
		pen = 30
	}
	if len(bad) > 0 {
		add(pen, "restricted: %s", strings.Join(bad, ", "))
	}
	var off []string
	for _, sv := range r.Services {
		if len(sv.Region) == 2 && r.Country != "" && !strings.EqualFold(sv.Region, r.Country) {
			off = append(off, sv.Name+" → "+strings.ToUpper(sv.Region))
		}
	}
	if len(off) > 0 {
		add(3*len(off), "%d service(s) see another region: %s", len(off), strings.Join(off, ", "))
	}
	if r.Hosting {
		add(5, "hosting / datacenter IP")
	}
	return ps
}

func countries(m map[string]int) string {
	type kv struct {
		k string
		v int
	}
	var xs []kv
	for k, v := range m {
		xs = append(xs, kv{k, v})
	}
	sort.Slice(xs, func(i, j int) bool {
		if xs[i].v != xs[j].v {
			return xs[i].v > xs[j].v
		}
		return xs[i].k < xs[j].k
	})
	var out []string
	for _, x := range xs {
		out = append(out, fmt.Sprintf("%s×%d", x.k, x.v))
	}
	return strings.Join(out, " ")
}

// Score computes the 0..100 cleanliness score and human notes.
func Score(r *Result) (int, []string) {
	s := 100
	var notes []string
	for _, p := range Penalties(r) {
		s -= p.Points
		notes = append(notes, p.Text)
	}
	if s < 0 {
		s = 0
	}
	return s, notes
}

// Mask hides the host part of the public IPs everywhere in the result
// (/24 for IPv4, /48 for IPv6).
func Mask(r *Result) {
	if r == nil {
		return
	}
	m4 := MaskIP(r.IPv4)
	m6 := MaskIP(r.IPv6)
	rep := func(s string) string {
		if r.IPv4 != "" && m4 != r.IPv4 {
			s = strings.ReplaceAll(s, r.IPv4, m4)
		}
		if r.IPv6 != "" && m6 != r.IPv6 {
			s = strings.ReplaceAll(s, r.IPv6, m6)
		}
		return s
	}
	for i := range r.Geo {
		if r.Geo[i].IP != "" {
			if _, err := netip.ParseAddr(strings.TrimSpace(r.Geo[i].IP)); err == nil {
				r.Geo[i].IP = MaskIP(r.Geo[i].IP)
			} else {
				r.Geo[i].IP = rep(r.Geo[i].IP)
			}
		}
	}
	for i := range r.Services {
		r.Services[i].Detail = rep(r.Services[i].Detail)
	}
	if r.DTIH != nil {
		r.DTIH.MatchNetwork = maskNetwork(r.DTIH.MatchNetwork, rep)
		if r.DTIH.Subnet24 != "" {
			r.DTIH.Subnet24 = maskNetwork(r.DTIH.Subnet24, rep)
		}
		for i := range r.DTIH.ASNSample {
			r.DTIH.ASNSample[i] = maskNetwork(r.DTIH.ASNSample[i], rep)
		}
	}
	if r.RDNS != "" {
		r.RDNS = maskRDNS(r.RDNS, r.IPv4, r.IPv6)
	}
	r.IPv4, r.IPv6 = m4, m6
}

// MaskIP masks an IPv4 address to /24 and an IPv6 address to /48.
func MaskIP(s string) string {
	addr, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		return s
	}
	addr = addr.Unmap()
	if addr.Is4() {
		return netip.PrefixFrom(addr, 24).Masked().String()
	}
	return netip.PrefixFrom(addr, 48).Masked().String()
}

func maskNetwork(s string, rep func(string) string) string {
	tr := strings.TrimSpace(s)
	if tr == "" {
		return s
	}
	if _, err := netip.ParseAddr(tr); err == nil {
		return MaskIP(tr)
	}
	if p, err := netip.ParsePrefix(tr); err == nil {
		a := p.Addr().Unmap()
		if a.Is4() && p.Bits() > 24 {
			return netip.PrefixFrom(a, 24).Masked().String()
		}
		if a.Is6() && p.Bits() > 48 {
			return netip.PrefixFrom(a, 48).Masked().String()
		}
		return p.Masked().String()
	}
	return rep(s)
}

// maskRDNS redacts the host octet of IPv4 if it appears inside the PTR hostname
// (e.g. ip-81-90-20-65.example.com -> ip-81-90-20-*.example.com).
func maskRDNS(rdns, ipv4, _ string) string {
	addr, err := netip.ParseAddr(strings.TrimSpace(ipv4))
	if err != nil {
		return rdns
	}
	addr = addr.Unmap()
	if !addr.Is4() {
		return rdns
	}
	b := addr.As4()
	out := rdns
	for _, sep := range []string{".", "-", "_"} {
		fwd := fmt.Sprintf("%d%s%d%s%d%s%d", b[0], sep, b[1], sep, b[2], sep, b[3])
		fwdMask := fmt.Sprintf("%d%s%d%s%d%s*", b[0], sep, b[1], sep, b[2], sep)
		out = strings.ReplaceAll(out, fwd, fwdMask)

		rev := fmt.Sprintf("%d%s%d%s%d%s%d", b[3], sep, b[2], sep, b[1], sep, b[0])
		revMask := fmt.Sprintf("*%s%d%s%d%s%d", sep, b[2], sep, b[1], sep, b[0])
		out = strings.ReplaceAll(out, rev, revMask)
	}
	hexFull := fmt.Sprintf("%02x%02x%02x%02x", b[0], b[1], b[2], b[3])
	hexMask := fmt.Sprintf("%02x%02x%02x**", b[0], b[1], b[2])
	out = strings.ReplaceAll(out, hexFull, hexMask)
	out = strings.ReplaceAll(out, strings.ToUpper(hexFull), strings.ToUpper(hexMask))
	return out
}
