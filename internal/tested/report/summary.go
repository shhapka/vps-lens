package report

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strings"

	"github.com/shhapka/vps-lens/internal/tested/ui"
)

// Summary is the overall grade with the main pros and cons.
type Summary struct {
	Grade   string   `json:"grade"`
	Verdict string   `json:"verdict"`
	Pros    []string `json:"pros,omitempty"`
	Cons    []string `json:"cons,omitempty"`
	// Formula is how the grade was computed, e.g. "mean(CPU A, Disk B, Net A, IP D) = 4.0 → B".
	Formula string `json:"formula,omitempty"`
	// Reasons explain why the overall grade is below A: a cap and the areas that pulled it down.
	Reasons []string `json:"reasons,omitempty"`
}

var byOrder = map[int]string{6: "A+", 5: "A", 4: "B", 3: "C", 2: "D", 1: "F"}

// Overall combines area grades: the rounded mean, but never more than two steps
// above the worst area (one F caps the machine at C).
func Overall(bs []Badge) string { return Explain(bs).Grade }

// Explanation is the overall grade with the arithmetic behind it.
type Explanation struct {
	Grade   string
	Mean    float64 // mean of the area grades on the A+=6 … F=1 scale
	Formula string
	Capped  string // non-empty when the worst+2 or the A+ rule lowered the grade
	Reasons []string
}

// Explain computes the overall grade and explains it.
func Explain(bs []Badge) Explanation {
	sum, n, worst := 0, 0, 7
	worstArea := ""
	var terms []string
	for _, b := range bs {
		v, ok := order[b.Grade]
		if !ok {
			continue
		}
		sum += v
		n++
		terms = append(terms, b.Area+" "+b.Grade)
		if v < worst {
			worst, worstArea = v, b.Area
		}
	}
	if n == 0 {
		return Explanation{Grade: "?", Formula: "no graded areas"}
	}
	e := Explanation{Mean: float64(sum) / float64(n)}
	g := int(math.Round(e.Mean))
	e.Formula = fmt.Sprintf("mean(%s) = %.2f → %s", strings.Join(terms, ", "), e.Mean, byOrder[g])
	if g > worst+2 {
		g = worst + 2
		e.Capped = fmt.Sprintf("capped at %s by %s (%s): overall is at most 2 grades above the worst area", byOrder[g], worstArea, byOrder[worst])
		e.Formula += fmt.Sprintf(" → capped at %s (worst+2)", byOrder[g])
	}
	if g == 6 && worst < 6 {
		g = 5
		e.Capped = "A+ needs every area at A+"
		e.Formula += " → A (A+ needs all A+)"
	}
	e.Grade = byOrder[g]
	if e.Capped != "" {
		e.Reasons = append(e.Reasons, e.Capped)
	}
	if g < 5 {
		// the areas below A, worst first, with their main reason
		low := make([]Badge, 0, len(bs))
		for _, b := range bs {
			if v, ok := order[b.Grade]; ok && v < 5 {
				low = append(low, b)
			}
		}
		sort.SliceStable(low, func(i, j int) bool { return order[low[i].Grade] < order[low[j].Grade] })
		for _, b := range low {
			t := fmt.Sprintf("%s %s", b.Area, b.Grade)
			if len(b.Reasons) > 0 {
				t += ": " + b.Reasons[0]
			}
			e.Reasons = append(e.Reasons, "pulled down by "+t)
		}
	}
	return e
}

// AreaRules is what each area needs for an A (shown with --verbose).
var AreaRules = map[string]string{
	"CPU":  "A: steal avg <1% (peak <5%), multi-core scaling ≥85%, sustained drop <6%",
	"Disk": "A: 4K rand read ≥50k IOPS, 4K rand write ≥30k IOPS, seq write ≥100 MB/s, no cache cliff",
	"Net":  "A: download ≥900 Mbps, bufferbloat A, loss <2% to every mirror",
	"IP":   "A: score ≥90/100 (B ≥75, C ≥60, D ≥40)",
	"Long": "A: steal max <2%, CPU cv <5%, loss <1%",
}

// OverallRule is the overall grade rule in one line.
const OverallRule = "overall = rounded mean of area grades (A+=6 … F=1), at most worst+2; A+ only if every area is A+"

// VerdictText is the one-phrase meaning of an overall grade.
func VerdictText(g string) string {
	switch g {
	case "A+", "A":
		return "Excellent — honest resources, nothing serious to complain about"
	case "B":
		return "Good — solid server with minor caveats"
	case "C":
		return "Mediocre — usable, but read the cons first"
	case "D":
		return "Poor — noticeable problems"
	case "F":
		return "Bad — serious problems found"
	}
	return "Not enough data for a verdict"
}

type point struct {
	w    float64
	text string
}

// Highlights derives up to n pros and cons from the measured data.
func (r *Report) Highlights(n int) (pros, cons []string) {
	var p, c []point
	pro := func(w float64, f string, a ...any) { p = append(p, point{w, fmt.Sprintf(f, a...)}) }
	con := func(w float64, f string, a ...any) { c = append(c, point{w, fmt.Sprintf(f, a...)}) }

	if x := r.CPU; x != nil {
		switch {
		case x.StealAvg < 1 && x.StealMax < 5:
			pro(9, "No CPU steal (avg %.1f%%, peak %.1f%%) — no signs of oversell", x.StealAvg, x.StealMax)
		case x.StealAvg >= 3:
			con(10+x.StealAvg, "CPU steal avg %.1f%% (peak %.1f%%) — the host is oversold", x.StealAvg, x.StealMax)
		case x.StealMax >= 5:
			con(8+x.StealMax/2, "CPU steal spikes up to %.1f%% (avg %.1f%%) — noisy neighbours", x.StealMax, x.StealAvg)
		}
		if x.Threads > 1 && x.Scaling > 0 {
			switch {
			case x.Scaling >= 90:
				pro(6, "Multi-core scales %.0f%% across %d threads", x.Scaling, x.Threads)
			case x.Scaling < 70:
				con(8, "Weak multi-core scaling: %.0f%% of %d threads", x.Scaling, x.Threads)
			}
		}
		if s := x.Sustained; s != nil {
			switch {
			case s.DropPct < 3:
				pro(5, "Stable under %.0f s of full load (−%.1f%%)", s.Seconds, s.DropPct)
			case s.DropPct >= 12:
				con(9, "Throttles under sustained load (−%.0f%%)", s.DropPct)
			}
		}
		switch {
		case x.ScoreSingle >= 1500:
			pro(7, "Fast cores: %.0f pts single-thread (%.1f× EPYC Milan)", x.ScoreSingle, x.ScoreSingle/1000)
		case x.ScoreSingle > 0 && x.ScoreSingle < 600:
			con(6, "Slow cores: %.0f pts single-thread", x.ScoreSingle)
		}
	}
	if d := r.Disk; d != nil {
		b := GradeDisk(d)
		if d.RandRead != nil && d.RandWrite != nil {
			switch b.Grade {
			case "A":
				pro(7, "Fast disk: %s / %s IOPS 4K random read/write", kfmt(d.RandRead.IOPS), kfmt(d.RandWrite.IOPS))
			case "D", "F":
				con(9, "Slow disk: %s / %s IOPS 4K random read/write", kfmt(d.RandRead.IOPS), kfmt(d.RandWrite.IOPS))
			}
		}
		if seq := seqMB(d); seq >= 1000 {
			pro(3, "Sequential I/O at %s", mbfmt(seq))
		}
		if d.SustMBps > 0 && d.BurstMBps > 0 && d.SustMBps < d.BurstMBps*0.5 {
			con(8, "Write cache cliff: %.0f → %.0f MB/s once the cache fills", d.BurstMBps, d.SustMBps)
		}
		if d.Error != "" {
			con(4, "Disk test failed: %s", d.Error)
		}
	}
	if x := r.Net; x != nil {
		switch {
		case x.BestDL >= 900:
			pro(7, "%s down / %s up", mbps(x.BestDL), mbps(x.BestUL))
		case x.BestDL == 0:
			con(10, "No download test succeeded")
		case x.BestDL < 100:
			con(8, "Slow network: %s down", mbps(x.BestDL))
		}
		switch x.BloatGrade {
		case "A+", "A":
			pro(5, "No bufferbloat (+%.0f ms under load)", x.BloatMs)
		case "C", "D", "F":
			con(7, "Bufferbloat: +%.0f ms latency under load", x.BloatMs)
		}
		lossy, total := 0, 0
		for _, pg := range x.Pings {
			if pg.Recv > 0 {
				total++
				if pg.LossPct >= 2 {
					lossy++
				}
			}
		}
		if lossy > 0 {
			con(6, "Packet loss to %d of %d mirrors", lossy, total)
		}
	}
	if ip := r.IP; ip != nil {
		if b := ip.DNSBL; b != nil {
			if len(b.Listed) == 0 {
				pro(6, "IP is clean in %d DNS blacklists", b.Checked)
			} else {
				w, major := 8.0, 0
				var zs []string
				for _, h := range b.Listed {
					zs = append(zs, h.Zone)
					if h.Major {
						major++
					}
				}
				if major > 0 {
					w = 11
				}
				con(w, "IP listed in %d DNSBL: %s", len(b.Listed), strings.Join(zs, ", "))
			}
		}
		var blocked, ok []string
		for _, s := range ip.Services {
			switch s.Status {
			case "ok":
				ok = append(ok, s.Name)
			case "error":
			default:
				blocked = append(blocked, s.Name+" ("+s.Status+")")
			}
		}
		if len(blocked) > 0 {
			con(9+float64(len(blocked)), "%d service(s) restrict this IP: %s", len(blocked), strings.Join(blocked, ", "))
		} else if len(ok) > 0 {
			pro(6, "All %d popular services work from this IP", len(ok))
		}
		if len(ip.Flags) > 0 {
			con(9, "IP flagged as %s", strings.Join(ip.Flags, ", "))
		}
		if ip.Mismatch {
			con(5, "Geo databases disagree on the country (%s)", countriesStr(ip.Countries))
		} else if ip.Country != "" && len(ip.Geo) > 1 {
			pro(3, "All geo databases agree: %s", ip.Country)
		}
		var other []string
		for _, s := range ip.Services {
			if s.Region != "" && ip.Country != "" && len(s.Region) == 2 && !strings.EqualFold(s.Region, ip.Country) {
				other = append(other, s.Name+" → "+s.Region)
			}
		}
		if len(other) > 0 {
			con(3, "Region seen differently by %s", strings.Join(other, ", "))
		}
		if d := ip.DPI; d != nil {
			if d.Verdict == "none" || d.Blocked == 0 {
				pro(4, "No DPI interference (%d probes)", d.Total)
			} else {
				con(10, "DPI interference: %s (%d/%d probes)", d.Verdict, d.Blocked, d.Total)
			}
		}
	}
	if l := r.Long; l != nil {
		loss := 0.0
		for _, t := range l.Targets {
			loss = math.Max(loss, t.LossPct)
		}
		switch {
		case l.StealMax < 2 && l.CPUCV < 5 && loss < 1:
			pro(8, "Stable for %s: CPU cv %.1f%%, loss %.2f%%", dur(l.Seconds), l.CPUCV, loss)
		case loss >= 1:
			con(8, "Packet loss up to %.1f%% during the long run", loss)
		}
		if l.StealMax >= 5 {
			con(9, "CPU steal spikes to %.1f%% over time", l.StealMax)
		}
	}
	return top(p, n), top(c, n)
}

func top(ps []point, n int) []string {
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].w > ps[j].w })
	var out []string
	for i := 0; i < len(ps) && i < n; i++ {
		out = append(out, ps[i].text)
	}
	return out
}

func (r *Report) summarize() {
	e := Explain(r.Verdict)
	pros, cons := r.Highlights(3)
	r.Overall = &Summary{Grade: e.Grade, Verdict: VerdictText(e.Grade), Pros: pros, Cons: cons, Formula: e.Formula, Reasons: e.Reasons}
}

// WritePlainSummary prints the overall grade with pros/cons (plain mode).
// verbose adds the formula and every reason.
func (r *Report) WritePlainSummary(w io.Writer, verbose bool) {
	s := r.Overall
	if s == nil {
		return
	}
	fmt.Fprintf(w, "\n%s %s · %s\n", ui.Bold("Overall"), ui.GradeColor(s.Grade), s.Verdict)
	reasons := s.Reasons
	if !verbose && len(reasons) > 1 {
		reasons = reasons[:1]
	}
	for _, x := range reasons {
		fmt.Fprintf(w, "  %s\n", ui.Dim("↳ "+x))
	}
	if verbose {
		if s.Formula != "" {
			fmt.Fprintf(w, "  %s\n", ui.Dim("= "+s.Formula))
		}
		fmt.Fprintf(w, "  %s\n", ui.Dim("rule: "+OverallRule))
	}
	for _, p := range s.Pros {
		fmt.Fprintf(w, "  + %s\n", p)
	}
	for _, c := range s.Cons {
		fmt.Fprintf(w, "  - %s\n", c)
	}
}
