package main

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/rivo/uniseg"
	testedreport "github.com/shhapka/vps-lens/internal/tested/report"
)

const (
	ansiTitle   = "\x1b[1m"
	ansiAccent  = "\x1b[1;36m"
	ansiBorder  = "\x1b[90m"
	ansiSuccess = "\x1b[1;32m"
	ansiPartial = "\x1b[1;33m"
	ansiError   = "\x1b[1;31m"
	ansiMeasure = "\x1b[36m"
	ansiWait    = "\x1b[35m"
	ansiTrack   = "\x1b[2m"
	ansiReset   = "\x1b[0m"
)

type textDisplay struct {
	width     int
	terminal  bool
	panels    bool
	color     bool
	trueColor bool
	color256  bool
}

type reportCard struct {
	title      string
	metric     string
	caption    string
	rows       []reportField
	chart      reportChart
	trend      []float64
	problem    string
	benchmarks []testedreport.Table
	body       string
}

type reportField struct{ label, value string }
type reportSpan struct{ text, tone string }
type reportLine []reportSpan

func (r report) cards(graphical bool) [4]reportCard {
	cpu := reportCard{title: "Процессор", problem: r.CPU.Error}
	if r.CPU.Model != "" {
		cpu.rows = append(cpu.rows, reportField{"Модель", r.CPU.Model})
	}
	cpu.rows = append(cpu.rows, reportField{"vCPU", fmt.Sprintf("%d · %s", r.CPU.VCPUs, r.CPU.Architecture)})
	var hashRates []chartDatum
	for _, measurement := range r.CPU.SHA256 {
		if measurement.Bytes == 0 {
			continue
		}
		rate := measurement.mibPerSecond()
		value := fmt.Sprintf("%.1f МиБ/с", rate)
		hashRates = append(hashRates, chartDatum{fmt.Sprintf("×%d", measurement.Workers), value, rate, ansiMeasure})
		if measurement.Workers == 1 {
			cpu.metric, cpu.caption = value, "SHA-256 · 1 поток"
		} else if !graphical {
			cpu.rows = append(cpu.rows, reportField{fmt.Sprintf("SHA-256 ×%d", measurement.Workers), value})
		}
	}
	if graphical && len(hashRates) > 1 {
		cpu.chart = reportChart{title: "SHA-256 · потоки", values: hashRates}
		cpu.metric, cpu.caption = "", ""
	} else if graphical && len(hashRates) == 1 && cpu.metric == "" {
		cpu.metric, cpu.caption = hashRates[0].value, "SHA-256 "+hashRates[0].label
	}
	if r.CPU.StealPercent != nil {
		steal := *r.CPU.StealPercent
		value := fmt.Sprintf("%.2f %%", steal)
		if graphical && len(hashRates) < 2 {
			cpu.chart = reportChart{
				title: "Ожидание гипервизора · CPU steal",
				scale: 100, values: []chartDatum{{"Доля", value, steal, ansiWait}},
			}
		} else {
			cpu.rows = append(cpu.rows, reportField{"CPU steal", value + " · ожидание гипервизора"})
		}
	}

	disk := reportCard{title: "Диск", problem: r.Disk.Error}
	if r.Disk.Read != nil {
		disk.metric = fmt.Sprintf("%.1f МиБ/с", r.Disk.Read.mibPerSecond())
		disk.caption = fmt.Sprintf("Чтение · %d МиБ", r.Disk.Read.Bytes/(1<<20))
		if r.Disk.Write != nil {
			writeRate := r.Disk.Write.mibPerSecond()
			write := fmt.Sprintf("%.1f МиБ/с", writeRate)
			if graphical {
				disk.chart = reportChart{
					title: fmt.Sprintf("Последовательно · %d МиБ", r.Disk.Read.Bytes/(1<<20)),
					values: []chartDatum{
						{"Чтение", disk.metric, r.Disk.Read.mibPerSecond(), ansiMeasure},
						{"Запись", write, writeRate, ansiWait},
					},
				}
				disk.metric, disk.caption = "", ""
				disk.rows = append(disk.rows, reportField{"Запись", "С синхронизацией"})
			} else {
				disk.rows = append(disk.rows, reportField{"Запись", write + " · с синхронизацией"})
			}
		}
		cache := "Скорость чтения может включать кеш"
		if r.Disk.ReadCacheAdvice == "requested" {
			cache = "Сброс страниц файла запрошен"
		}
		disk.rows = append(disk.rows, reportField{"Кеш", cache})
	} else if r.Disk.Write != nil {
		disk.metric = fmt.Sprintf("%.1f МиБ/с", r.Disk.Write.mibPerSecond())
		disk.caption = fmt.Sprintf("Запись с синхронизацией · %d МиБ", r.Disk.Write.Bytes/(1<<20))
	}
	disk.rows = append(disk.rows, reportField{"Каталог", r.Disk.Directory})
	appendDiskDetails(&disk, r.Disk)

	network := reportCard{title: "Сеть", problem: r.Network.Error}
	if r.Network.Download != nil {
		network.metric = fmt.Sprintf("%.1f Мбит/с", r.Network.Download.megabitsPerSecond())
		network.caption = fmt.Sprintf("Загрузка · %d МиБ", r.Network.Download.Bytes/(1<<20))
	}
	if r.Network.ResponseMS != nil {
		responseMS := *r.Network.ResponseMS
		response := fmt.Sprintf("%.1f мс", responseMS)
		if graphical && r.Network.Download != nil {
			transferMS := r.Network.Download.DurationMS
			network.chart = reportChart{
				title: "Этапы загрузки", stacked: true,
				values: []chartDatum{
					{"До заголовков", response, responseMS, ansiWait},
					{"Передача", fmt.Sprintf("%.1f мс", transferMS), transferMS, ansiMeasure},
				},
			}
		} else {
			network.rows = append(network.rows, reportField{"До заголовков", response})
		}
	}
	network.rows = append(network.rows, reportField{"Точка", r.Network.Target})
	if r.Network.Details != nil {
		appendNetworkDetails(&network, r.Network.Details, graphical)
	}

	ip := reportCard{title: "Публичный IP", problem: r.IP.Error}
	if r.IP.IPv4 != nil && r.IP.IPv6 != nil {
		for _, result := range []struct {
			label string
			probe *ipProbe
		}{{"IPv4", r.IP.IPv4}, {"IPv6", r.IP.IPv6}} {
			value := result.probe.Address
			if value == "" {
				value = "Адрес не получен"
			}
			ip.rows = append(ip.rows, reportField{result.label, value})
			appendIPDetails(&ip, result.label, result.probe)
		}
		ip.rows = append(ip.rows, reportField{"Сервис", "ipify"})
	} else {
		ip.metric, ip.caption = r.IP.Address, r.IP.Family
		ip.rows = append(ip.rows, reportField{"Сервис", r.IP.Target})
		appendIPDetails(&ip, r.IP.Family, &r.IP.ipProbe)
	}
	cards := [4]reportCard{cpu, disk, network, ip}
	attachReferenceTables(r, &cards)
	return cards
}

func (r report) title() string {
	name := "VPS Lens " + r.Version
	if r.Profile == "long" {
		name += " · Длительный мониторинг"
	} else if r.Profile == "full" && r.plan.only == testAll {
		name += " · Полный прогон"
	}
	return name
}

func (r report) status() (string, string) {
	completed := r.completedChecks()
	total := r.plan.count()
	status := fmt.Sprintf("Выполнено %d из %d проверок.", completed, total)
	if total == 1 {
		status = "Проверка выполнена."
		if completed == 0 {
			status = "Проверка завершилась с ошибкой."
		}
	}
	statusTone := ansiSuccess
	if completed < total {
		statusTone = ansiPartial
	}
	return status, statusTone
}

func (r report) text(display textDisplay) string {
	var out strings.Builder
	name := r.title()
	status, statusTone := r.status()
	completed, total := r.completedChecks(), r.plan.count()
	when := "Замер " + r.StartedAt.Format("2006-01-02 15:04:05 MST")

	if display.panels && cellWidth(name)+cellWidth(status)+total+5 <= display.width {
		marker := display.paint(strings.Repeat("■", completed), ansiSuccess) + display.paint(strings.Repeat("□", total-completed), ansiPartial)
		gap := strings.Repeat(" ", display.width-cellWidth(name)-cellWidth(status)-total-2)
		fmt.Fprintf(&out, "%s%s%s  %s\n", display.paint(name, ansiAccent), gap, marker, display.paint(status, statusTone))
		fmt.Fprintln(&out, when)
	} else {
		for _, value := range []reportSpan{{name, ansiAccent}, {when, ""}, {status, statusTone}} {
			for _, line := range wrapCells(value.text, display.width) {
				fmt.Fprintln(&out, display.paint(line, value.tone))
			}
		}
	}

	columns, cardWidth := 1, display.width
	if display.panels && display.width >= 90 && r.Profile != "full" && total == 4 {
		columns, cardWidth = 2, (display.width-2)/2
	}
	allCards := r.cards(display.panels)
	cards := allCards[:]
	if total == 1 {
		cards = cards[r.plan.only-1 : r.plan.only]
	}
	if r.System != nil {
		cards = append([]reportCard{referenceSystemCard(r.System)}, cards...)
		columns, cardWidth = 1, display.width
	}
	if r.plan.monitor {
		cards = append(cards, referenceMonitorCard(r))
	}
	for offset := 0; offset < len(cards); offset += columns {
		fmt.Fprintln(&out)
		left := cards[offset]
		if !display.panels {
			for _, line := range left.lines(display.width) {
				fmt.Fprintln(&out, display.drawLine(line))
			}
			continue
		}
		leftLines := left.lines(cardWidth - 4)
		if columns == 1 {
			fmt.Fprintln(&out, strings.Join(display.frame(leftLines, cardWidth), "\n"))
			continue
		}
		rightLines := cards[offset+1].lines(cardWidth - 4)
		leftFrame, rightFrame := display.frame(leftLines, cardWidth), display.frame(rightLines, cardWidth)
		for row := 0; row < max(len(leftFrame), len(rightFrame)); row++ {
			if row < len(leftFrame) {
				out.WriteString(leftFrame[row])
			} else {
				out.WriteString(strings.Repeat(" ", cardWidth))
			}
			if row < len(rightFrame) {
				out.WriteString("  " + rightFrame[row])
			}
			out.WriteByte('\n')
		}
	}
	out.WriteString(display.renderVerdict(r.Verdict))
	return out.String()
}

func (card reportCard) lines(width int) []reportLine {
	var lines []reportLine
	add := func(text, tone string) {
		for _, line := range wrapCells(text, width) {
			lines = append(lines, reportLine{{line, tone}})
		}
	}
	add(card.title, ansiTitle)
	if card.metric != "" {
		lines = append(lines, reportLine{})
		add(card.metric, ansiAccent)
		add(card.caption, "")
	}
	if len(card.chart.values) != 0 {
		lines = append(lines, nil)
		lines = append(lines, card.chart.lines(width)...)
	}
	if len(card.trend) != 0 {
		lines = append(lines, nil)
		lines = append(lines, hashTrend(card.trend, width)...)
	}
	if len(card.rows) > 0 {
		lines = append(lines, reportLine{})
	}
	labelWidth := 0
	for _, row := range card.rows {
		labelWidth = max(labelWidth, cellWidth(row.label))
	}
	valueWidth := width - labelWidth - 2
	for _, row := range card.rows {
		// Keep a URL or path on one line when it fits without the field label.
		valueCells := cellWidth(row.value)
		valueFitsOwnLine := valueCells > valueWidth && valueCells <= width-2 && strings.IndexFunc(row.value, unicode.IsSpace) == -1
		if valueWidth < 14 || valueFitsOwnLine {
			add(row.label, "")
			indent := min(2, max(0, width-1))
			for _, line := range wrapCells(row.value, width-indent) {
				lines = append(lines, reportLine{{text: strings.Repeat(" ", indent) + line}})
			}
			continue
		}
		label := padCells(row.label, labelWidth)
		for index, value := range wrapCells(row.value, valueWidth) {
			if index > 0 {
				label = strings.Repeat(" ", labelWidth)
			}
			lines = append(lines, reportLine{{text: label + "  " + value}})
		}
	}
	for _, table := range card.benchmarks {
		lines = append(lines, nil)
		lines = append(lines, benchmarkTableLines(table, width)...)
	}
	if card.body != "" {
		lines = append(lines, nil)
		for _, row := range strings.Split(card.body, "\n") {
			add(row, "")
		}
	}
	if card.problem != "" {
		lines = append(lines, reportLine{})
		add("Ошибка — "+card.problem, ansiError)
	}
	return lines
}

func (display textDisplay) frame(lines []reportLine, width int) []string {
	frame := make([]string, 0, len(lines)+2)
	rule := strings.Repeat("─", width-2)
	frame = append(frame, display.paint("╭"+rule+"╮", ansiBorder))
	border := display.paint("│", ansiBorder)
	for _, line := range lines {
		padding := strings.Repeat(" ", max(0, width-4-line.width()))
		frame = append(frame, border+" "+display.drawLine(line)+padding+" "+border)
	}
	return append(frame, display.paint("╰"+rule+"╯", ansiBorder))
}

func (display textDisplay) paint(value, tone string) string {
	if display.color && tone != "" && value != "" {
		if color, ok := chartColors[tone]; ok {
			switch {
			case display.trueColor:
				tone = color.trueColor
			case display.color256:
				tone = color.color256
			default:
				tone = color.basic
			}
			return tone + value + ansiReset
		}
		if display.trueColor {
			switch tone {
			case ansiAccent:
				tone = "\x1b[1;38;2;112;230;215m"
			case ansiMeasure:
				tone = "\x1b[38;2;112;230;215m"
			case ansiWait:
				tone = "\x1b[38;2;174;161;247m"
			case ansiTrack:
				tone = "\x1b[38;2;104;124;144m"
			}
		}
		return tone + value + ansiReset
	}
	return value
}

func (line reportLine) width() int {
	width := 0
	for _, span := range line {
		width += cellWidth(span.text)
	}
	return width
}

func (display textDisplay) drawLine(line reportLine) string {
	var rendered strings.Builder
	for _, span := range line {
		rendered.WriteString(display.paint(span.text, span.tone))
	}
	return rendered.String()
}

func cellWidth(value string) int { return uniseg.StringWidth(value) }

func padCells(value string, width int) string {
	return value + strings.Repeat(" ", max(0, width-cellWidth(value)))
}

func wrapCells(value string, width int) []string {
	value = strings.Map(func(character rune) rune {
		if unicode.IsControl(character) {
			return ' '
		}
		return character
	}, value)
	if value == "" {
		return []string{""}
	}
	width = max(1, width)
	var lines []string
	for value != "" {
		clusters := uniseg.NewGraphemes(value)
		cells, end, breakAt := 0, 0, 0
		for clusters.Next() {
			clusterWidth := clusters.Width()
			if end > 0 && cells+clusterWidth > width {
				break
			}
			cells += clusterWidth
			_, end = clusters.Positions()
			if clusters.LineBreak() == uniseg.LineCanBreak {
				breakAt = end
			}
		}
		if end < len(value) && breakAt > 0 {
			end = breakAt
		}
		lines = append(lines, strings.TrimRightFunc(value[:end], unicode.IsSpace))
		value = strings.TrimLeftFunc(value[end:], unicode.IsSpace)
	}
	return lines
}
