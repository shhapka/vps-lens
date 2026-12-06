// Package report defines the versioned JSON schema, verdict grading and text/markdown rendering.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/shhapka/vps-lens/internal/tested/cpubench"
	"github.com/shhapka/vps-lens/internal/tested/disk"
	"github.com/shhapka/vps-lens/internal/tested/ipcheck"
	"github.com/shhapka/vps-lens/internal/tested/long"
	"github.com/shhapka/vps-lens/internal/tested/netbench"
	"github.com/shhapka/vps-lens/internal/tested/sysinfo"
)

// Badge is one area grade.
type Badge struct {
	Area    string   `json:"area"`
	Grade   string   `json:"grade"` // A+ A B C D F
	Summary string   `json:"summary"`
	Reasons []string `json:"reasons,omitempty"`
}

// Report is the full output (schema_version 1).
type Report struct {
	SchemaVersion int                `json:"schema_version"`
	Tool          string             `json:"tool"`
	Version       string             `json:"version"`
	Profile       string             `json:"profile"`
	Only          []string           `json:"only,omitempty"`
	Started       time.Time          `json:"started_at"`
	Finished      time.Time          `json:"finished_at"`
	Seconds       float64            `json:"duration_sec"`
	Timings       map[string]float64 `json:"timings_sec"`
	System        *sysinfo.Info      `json:"system,omitempty"`
	CPU           *cpubench.Result   `json:"cpu,omitempty"`
	Disk          *disk.Result       `json:"disk,omitempty"`
	Net           *netbench.Result   `json:"net,omitempty"`
	IP            *ipcheck.Result    `json:"ip,omitempty"`
	Long          *long.Result       `json:"long,omitempty"`
	Verdict       []Badge            `json:"verdict"`
	Overall       *Summary           `json:"overall,omitempty"`
	Errors        []string           `json:"errors,omitempty"`
}

// WriteJSON writes indented JSON.
func (r *Report) WriteJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(r)
}

var order = map[string]int{"A+": 6, "A": 5, "B": 4, "C": 3, "D": 2, "F": 1}

// Worst returns the lower of two grades.
func Worst(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	if order[a] <= order[b] {
		return a
	}
	return b
}

func down(g string) string {
	switch g {
	case "A+":
		return "A"
	case "A":
		return "B"
	case "B":
		return "C"
	case "C":
		return "D"
	}
	return "F"
}

// GradeCPU grades steal, multi-core scaling and sustained drop.
// A needs: steal avg < 1% (peak < 5%), scaling ≥ 85% of the thread count, sustained drop < 6%.
func GradeCPU(c *cpubench.Result) Badge {
	b := Badge{Area: "CPU"}
	avg := c.StealAvg
	peak := c.StealMax
	g := "A"
	switch {
	case avg >= 15:
		g = "F"
	case avg >= 8:
		g = "D"
	case avg >= 3:
		g = "C"
	case avg >= 1:
		g = "B"
	}
	if avg >= 1 {
		b.Reasons = append(b.Reasons, fmt.Sprintf("steal avg %.1f%% (<1%% for A) → %s", avg, g))
	}
	pg := ""
	switch {
	case peak >= 20:
		pg = "D"
	case peak >= 10:
		pg = "C"
	case peak >= 5:
		pg = "B"
	}
	if pg != "" {
		g = Worst(g, pg)
		b.Reasons = append(b.Reasons, fmt.Sprintf("steal peak %.1f%% (<5%% for A) → %s", peak, pg))
	}
	if c.Threads > 1 && c.Scaling > 0 {
		sg := ""
		switch {
		case c.Scaling < 50:
			sg = "D"
		case c.Scaling < 70:
			sg = "C"
		case c.Scaling < 85:
			sg = "B"
		}
		if sg != "" {
			g = Worst(g, sg)
			b.Reasons = append(b.Reasons, fmt.Sprintf("multi-core scaling %.0f%% over %d threads (≥85%% for A) → %s", c.Scaling, c.Threads, sg))
		}
	}
	if s := c.Sustained; s != nil {
		sg := ""
		switch {
		case s.DropPct >= 25:
			sg = "D"
		case s.DropPct >= 12:
			sg = "C"
		case s.DropPct >= 6:
			sg = "B"
		}
		if sg != "" {
			g = Worst(g, sg)
			b.Reasons = append(b.Reasons, fmt.Sprintf("sustained drop %.0f%% over %.0f s (<6%% for A) → %s", s.DropPct, s.Seconds, sg))
		}
	}
	b.Grade = g
	if peak > avg {
		b.Summary = fmt.Sprintf("%.0f/%.0f pts · steal %.1f%% (peak %.1f%%)", c.ScoreSingle, c.ScoreMulti, avg, peak)
	} else {
		b.Summary = fmt.Sprintf("%.0f/%.0f pts · steal %.1f%%", c.ScoreSingle, c.ScoreMulti, avg)
	}
	return b
}

func iopsGrade(iops float64, a, b, c, d float64) string {
	switch {
	case iops >= a:
		return "A"
	case iops >= b:
		return "B"
	case iops >= c:
		return "C"
	case iops >= d:
		return "D"
	}
	return "F"
}

// GradeDisk grades 4K QD16 random read/write IOPS and sequential throughput.
// A needs: 4K random read ≥ 50k IOPS, 4K random write ≥ 30k IOPS, seq write ≥ 100 MB/s, no cache cliff.
func GradeDisk(d *disk.Result) Badge {
	b := Badge{Area: "Disk"}
	if d.Error != "" || d.RandRead == nil || d.RandWrite == nil {
		b.Grade, b.Summary = "?", "not measured"
		if d.Error != "" {
			b.Reasons = []string{d.Error}
		}
		return b
	}
	rg := iopsGrade(d.RandRead.IOPS, 50000, 15000, 4000, 1000)
	wg := iopsGrade(d.RandWrite.IOPS, 30000, 8000, 2000, 500)
	if rg != "A" {
		b.Reasons = append(b.Reasons, fmt.Sprintf("4K rand read %s IOPS (<50k for A) → %s", kfmt(d.RandRead.IOPS), rg))
	}
	if wg != "A" {
		b.Reasons = append(b.Reasons, fmt.Sprintf("4K rand write %s IOPS (<30k for A) → %s", kfmt(d.RandWrite.IOPS), wg))
	}
	g := Worst(rg, wg)
	if d.SeqWrite != nil && d.SeqWrite.MBps < 100 {
		sg := down(iopsGrade(d.SeqWrite.MBps, 1000, 400, 150, 50))
		g = Worst(g, sg)
		b.Reasons = append(b.Reasons, fmt.Sprintf("seq write %.0f MB/s (≥100 MB/s expected) → %s", d.SeqWrite.MBps, sg))
	}
	if d.SustMBps > 0 && d.BurstMBps > 0 && d.SustMBps < d.BurstMBps*0.5 {
		g = Worst(g, "C")
		b.Reasons = append(b.Reasons, fmt.Sprintf("write cache cliff %.0f→%.0f MB/s (sustained <50%% of burst) → C", d.BurstMBps, d.SustMBps))
	}
	if !d.Direct {
		b.Reasons = append(b.Reasons, "no O_DIRECT ("+d.Mode+"): page cache may inflate the numbers")
	}
	b.Grade = g
	b.Summary = fmt.Sprintf("%s/%s IOPS 4K · %s", kfmt(d.RandRead.IOPS), kfmt(d.RandWrite.IOPS), mbfmt(seqMB(d)))
	return b
}

func seqMB(d *disk.Result) float64 {
	if d.SeqRead != nil {
		return d.SeqRead.MBps
	}
	if d.SeqWrite != nil {
		return d.SeqWrite.MBps
	}
	return 0
}

// GradeNet grades best throughput, bufferbloat and loss.
// A needs: best download ≥ 900 Mbps, bufferbloat grade A, < 2% loss to every reachable mirror.
func GradeNet(n *netbench.Result) Badge {
	b := Badge{Area: "Net"}
	g := iopsGrade(n.BestDL, 900, 400, 100, 30)
	switch {
	case n.BestDL == 0:
		g = "F"
		b.Reasons = append(b.Reasons, "no download succeeded → F")
	case g != "A":
		b.Reasons = append(b.Reasons, fmt.Sprintf("download %s (<900 Mbps for A) → %s", mbps(n.BestDL), g))
	}
	if n.BloatGrade != "" {
		bg := n.BloatGrade
		if bg == "A+" {
			bg = "A"
		}
		g = Worst(g, bg)
		if order[bg] <= order["B"] {
			b.Reasons = append(b.Reasons, fmt.Sprintf("bufferbloat +%.0f ms under load (grade %s) → %s", n.BloatMs, n.BloatGrade, bg))
		}
	}
	lossy, worst, worstName := 0, 0.0, ""
	for _, p := range n.Pings {
		if p.Recv > 0 && p.LossPct >= 2 {
			lossy++
			if p.LossPct > worst {
				worst, worstName = p.LossPct, p.City
			}
		}
	}
	if lossy > 0 {
		g = Worst(g, down(g))
		b.Reasons = append(b.Reasons, fmt.Sprintf("packet loss ≥2%% to %d mirror(s), worst %.1f%% (%s) → −1 grade", lossy, worst, worstName))
	}
	b.Grade = g
	b.Summary = fmt.Sprintf("%s↓ %s↑ · bloat +%.0f ms", mbps(n.BestDL), mbps(n.BestUL), n.BloatMs)
	return b
}

// GradeIP maps the cleanliness score (A ≥ 90, B ≥ 75, C ≥ 60, D ≥ 40).
// Reasons list every deduction from 100; they are recomputed from the raw data so
// that old saved reports (whose notes had no points) render the same way.
func GradeIP(ip *ipcheck.Result) Badge {
	b := Badge{Area: "IP"}
	s := ip.Score
	pens := ipcheck.Penalties(ip)
	if len(ip.Geo) > 0 || ip.DNSBL != nil || len(ip.Services) > 0 {
		s = 100
		for _, p := range pens {
			s -= p.Points
		}
		s = max(s, 0)
	}
	switch {
	case s >= 90:
		b.Grade = "A"
	case s >= 75:
		b.Grade = "B"
	case s >= 60:
		b.Grade = "C"
	case s >= 40:
		b.Grade = "D"
	default:
		b.Grade = "F"
	}
	sort.SliceStable(pens, func(i, j int) bool { return pens[i].Points > pens[j].Points })
	for _, p := range pens {
		b.Reasons = append(b.Reasons, fmt.Sprintf("−%d %s", p.Points, p.Text))
	}
	if b.Grade != "A" {
		b.Reasons = append(b.Reasons, fmt.Sprintf("score %d/100 (≥90 for A) → %s", s, b.Grade))
	}
	known := strings.Join(b.Reasons, "\n")
	for _, n := range ip.Notes { // notes without a penalty (DPI, offline)
		if strings.HasPrefix(n, "DPI") || strings.HasPrefix(n, "no public IP") {
			if !strings.Contains(known, n) {
				b.Reasons = append(b.Reasons, n)
			}
		}
	}
	if len(pens) == 0 && len(ip.Geo) == 0 && ip.DNSBL == nil && len(ip.Services) == 0 {
		b.Reasons = ip.Notes
	}
	parts := []string{fmt.Sprintf("%d/100", s)}
	if ip.Country != "" {
		parts = append(parts, ip.Country)
	}
	if ip.Hosting {
		parts = append(parts, "hosting")
	}
	if ip.DNSBL != nil {
		parts = append(parts, fmt.Sprintf("%d DNSBL", len(ip.DNSBL.Listed)))
	}
	parts = append(parts, fmt.Sprintf("%d/%d services ok", countOK(ip.Services), len(ip.Services)))
	b.Summary = strings.Join(parts, " · ")
	return b
}

func countOK(ss []ipcheck.Service) int {
	n := 0
	for _, s := range ss {
		if s.Status == "ok" {
			n++
		}
	}
	return n
}

// Grade fills r.Verdict from the available sections.
func (r *Report) Grade() {
	r.Verdict = nil
	if r.CPU != nil {
		r.Verdict = append(r.Verdict, GradeCPU(r.CPU))
	}
	if r.Disk != nil {
		r.Verdict = append(r.Verdict, GradeDisk(r.Disk))
	}
	if r.Net != nil {
		r.Verdict = append(r.Verdict, GradeNet(r.Net))
	}
	if r.IP != nil {
		r.Verdict = append(r.Verdict, GradeIP(r.IP))
	}
	if r.Long != nil {
		r.Verdict = append(r.Verdict, GradeLong(r.Long))
	}
	r.summarize()
}

// GradeLong grades the monitoring phase.
// A needs: steal max < 2%, CPU ops cv < 5%, packet loss < 1% to every target.
func GradeLong(l *long.Result) Badge {
	b := Badge{Area: "Long"}
	g := "A"
	switch {
	case l.StealMax >= 5:
		g = "C"
		b.Reasons = append(b.Reasons, fmt.Sprintf("steal max %.1f%% (<2%% for A) → C", l.StealMax))
	case l.StealMax >= 2:
		g = "B"
		b.Reasons = append(b.Reasons, fmt.Sprintf("steal max %.1f%% (<2%% for A) → B", l.StealMax))
	}
	switch {
	case l.CPUCV >= 10:
		g = Worst(g, "C")
		b.Reasons = append(b.Reasons, fmt.Sprintf("cpu cv %.1f%% (<5%% for A) → C", l.CPUCV))
	case l.CPUCV >= 5:
		g = Worst(g, "B")
		b.Reasons = append(b.Reasons, fmt.Sprintf("cpu cv %.1f%% (<5%% for A) → B", l.CPUCV))
	}
	loss, lossName := 0.0, ""
	spikes := 0
	for _, t := range l.Targets {
		if t.LossPct > loss {
			loss, lossName = t.LossPct, t.City
		}
		spikes += t.Spikes
	}
	switch {
	case loss >= 5:
		g = Worst(g, "D")
		b.Reasons = append(b.Reasons, fmt.Sprintf("packet loss %.2f%% to %s (<1%% for A) → D", loss, lossName))
	case loss >= 1:
		g = Worst(g, "C")
		b.Reasons = append(b.Reasons, fmt.Sprintf("packet loss %.2f%% to %s (<1%% for A) → C", loss, lossName))
	}
	b.Grade = g
	b.Summary = fmt.Sprintf("cpu cv %.1f%% · steal max %.1f%% · loss %.2f%% · %d spikes", l.CPUCV, l.StealMax, loss, spikes)
	return b
}

func kfmt(v float64) string {
	if v >= 1000 {
		return fmt.Sprintf("%.1fk", v/1000)
	}
	return fmt.Sprintf("%.0f", v)
}

func mbfmt(v float64) string {
	if v >= 1000 {
		return fmt.Sprintf("%.2f GB/s", v/1000)
	}
	return fmt.Sprintf("%.0f MB/s", v)
}

func mbps(v float64) string {
	if v >= 1000 {
		return fmt.Sprintf("%.2f Gbps", v/1000)
	}
	return fmt.Sprintf("%.0f Mbps", v)
}

func bytesFmt(b uint64) string {
	const g = 1 << 30
	if b >= g {
		return fmt.Sprintf("%.1f GiB", float64(b)/g)
	}
	return fmt.Sprintf("%d MiB", b>>20)
}
