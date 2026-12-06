package report

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/shhapka/vps-lens/internal/tested/app"
	"github.com/shhapka/vps-lens/internal/tested/ipcheck"
	"github.com/shhapka/vps-lens/internal/tested/ui"
)

// Table is a format-neutral table.
type Table struct {
	Title   string
	Headers []string
	Rows    [][]string
	Right   map[int]bool // right-align columns
	Note    string
}

// KV builds a 2-column key/value table.
func KV(title string, kv ...string) Table {
	t := Table{Title: title}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == "" {
			continue
		}
		t.Rows = append(t.Rows, []string{kv[i], kv[i+1]})
	}
	return t
}

// Text renders a table for the terminal.
func (t Table) Text(w io.Writer) {
	if len(t.Rows) == 0 {
		return
	}
	fmt.Fprintf(w, "\n%s\n", ui.Bold(t.Title))
	cols := len(t.Headers)
	for _, r := range t.Rows {
		if len(r) > cols {
			cols = len(r)
		}
	}
	wd := make([]int, cols)
	all := append([][]string{}, t.Rows...)
	if len(t.Headers) > 0 {
		all = append(all, t.Headers)
	}
	for _, r := range all {
		for i, c := range r {
			if l := ui.VisibleLen(c); l > wd[i] {
				wd[i] = l
			}
		}
	}
	line := func(r []string, dim bool) {
		var b strings.Builder
		b.WriteString("  ")
		for i := 0; i < cols; i++ {
			c := ""
			if i < len(r) {
				c = r[i]
			}
			if dim {
				c = ui.Dim(c)
			}
			if t.Right[i] {
				b.WriteString(ui.PadLeft(c, wd[i]))
			} else if i == cols-1 {
				b.WriteString(c)
			} else {
				b.WriteString(ui.Pad(c, wd[i]))
			}
			if i < cols-1 {
				b.WriteString("  ")
			}
		}
		fmt.Fprintln(w, strings.TrimRight(b.String(), " "))
	}
	if len(t.Headers) > 0 {
		line(t.Headers, true)
	}
	for _, r := range t.Rows {
		line(r, false)
	}
	if t.Note != "" {
		fmt.Fprintf(w, "  %s\n", ui.Dim(t.Note))
	}
}

// Markdown renders a GitHub-flavored table.
func (t Table) Markdown(w io.Writer) {
	if len(t.Rows) == 0 {
		return
	}
	fmt.Fprintf(w, "\n### %s\n\n", t.Title)
	h := t.Headers
	if len(h) == 0 {
		h = []string{"", ""}
	}
	esc := func(s string) string { return strings.ReplaceAll(stripANSI(s), "|", "\\|") }
	fmt.Fprintf(w, "| %s |\n", strings.Join(mapS(h, esc), " | "))
	sep := make([]string, len(h))
	for i := range sep {
		sep[i] = "---"
		if t.Right[i] {
			sep[i] = "---:"
		}
	}
	fmt.Fprintf(w, "|%s|\n", strings.Join(sep, "|"))
	for _, r := range t.Rows {
		cells := make([]string, len(h))
		for i := range cells {
			if i < len(r) {
				cells[i] = esc(r[i])
			}
		}
		fmt.Fprintf(w, "| %s |\n", strings.Join(cells, " | "))
	}
	if t.Note != "" {
		fmt.Fprintf(w, "\n_%s_\n", esc(t.Note))
	}
}

func mapS(xs []string, f func(string) string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = f(x)
	}
	return out
}

func stripANSI(s string) string {
	var b strings.Builder
	in := false
	for _, r := range s {
		if r == '\x1b' {
			in = true
			continue
		}
		if in {
			if r == 'm' {
				in = false
			}
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func f0(v float64) string { return fmt.Sprintf("%.0f", v) }
func f1(v float64) string { return fmt.Sprintf("%.1f", v) }
func ms(v float64) string {
	if v == 0 {
		return "—"
	}
	if v < 10 {
		return fmt.Sprintf("%.1f ms", v)
	}
	return fmt.Sprintf("%.0f ms", v)
}
func us(v float64) string {
	if v >= 10000 {
		return fmt.Sprintf("%.1f ms", v/1000)
	}
	if v >= 1000 {
		return fmt.Sprintf("%.2f ms", v/1000)
	}
	return fmt.Sprintf("%.0f µs", v)
}
func pct(v float64) string { return fmt.Sprintf("%.1f%%", v) }

func dur(sec float64) string {
	d := time.Duration(sec * float64(time.Second)).Round(time.Second)
	if d >= 24*time.Hour {
		return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
	}
	return d.String()
}

// Tables builds all section tables in display order.
func (r *Report) Tables() []Table {
	var ts []Table
	if s := r.System; s != nil {
		freq := ""
		if s.BaseMHz > 0 {
			freq += fmt.Sprintf("base %.0f MHz ", s.BaseMHz)
		}
		if s.MaxMHz > 0 {
			freq += fmt.Sprintf("max %.0f MHz ", s.MaxMHz)
		}
		if s.CurMHz > 0 {
			freq += fmt.Sprintf("cur %.0f MHz", s.CurMHz)
		}
		ipst := fmt.Sprintf("IPv4 %s · IPv6 %s", yn(s.IPv4), yn(s.IPv6))
		virt := s.Virt
		if s.VirtDetail != "" {
			virt += " (" + s.VirtDetail + ")"
		}
		cc := s.TCPCC
		if s.Qdisc != "" && cc != "" {
			cc += " / " + s.Qdisc
		}
		cores := fmt.Sprintf("%d cores / %d threads", s.Cores, s.Threads)
		if s.Sockets > 1 {
			cores += fmt.Sprintf(" / %d sockets", s.Sockets)
		}
		ram := bytesFmt(s.RAMBytes)
		if s.RAMAvailable > 0 {
			ram += " (" + bytesFmt(s.RAMAvailable) + " available)"
		}
		ts = append(ts, KV("System",
			"CPU", s.CPUModel,
			"Cores", cores,
			"Frequency", strings.TrimSpace(freq),
			"Flags", strings.Join(s.CPUFlags, " "),
			"RAM", ram,
			"Swap", bytesFmt(s.SwapBytes),
			"Virtualization", virt,
			"OS", s.OS,
			"Kernel", s.Kernel+" ("+s.Arch+")",
			"TCP CC", cc,
			"Network", ipst,
			"Uptime", durIf(s.UptimeSec),
			"Load", s.LoadAvg,
		))
	}
	if c := r.CPU; c != nil {
		t := Table{Title: fmt.Sprintf("CPU · %d threads", c.Threads), Headers: []string{"kernel", "1 thread", fmt.Sprintf("%d threads", c.Threads), "scaling", "steal", "cv"}, Right: map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true}}
		for i, s := range c.Single {
			row := []string{s.Workload, fmt.Sprintf("%s %s", f0(s.Rate), s.Unit)}
			if i < len(c.Multi) {
				m := c.Multi[i]
				sc := ""
				if s.Rate > 0 {
					sc = pct(m.Rate / (s.Rate * float64(c.Threads)) * 100)
				}
				row = append(row, fmt.Sprintf("%s %s", f0(m.Rate), m.Unit), sc, pct(m.StealPct), pct(m.CV))
			}
			t.Rows = append(t.Rows, row)
		}
		note := fmt.Sprintf("score %0.f single / %0.f multi (1000 = one EPYC Milan vCPU) · steal avg %.2f%% · peak %.2f%%", c.ScoreSingle, c.ScoreMulti, c.StealAvg, c.StealMax)
		if c.LoadStartMHz > 0 && c.LoadEndMHz > 0 {
			note += fmt.Sprintf(" · freq %.0f→%.0f MHz (%s)", c.LoadStartMHz, c.LoadEndMHz, freqDropLabel(c.FreqDropPct))
		} else if c.IdleMHz > 0 && c.LoadMHz > 0 {
			note += fmt.Sprintf(" · freq %.0f→%.0f MHz under load", c.IdleMHz, c.LoadMHz)
		}
		t.Note = note
		ts = append(ts, t)
		if len(c.CoreFreqs) > 0 {
			ft := Table{Title: "CPU · frequency (MHz, stress start -> end)", Headers: []string{"core", "start", "end"}, Right: map[int]bool{1: true, 2: true}}
			for _, cf := range c.CoreFreqs {
				sm, em := "—", "—"
				if cf.StartMHz > 0 {
					sm = f0(cf.StartMHz)
				}
				if cf.EndMHz > 0 {
					em = f0(cf.EndMHz)
				}
				ft.Rows = append(ft.Rows, []string{fmt.Sprintf("c%d", cf.Core), sm, em})
			}
			ts = append(ts, ft)
		}
		if s := c.Sustained; s != nil {
			ts = append(ts, KV(fmt.Sprintf("CPU sustained · %.0fs all threads", s.Seconds),
				"first 10s", fmt.Sprintf("%.0f ops/s", s.FirstRate),
				"last 20s", fmt.Sprintf("%.0f ops/s", s.LastRate),
				"drop", pct(s.DropPct),
				"variation", pct(s.CV),
				"steal", fmt.Sprintf("avg %.2f%% · max %.2f%%", s.StealAvg, s.StealMax),
				"frequency", mhzPair(s.MHzFirst, s.MHzLast),
				"curve", Spark(rates(s.Samples)),
			))
		}
	}
	if d := r.Disk; d != nil {
		t := Table{Title: fmt.Sprintf("Disk · %s (%s) · %s · %s file", d.Dir, nz(d.FS, "?"), d.Mode, bytesFmt(uint64(d.FileBytes))),
			Headers: []string{"test", "IOPS", "MB/s", "p50", "p95", "p99"}, Right: map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true}}
		for _, p := range [][2]any{{"seq write 1M", d.SeqWrite}, {"seq read 1M ×4", d.SeqRead}, {"4K rand read QD1", d.RandRead1}, {"4K rand read QD16", d.RandRead}, {"4K rand write QD1", d.RandWrite1}, {"4K rand write QD16", d.RandWrite}} {
			ph, _ := p[1].(*diskPhase)
			if ph == nil {
				continue
			}
			name := p[0].(string)
			if ph.Error != "" {
				name += " " + ui.Red("("+ph.Error+")")
			}
			t.Rows = append(t.Rows, []string{name, f0(ph.IOPS), f1(ph.MBps), us(ph.LatP50), us(ph.LatP95), us(ph.LatP99)})
		}
		var notes []string
		if d.Error != "" {
			notes = append(notes, "error: "+d.Error)
		}
		if len(d.WriteCurve) > 1 {
			notes = append(notes, fmt.Sprintf("write curve %s  burst %.0f → sustained %.0f MB/s", Spark(d.WriteCurve), d.BurstMBps, d.SustMBps))
		}
		notes = append(notes, d.Warnings...)
		t.Note = strings.Join(notes, " · ")
		if len(t.Rows) == 0 && d.Error != "" {
			t.Rows = [][]string{{"error", d.Error}}
		}
		ts = append(ts, t)
	}
	if n := r.Net; n != nil {
		t := Table{Title: "Network · TCP RTT", Headers: []string{"target", "location", "p50", "min", "jitter", "loss"}, Right: map[int]bool{2: true, 3: true, 4: true, 5: true}}
		for _, p := range n.Pings {
			loss := pct(p.LossPct)
			if p.LossPct > 0 {
				loss = ui.Yellow(loss)
			}
			if p.Recv == 0 {
				t.Rows = append(t.Rows, []string{p.ID, p.City + ", " + p.CC, ui.Red(nz(p.Error, "down")), "", "", loss})
				continue
			}
			t.Rows = append(t.Rows, []string{p.ID, p.City + ", " + p.CC, ms(p.P50), ms(p.Min), ms(p.Jitter), loss})
		}
		ts = append(ts, t)
		var notes []string
		st := Table{Title: "Network · throughput & latency under load", Headers: []string{"target", "dir", "Mbps", "peak", "idle", "loaded", "bloat"}, Right: map[int]bool{2: true, 3: true, 4: true, 5: true, 6: true}}
		for _, s := range n.Speeds {
			if s.Error != "" && s.Mbps == 0 {
				st.Rows = append(st.Rows, []string{s.ID + " " + s.City, arrow(s.Dir), ui.Red(s.Error), "", "", "", ""})
				continue
			}
			name, bloat := s.ID+" "+s.City, "—"
			if s.Note != "" {
				name += ui.Dim(" *")
				notes = append(notes, s.ID+": "+s.Note)
			}
			if s.LoadedRTT > 0 && s.IdleRTT > 0 {
				bloat = "+0 ms"
				if s.BloatMs > 0 {
					bloat = "+" + ms(s.BloatMs)
				}
			}
			st.Rows = append(st.Rows, []string{name, arrow(s.Dir), f0(s.Mbps), f0(s.PeakMbps), ms(s.IdleRTT), ms(s.LoadedRTT), bloat})
		}
		st.Note = fmt.Sprintf("bufferbloat %s (+%.0f ms under load) · %d streams · TCP connect RTT", nz(n.BloatGrade, "?"), n.BloatMs, streams(n))
		if len(notes) > 0 {
			st.Note += " · * " + strings.Join(notes, "; ")
		}
		ts = append(ts, st)
	}
	if ip := r.IP; ip != nil {
		ts = append(ts, r.ipTables()...)
	}
	if l := r.Long; l != nil {
		t := Table{Title: fmt.Sprintf("Long run · %s", dur(l.Seconds)), Headers: []string{"target", "p50", "p95", "p99", "max", "jitter", "loss", "spikes"}, Right: map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true, 6: true, 7: true}}
		for _, x := range l.Targets {
			t.Rows = append(t.Rows, []string{x.ID + " " + x.City, ms(x.P50), ms(x.P95), ms(x.P99), ms(x.Max), ms(x.Jitter), fmt.Sprintf("%.2f%%", x.LossPct), fmt.Sprint(x.Spikes)})
		}
		t.Note = fmt.Sprintf("cpu 1-thread median %.0f ops/s (min %.0f, cv %.1f%%) · steal avg %.2f%% max %.2f%% · %d samples", l.CPUMedian, l.CPUMin, l.CPUCV, l.StealAvg, l.StealMax, len(l.CPU))
		ts = append(ts, t)
		iv := Table{Title: "Long run · intervals", Headers: []string{"interval", "cpu avg", "cpu min", "steal max"}, Right: map[int]bool{}}
		for _, x := range l.Targets {
			iv.Headers = append(iv.Headers, x.ID+" p50/p95/loss")
		}
		for i := 1; i < len(iv.Headers); i++ {
			iv.Right[i] = true
		}
		for _, x := range l.Intervals {
			row := []string{fmt.Sprintf("%s–%s", dur(x.From), dur(x.To)), f0(x.CPUAvg), f0(x.CPUMin), pct(x.StealMax)}
			for _, it := range x.Targets {
				row = append(row, fmt.Sprintf("%.0f/%.0f/%.1f%%", it.P50, it.P95, it.LossPct))
			}
			iv.Rows = append(iv.Rows, row)
		}
		ts = append(ts, iv)
		if len(l.Events) > 0 {
			ev := Table{Title: fmt.Sprintf("Long run · events (%d)", len(l.Events)), Headers: []string{"at", "kind", "target", "detail"}}
			for i, e := range l.Events {
				if i >= 15 {
					ev.Note = fmt.Sprintf("… %d more in JSON", len(l.Events)-15)
					break
				}
				ev.Rows = append(ev.Rows, []string{dur(e.T), e.Kind, e.Target, e.Detail})
			}
			ts = append(ts, ev)
		}
	}
	return ts
}

func (r *Report) ipTables() []Table {
	ip := r.IP
	var ts []Table
	flags := strings.Join(ip.Flags, ", ")
	if ip.Hosting {
		flags = strings.TrimPrefix(flags+", hosting/datacenter", ", ")
	}
	cc := ip.Country
	if ip.Mismatch {
		cc += " " + ui.Yellow("(databases disagree: "+countriesStr(ip.Countries)+")")
	}
	asn := ""
	if ip.ASN > 0 {
		asn = fmt.Sprintf("AS%d %s", ip.ASN, ip.Org)
	}
	ts = append(ts, KV("IP · identity",
		"IPv4", ip.IPv4, "IPv6", ip.IPv6, "ASN", asn, "rDNS", ip.RDNS, "Country", cc, "Flags", nz(flags, "none"),
	))
	g := Table{Title: "IP · geolocation databases", Headers: []string{"source", "country", "city", "asn", "type"}}
	for _, x := range ip.Geo {
		if x.Error != "" {
			g.Rows = append(g.Rows, []string{x.Source, ui.Dim(x.Error), "", "", ""})
			continue
		}
		c := x.Country
		if ip.Country != "" && c != "" && c != ip.Country {
			c = ui.Yellow(c)
		}
		a := ""
		if x.ASN > 0 {
			a = fmt.Sprintf("AS%d", x.ASN)
		}
		g.Rows = append(g.Rows, []string{x.Source, c, x.City, a, geoType(x)})
	}
	ts = append(ts, g)
	s := Table{Title: "IP · how services see this IP", Headers: []string{"service", "status", "region", "detail"}}
	for _, x := range ip.Services {
		st := x.Status
		switch st {
		case "ok":
			st = ui.Green("ok")
		case "error":
			st = ui.Dim("error")
		default:
			st = ui.Red(st)
		}
		reg := x.Region
		if reg != "" && ip.Country != "" && !strings.EqualFold(reg, ip.Country) && len(reg) == 2 {
			reg = ui.Yellow(reg)
		}
		s.Rows = append(s.Rows, []string{x.Name, st, reg, x.Detail})
	}
	ts = append(ts, s)
	if b := ip.DNSBL; b != nil {
		t := Table{Title: fmt.Sprintf("IP · DNSBL (%d lists checked, %d listed)", b.Checked, len(b.Listed)), Headers: []string{"list", "answer"}}
		for _, h := range b.Listed {
			z := h.Zone
			if h.Major {
				z = ui.Red(z)
			}
			t.Rows = append(t.Rows, []string{z, h.Answer})
		}
		if len(t.Rows) == 0 {
			t.Rows = [][]string{{ui.Green("clean"), "not listed"}}
		}
		if len(b.Refused) > 0 {
			t.Note = "refused by resolver (not counted): " + strings.Join(b.Refused, ", ")
		}
		ts = append(ts, t)
	}
	if d := ip.DTIH; d != nil {
		t := Table{Title: "IP · Kinetio DTIH (dtih.kinetio.cc)", Headers: []string{"scope", "status", "detail"}}
		if d.Error != "" {
			t.Rows = append(t.Rows, []string{"feed", ui.Dim("error"), d.Error})
		} else {
			if d.Listed {
				det := d.MatchNetwork
				if len(d.AttackTypes) > 0 {
					det += " · " + strings.Join(d.AttackTypes, ", ")
				}
				t.Rows = append(t.Rows, []string{"IP", ui.Red("listed"), det})
			} else {
				t.Rows = append(t.Rows, []string{"IP", ui.Green("clean"), fmt.Sprintf("%d entries checked", d.TotalEntries)})
			}
			if d.Subnet24 != "" {
				if d.Subnet24Hits > 0 {
					st := ui.Yellow(fmt.Sprintf("%d hits", d.Subnet24Hits))
					if d.Subnet24Hits >= 3 {
						st = ui.Red(fmt.Sprintf("%d hits", d.Subnet24Hits))
					}
					t.Rows = append(t.Rows, []string{d.Subnet24, st, dtihTypesStr(d.Subnet24Types)})
				} else {
					t.Rows = append(t.Rows, []string{d.Subnet24, ui.Green("clean"), "0 hits"})
				}
			}
			if d.ASN > 0 && d.ASNPrefixes > 0 {
				if d.ASNHits > 0 {
					t.Rows = append(t.Rows, []string{fmt.Sprintf("AS%d", d.ASN), ui.Yellow(fmt.Sprintf("%d hits", d.ASNHits)), fmt.Sprintf("%d prefixes · %s", d.ASNPrefixes, dtihTypesStr(d.ASNTypes))})
				} else {
					t.Rows = append(t.Rows, []string{fmt.Sprintf("AS%d", d.ASN), ui.Green("clean"), fmt.Sprintf("%d prefixes", d.ASNPrefixes)})
				}
			}
		}
		ts = append(ts, t)
	}
	if d := ip.DPI; d != nil {
		t := Table{Title: fmt.Sprintf("DPI / censorship · %s · verdict: %s", d.Reason, d.Verdict), Headers: []string{"probe", "kind", "status", "detail"}}
		for _, p := range d.Probes {
			st := p.Status
			if st == "ok" {
				st = ui.Green(st)
			} else if st != "error" {
				st = ui.Red(st)
			}
			t.Rows = append(t.Rows, []string{p.Name, p.Kind, st, p.Detail})
		}
		ts = append(ts, t)
	}
	return ts
}

func geoType(g ipcheck.Geo) string {
	var p []string
	if g.Type != "" {
		p = append(p, g.Type)
	}
	add := func(b *bool, n string) {
		if b != nil && *b {
			p = append(p, n)
		}
	}
	add(g.Hosting, "hosting")
	add(g.Proxy, "proxy")
	add(g.VPN, "vpn")
	add(g.Tor, "tor")
	add(g.Abuser, "abuser")
	return strings.Join(dedup(p), ", ")
}

func dedup(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

func countriesStr(m map[string]int) string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(i, j int) bool { return m[ks[i]] > m[ks[j]] || (m[ks[i]] == m[ks[j]] && ks[i] < ks[j]) })
	var p []string
	for _, k := range ks {
		p = append(p, fmt.Sprintf("%s×%d", k, m[k]))
	}
	return strings.Join(p, " ")
}

func dtihTypesStr(m map[string]int) string {
	if len(m) == 0 {
		return "unknown"
	}
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(i, j int) bool { return m[ks[i]] > m[ks[j]] || (m[ks[i]] == m[ks[j]] && ks[i] < ks[j]) })
	var p []string
	for _, k := range ks {
		p = append(p, fmt.Sprintf("%s×%d", k, m[k]))
	}
	return strings.Join(p, ", ")
}

func streams(n interface{}) int {
	if r, ok := n.(*netResult); ok && len(r.Speeds) > 0 {
		return r.Speeds[0].Streams
	}
	return 0
}

func arrow(d string) string {
	if d == "upload" {
		return "↑"
	}
	return "↓"
}

func yn(b bool) string {
	if b {
		return ui.Green("yes")
	}
	return ui.Dim("no")
}

func nz(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func durIf(sec float64) string {
	if sec <= 0 {
		return ""
	}
	return dur(sec)
}

func mhzPair(a, b float64) string {
	if a == 0 || b == 0 {
		return ""
	}
	return fmt.Sprintf("%.0f → %.0f MHz", a, b)
}

// Spark renders a unicode sparkline.
func Spark(xs []float64) string {
	if len(xs) == 0 {
		return ""
	}
	bars := []rune("▁▂▃▄▅▆▇█")
	lo, hi := xs[0], xs[0]
	for _, x := range xs {
		if x < lo {
			lo = x
		}
		if x > hi {
			hi = x
		}
	}
	// compress to ≤ 60 points
	step := 1
	if len(xs) > 60 {
		step = (len(xs) + 59) / 60
	}
	var b strings.Builder
	for i := 0; i < len(xs); i += step {
		v := xs[i]
		idx := 0
		if hi > lo {
			idx = int((v - lo) / (hi - lo) * float64(len(bars)-1))
		} else {
			idx = len(bars) - 1
		}
		b.WriteRune(bars[idx])
	}
	return b.String()
}

// VerdictLine is the one-line summary.
func (r *Report) VerdictLine() string {
	var p []string
	for _, b := range r.Verdict {
		p = append(p, fmt.Sprintf("%s %s %s", ui.Bold(b.Area), ui.GradeColor(b.Grade), ui.Dim(b.Summary)))
	}
	return strings.Join(p, "  │  ")
}

// WriteText renders everything for a terminal.
func (r *Report) WriteText(w io.Writer) {
	for _, t := range r.Tables() {
		t.Text(w)
	}
	r.WriteVerdict(w, false)
}

// WriteVerdict prints the verdict block. Without verbose, areas below A show their
// top two reasons; with verbose every reason plus what the area needs for an A.
func (r *Report) WriteVerdict(w io.Writer, verbose bool) {
	fmt.Fprintf(w, "\n%s %s\n", ui.Bold("Verdict"), ui.Dim(fmt.Sprintf("· %s %s · %s · %s", app.Name, r.Version, r.Profile, dur(r.Seconds))))
	for _, b := range r.Verdict {
		fmt.Fprintf(w, "  %s %s  %s\n", ui.Pad(ui.Bold(b.Area), 5), ui.Pad(ui.GradeColor(b.Grade), 2), b.Summary)
		for _, x := range areaReasons(b, verbose) {
			fmt.Fprintf(w, "          %s\n", ui.Dim("↳ "+x))
		}
		if verbose && AreaRules[b.Area] != "" {
			fmt.Fprintf(w, "          %s\n", ui.Dim("  "+AreaRules[b.Area]))
		}
	}
}

// areaReasons are the reasons shown under an area row: none for A grades (unless
// verbose), the top two by default, all with verbose.
func areaReasons(b Badge, verbose bool) []string {
	if verbose {
		return b.Reasons
	}
	if v, ok := order[b.Grade]; !ok || v >= order["A"] {
		return nil
	}
	if len(b.Reasons) > 2 {
		return b.Reasons[:2]
	}
	return b.Reasons
}

// WriteMarkdown renders a markdown report.
func (r *Report) WriteMarkdown(w io.Writer) {
	fmt.Fprintf(w, "# tested · %s\n\n", r.Profile)
	fmt.Fprintf(w, "_%s %s · %s · %s_\n\n", app.Name, r.Version, r.Started.UTC().Format("2006-01-02 15:04 UTC"), dur(r.Seconds))
	fmt.Fprintln(w, "| area | grade | summary |")
	fmt.Fprintln(w, "|---|---|---|")
	for _, b := range r.Verdict {
		s := b.Summary
		if len(b.Reasons) > 0 {
			s += " — " + strings.Join(b.Reasons, "; ")
		}
		fmt.Fprintf(w, "| %s | **%s** | %s |\n", b.Area, b.Grade, strings.ReplaceAll(s, "|", "\\|"))
	}
	if o := r.Overall; o != nil {
		fmt.Fprintf(w, "\n**Overall: %s** · %s\n\n", o.Grade, o.Verdict)
		if o.Formula != "" {
			fmt.Fprintf(w, "_%s_\n\n", o.Formula)
		}
		for _, x := range o.Reasons {
			fmt.Fprintf(w, "- ↳ %s\n", x)
		}
		for _, p := range o.Pros {
			fmt.Fprintf(w, "- ✓ %s\n", p)
		}
		for _, c := range o.Cons {
			fmt.Fprintf(w, "- ✗ %s\n", c)
		}
	}
	for _, t := range r.Tables() {
		t.Markdown(w)
	}
	fmt.Fprintf(w, "\n---\nGenerated by [tested](%s)\n", app.Repo)
}
