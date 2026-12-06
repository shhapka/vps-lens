package main

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/rivo/uniseg"
)

const (
	ansiTitle   = "\x1b[1m"
	ansiAccent  = "\x1b[1;36m"
	ansiBorder  = "\x1b[90m"
	ansiSuccess = "\x1b[1;32m"
	ansiPartial = "\x1b[1;33m"
	ansiError   = "\x1b[1;31m"
	ansiReset   = "\x1b[0m"
)

type textDisplay struct {
	width  int
	panels bool
	color  bool
}

type reportCard struct {
	title   string
	metric  string
	caption string
	rows    []reportField
	problem string
}

type reportField struct{ label, value string }
type reportLine struct{ text, tone string }

func (r report) cards() [4]reportCard {
	cpu := reportCard{title: "Процессор", problem: r.CPU.Error}
	if r.CPU.Model != "" {
		cpu.rows = append(cpu.rows, reportField{"Модель", r.CPU.Model})
	}
	cpu.rows = append(cpu.rows, reportField{"vCPU", fmt.Sprintf("%d · %s", r.CPU.VCPUs, r.CPU.Architecture)})
	for _, measurement := range r.CPU.SHA256 {
		if measurement.Bytes == 0 {
			continue
		}
		value := fmt.Sprintf("%.1f МиБ/с", measurement.mibPerSecond())
		if measurement.Workers == 1 {
			cpu.metric, cpu.caption = value, "SHA-256 · 1 поток"
		} else {
			cpu.rows = append(cpu.rows, reportField{fmt.Sprintf("SHA-256 ×%d", measurement.Workers), value})
		}
	}
	if r.CPU.StealPercent != nil {
		cpu.rows = append(cpu.rows, reportField{"CPU steal", fmt.Sprintf("%.2f %% · ожидание гипервизора", *r.CPU.StealPercent)})
	}

	disk := reportCard{title: "Диск", problem: r.Disk.Error}
	if r.Disk.Read != nil {
		disk.metric = fmt.Sprintf("%.1f МиБ/с", r.Disk.Read.mibPerSecond())
		disk.caption = fmt.Sprintf("Чтение · %d МиБ", r.Disk.Read.Bytes/(1<<20))
		if r.Disk.Write != nil {
			write := fmt.Sprintf("%.1f МиБ/с · с синхронизацией", r.Disk.Write.mibPerSecond())
			disk.rows = append(disk.rows, reportField{"Запись", write})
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

	network := reportCard{title: "Сеть", problem: r.Network.Error}
	if r.Network.Download != nil {
		network.metric = fmt.Sprintf("%.1f Мбит/с", r.Network.Download.megabitsPerSecond())
		network.caption = fmt.Sprintf("Загрузка · %d МиБ", r.Network.Download.Bytes/(1<<20))
	}
	if r.Network.ResponseMS != nil {
		network.rows = append(network.rows, reportField{"До заголовков", fmt.Sprintf("%.1f мс", *r.Network.ResponseMS)})
	}
	network.rows = append(network.rows, reportField{"Точка", r.Network.Target})

	ip := reportCard{title: "Публичный IP", metric: r.IP.Address, caption: r.IP.Family, problem: r.IP.Error}
	ip.rows = append(ip.rows, reportField{"Сервис", r.IP.Target})
	return [4]reportCard{cpu, disk, network, ip}
}

func (r report) text(display textDisplay) string {
	var out strings.Builder
	name := "VPS Lens " + r.Version
	completed := r.completedChecks()
	status := fmt.Sprintf("Выполнено %d из 4 проверок.", completed)
	when := "Замер " + r.StartedAt.Format("2006-01-02 15:04:05 MST")
	statusTone := ansiSuccess
	if completed < 4 {
		statusTone = ansiPartial
	}

	if display.panels && cellWidth(name)+cellWidth(status)+9 <= display.width {
		marker := display.paint(strings.Repeat("■", completed), ansiSuccess) + display.paint(strings.Repeat("□", 4-completed), ansiPartial)
		gap := strings.Repeat(" ", display.width-cellWidth(name)-cellWidth(status)-6)
		fmt.Fprintf(&out, "%s%s%s  %s\n", display.paint(name, ansiAccent), gap, marker, display.paint(status, statusTone))
		fmt.Fprintln(&out, when)
	} else {
		for _, value := range []reportLine{{name, ansiAccent}, {when, ""}, {status, statusTone}} {
			for _, line := range wrapCells(value.text, display.width) {
				fmt.Fprintln(&out, display.paint(line, value.tone))
			}
		}
	}

	columns, cardWidth := 1, display.width
	if display.panels && display.width >= 90 {
		columns, cardWidth = 2, (display.width-2)/2
	}
	cards := r.cards()
	for offset := 0; offset < len(cards); offset += columns {
		fmt.Fprintln(&out)
		left := cards[offset]
		if !display.panels {
			for _, line := range left.lines(display.width) {
				fmt.Fprintln(&out, line.text)
			}
			continue
		}
		leftLines := left.lines(cardWidth - 4)
		if columns == 1 {
			fmt.Fprintln(&out, strings.Join(display.frame(leftLines, cardWidth, len(leftLines)), "\n"))
			continue
		}
		rightLines := cards[offset+1].lines(cardWidth - 4)
		height := max(len(leftLines), len(rightLines))
		leftFrame, rightFrame := display.frame(leftLines, cardWidth, height), display.frame(rightLines, cardWidth, height)
		for row, line := range leftFrame {
			fmt.Fprintf(&out, "%s  %s\n", line, rightFrame[row])
		}
	}
	return out.String()
}

func (card reportCard) lines(width int) []reportLine {
	var lines []reportLine
	add := func(text, tone string) {
		for _, line := range wrapCells(text, width) {
			lines = append(lines, reportLine{line, tone})
		}
	}
	add(card.title, ansiTitle)
	if card.metric != "" {
		lines = append(lines, reportLine{})
		add(card.metric, ansiAccent)
		add(card.caption, "")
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
				lines = append(lines, reportLine{text: strings.Repeat(" ", indent) + line})
			}
			continue
		}
		label := padCells(row.label, labelWidth)
		for index, value := range wrapCells(row.value, valueWidth) {
			if index > 0 {
				label = strings.Repeat(" ", labelWidth)
			}
			lines = append(lines, reportLine{text: label + "  " + value})
		}
	}
	if card.problem != "" {
		lines = append(lines, reportLine{})
		add("Ошибка — "+card.problem, ansiError)
	}
	return lines
}

func (display textDisplay) frame(lines []reportLine, width, height int) []string {
	frame := make([]string, 0, height+2)
	rule := strings.Repeat("─", width-2)
	frame = append(frame, display.paint("╭"+rule+"╮", ansiBorder))
	border := display.paint("│", ansiBorder)
	for row := 0; row < height; row++ {
		var line reportLine
		if row < len(lines) {
			line = lines[row]
		}
		padding := strings.Repeat(" ", max(0, width-4-cellWidth(line.text)))
		frame = append(frame, border+" "+display.paint(line.text, line.tone)+padding+" "+border)
	}
	return append(frame, display.paint("╰"+rule+"╯", ansiBorder))
}

func (display textDisplay) paint(value, tone string) string {
	if display.color && tone != "" && value != "" {
		return tone + value + ansiReset
	}
	return value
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
