package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rivo/uniseg"
	testedreport "github.com/shhapka/vps-lens/internal/tested/report"
)

var terminalColors = map[string]chartColor{
	ansiAccent:  {"\x1b[1;38;2;135;194;255m", "\x1b[1;38;5;117m", ansiAccent},
	ansiMeasure: {"\x1b[38;2;135;194;255m", "\x1b[38;5;117m", ansiMeasure},
	ansiBorder:  {"\x1b[38;2;91;112;136m", "\x1b[38;5;60m", ansiBorder},
	ansiTrack:   {"\x1b[38;2;163;177;194m", "\x1b[38;5;250m", ansiTrack},
	ansiSuccess: {"\x1b[1;38;2;120;219;179m", "\x1b[1;38;5;121m", ansiSuccess},
	ansiPartial: {"\x1b[1;38;2;244;200;128m", "\x1b[1;38;5;222m", ansiPartial},
	ansiError:   {"\x1b[1;38;2;255;148;151m", "\x1b[1;38;5;210m", ansiError},
	ansiWait:    {"\x1b[38;2;186;170;249m", "\x1b[38;5;147m", ansiWait},
}

func textRows(text, tone string, width int) []reportLine {
	rows := wrapCells(text, width)
	lines := make([]reportLine, 0, len(rows))
	for _, row := range rows {
		lines = append(lines, reportLine{{text: row, tone: tone}})
	}
	return lines
}

func (display textDisplay) lines(lines []reportLine) []string {
	rendered := make([]string, 0, len(lines))
	for _, line := range lines {
		rendered = append(rendered, display.drawLine(line))
	}
	return rendered
}

func (display textDisplay) contentWidth(width int) int {
	if display.panels && width >= 8 {
		return width - 4
	}
	return max(1, width)
}

func (display textDisplay) panel(title, badge reportSpan, body []reportLine, width int) []string {
	content := display.contentWidth(width)
	if !display.panels || width < 8 {
		head := textRows(title.text, title.tone, content)
		if badge.text != "" {
			head = append(head, textRows(badge.text, badge.tone, content)...)
		}
		return display.lines(append(head, body...))
	}

	border := func(text string) string { return display.paint(text, ansiBorder) }
	remaining := width - 4
	top := border("╭─")
	var head []reportLine
	if title.text != "" {
		if n := cellWidth(title.text) + 2; n <= remaining {
			top += display.paint(" "+title.text+" ", title.tone)
			remaining -= n
		} else {
			head = append(head, textRows(title.text, title.tone, content)...)
		}
	}
	right := ""
	if badge.text != "" {
		if n := cellWidth(badge.text) + 2; n < remaining {
			right = display.paint(" "+badge.text+" ", badge.tone)
			remaining -= n
		} else {
			head = append(head, textRows(badge.text, badge.tone, content)...)
		}
	}
	result := []string{top + border(strings.Repeat("─", remaining)) + right + border("─╮")}
	for _, line := range append(head, body...) {
		padding := strings.Repeat(" ", max(0, content-line.width()))
		result = append(result, border("│")+" "+display.drawLine(line)+padding+" "+border("│"))
	}
	return append(result, border("╰"+strings.Repeat("─", width-2)+"╯"))
}

func (display textDisplay) heading(title, meta string) string {
	var out strings.Builder
	const brand = "VPS Lens"
	head := reportLine{}
	if rest, ok := strings.CutPrefix(title, brand); ok {
		head = append(head, reportSpan{brand, ansiAccent}, reportSpan{rest, ansiTitle})
	} else {
		head = append(head, reportSpan{title, ansiTitle})
	}
	gap := display.width - head.width() - cellWidth(meta)
	if head.width() <= display.width && (meta == "" || gap >= 3) {
		if meta != "" {
			head = append(head, reportSpan{text: strings.Repeat(" ", gap)}, reportSpan{meta, ansiTrack})
		}
		fmt.Fprintln(&out, display.drawLine(head))
	} else {
		for _, line := range textRows(title, ansiTitle, display.width) {
			fmt.Fprintln(&out, display.drawLine(line))
		}
		if meta != "" {
			for _, line := range textRows(meta, ansiTrack, display.width) {
				fmt.Fprintln(&out, display.drawLine(line))
			}
		}
	}
	if display.panels {
		marker := strings.Repeat("━", min(4, display.width))
		rule := strings.Repeat("─", max(0, display.width-cellWidth(marker)))
		fmt.Fprintln(&out, display.paint(marker, ansiAccent)+display.paint(rule, ansiBorder))
	}
	return out.String()
}

func (card reportCard) render(display textDisplay, width int) []string {
	body := card.lines(display.contentWidth(width))
	var lines []string
	if card.title != "" || card.badge.text != "" || len(body) != 0 {
		lines = display.panel(reportSpan{card.title, ansiTitle}, card.badge, body, width)
	}
	for _, section := range card.sections {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, section.render(display, width)...)
	}
	return lines
}

func (card *reportCard) addTable(table reportTable) {
	if card != nil && len(table.rows) > 0 {
		card.tables = append(card.tables, table)
	}
}

func (card *reportCard) addMetrics(metrics ...reportField) {
	if card != nil {
		card.metrics = append(card.metrics, metrics...)
	}
}

func metricRows(metrics []reportField, width int) []reportLine {
	var lines []reportLine
	labels := 0
	for _, metric := range metrics {
		labels = max(labels, cellWidth(metric.label))
	}
	if width >= 72 && len(metrics) > 1 {
		columnWidth := (width - 3) / 2
		for i := 0; i < len(metrics); i += 2 {
			left := metricRows(metrics[i:i+1], columnWidth)
			if i+1 == len(metrics) {
				lines = append(lines, left...)
				break
			}
			right := metricRows(metrics[i+1:i+2], columnWidth)
			for row := 0; row < max(len(left), len(right)); row++ {
				var line reportLine
				if row < len(left) {
					line = append(line, left[row]...)
				}
				if row < len(right) {
					line = append(line, reportSpan{text: strings.Repeat(" ", max(3, columnWidth+3-line.width()))})
					line = append(line, right[row]...)
				}
				lines = append(lines, line)
			}
		}
		return lines
	}
	for _, metric := range metrics {
		if cellWidth(metric.value)+labels+2 <= width {
			lines = append(lines, reportLine{{padCells(metric.label, labels) + "  ", ansiTrack}, {metric.value, ansiAccent}})
			continue
		}
		lines = append(lines, textRows(metric.label, ansiTrack, width)...)
		lines = append(lines, textRows(metric.value, ansiAccent, width)...)
	}
	return lines
}

func elapsedLabel(elapsed time.Duration) string {
	elapsed = max(0, elapsed).Round(time.Second)
	seconds := int64(elapsed / time.Second)
	if seconds >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
	}
	return fmt.Sprintf("%02d:%02d", seconds/60, seconds%60)
}

func measuredDuration(elapsed time.Duration) string {
	switch {
	case elapsed <= 0:
		return "—"
	case elapsed < time.Second:
		return fmt.Sprintf("%d мс", max(1, elapsed.Milliseconds()))
	case elapsed < time.Minute:
		return fmt.Sprintf("%.1f с", elapsed.Seconds())
	default:
		return elapsedLabel(elapsed)
	}
}

func ellipsisCells(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if cellWidth(text) <= width {
		return text
	}
	g := uniseg.NewGraphemes(text)
	used, end := 0, 0
	for g.Next() {
		if used+g.Width() >= width {
			break
		}
		used += g.Width()
		_, end = g.Positions()
	}
	return strings.TrimRight(text[:end], " ") + "…"
}

type reportTable struct {
	title   string
	headers []string
	rows    [][]reportSpan
	right   map[int]bool
	note    string
}

func (table *reportTable) addRow(values ...reportSpan) {
	for i := range values {
		values[i].text = cleanCatalogOutput(values[i].text)
	}
	table.rows = append(table.rows, values)
}

func (table *reportTable) addPlainRow(values ...string) {
	cells := make([]reportSpan, len(values))
	for i, value := range values {
		tone := ""
		if table.right[i] {
			tone = ansiMeasure
		}
		cells[i] = reportSpan{value, tone}
	}
	table.addRow(cells...)
}

func (card *reportCard) addBenchmarks(tables ...testedreport.Table) {
	if card == nil {
		return
	}
	for _, source := range tables {
		table := reportTable{
			title: benchmarkTableTitle(source.Title),
			right: source.Right,
			note:  benchmarkNote(cleanCatalogOutput(source.Note)),
		}
		for _, header := range source.Headers {
			table.headers = append(table.headers, benchmarkLabel(header))
		}
		for _, row := range source.Rows {
			if len(source.Headers) == 0 && len(row) > 0 {
				values := append([]string(nil), row...)
				values[0] = benchmarkLabel(values[0])
				table.addPlainRow(values...)
			} else {
				cells := make([]reportSpan, len(row))
				for i, value := range row {
					header := ""
					if i < len(source.Headers) {
						header = source.Headers[i]
					}
					cells[i] = benchmarkCell(header, value, source.Right[i])
				}
				table.addRow(cells...)
			}
		}
		card.addTable(table)
	}
}

func benchmarkNote(note string) string {
	switch {
	case strings.HasPrefix(note, "score "):
		return strings.NewReplacer(
			"score ", "Оценка ",
			" single", " на 1 потоке",
			" multi", " на всех vCPU",
			"(1000 = one EPYC Milan vCPU)", "(1000 баллов = 1 vCPU EPYC Milan)",
			"steal avg ", "steal в среднем ",
			"peak ", "пик ",
			"freq ", "частота ",
			" MHz", " МГц",
			"(stable)", "(стабильна)",
			" under load", " под нагрузкой",
		).Replace(note)
	case strings.HasPrefix(note, "bufferbloat "):
		return strings.NewReplacer(" ms", " мс", "under load", "под нагрузкой", "streams", "потоков").Replace(note)
	}
	return note
}

func benchmarkCell(header, value string, numeric bool) reportSpan {
	switch header {
	case "status":
		switch value {
		case "ok":
			return reportSpan{"Ответ получен", ansiSuccess}
		case "blocked":
			return reportSpan{"Ограничен", ansiError}
		case "unsupported":
			return reportSpan{"Регион не поддерживается", ansiPartial}
		case "captcha":
			return reportSpan{"Проверка защиты", ansiPartial}
		case "error":
			return reportSpan{"Ошибка", ansiError}
		case "clean":
			return reportSpan{"Совпадений нет", ansiSuccess}
		}
	case "loss":
		loss, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(value, "%")), 64)
		if err == nil && loss >= 100 {
			return reportSpan{value, ansiError}
		}
		if err == nil && loss >= 2 {
			return reportSpan{value, ansiPartial}
		}
	}
	if strings.HasPrefix(value, "dns:") || strings.HasPrefix(value, "HTTP 4") || strings.HasPrefix(value, "HTTP 5") {
		return reportSpan{value, ansiPartial}
	}
	if numeric && value != "—" {
		return reportSpan{value, ansiMeasure}
	}
	return reportSpan{text: value}
}

func (table reportTable) lines(width int) []reportLine {
	var lines []reportLine
	if table.title != "" {
		lines = append(lines, textRows(table.title, ansiTitle, width)...)
	}
	sizes := make([]int, len(table.headers))
	for i, header := range table.headers {
		sizes[i] = cellWidth(header)
	}
	for _, row := range table.rows {
		if len(row) > len(sizes) {
			sizes = append(sizes, make([]int, len(row)-len(sizes))...)
		}
		for i, cell := range row {
			sizes[i] = max(sizes[i], cellWidth(cell.text))
		}
	}
	if tableFit(sizes, width) {
		if len(table.headers) > 0 {
			head := make([]reportSpan, len(table.headers))
			for i, cell := range table.headers {
				head[i] = reportSpan{cell, ansiTrack}
			}
			lines = append(lines, table.row(head, sizes)...)
		}
		for _, row := range table.rows {
			lines = append(lines, table.row(row, sizes)...)
		}
	} else {
		for _, row := range table.rows {
			if len(row) == 0 {
				continue
			}
			var fields []string
			for i, cell := range row {
				if cell.text == "" {
					continue
				}
				value := cell.text
				if i > 0 && i < len(table.headers) && table.headers[i] != "" {
					value = table.headers[i] + " " + value
				}
				fields = append(fields, value)
			}
			tone := row[0].tone
			if tone == "" {
				for _, cell := range row {
					if cell.tone == ansiError || cell.tone == ansiPartial {
						tone = cell.tone
						break
					}
				}
			}
			lines = append(lines, textRows(strings.Join(fields, " · "), tone, width)...)
		}
	}
	if table.note != "" {
		lines = append(lines, textRows(table.note, ansiTrack, width)...)
	}
	return lines
}

func tableFit(columns []int, width int) bool {
	if len(columns) == 0 {
		return false
	}
	available := width - 2*(len(columns)-1)
	var used, minimum int
	floors := make([]int, len(columns))
	for i, size := range columns {
		floors[i] = min(size, 10)
		if i == 0 && len(columns) > 1 {
			floors[i] = min(size, 16)
		}
		used += size
		minimum += floors[i]
	}
	if minimum > available {
		return false
	}
	for used > available {
		widest := 0
		for i := range columns {
			if columns[i]-floors[i] > columns[widest]-floors[widest] {
				widest = i
			}
		}
		columns[widest]--
		used--
	}
	return true
}

func (table reportTable) row(cells []reportSpan, sizes []int) []reportLine {
	wrapped := make([][]string, len(cells))
	height := 1
	for i, cell := range cells {
		wrapped[i] = wrapCells(cell.text, sizes[i])
		height = max(height, len(wrapped[i]))
	}
	lines := make([]reportLine, height)
	for line := range lines {
		for col, cell := range cells {
			text := ""
			if line < len(wrapped[col]) {
				text = wrapped[col][line]
			}
			gap := strings.Repeat(" ", max(0, sizes[col]-cellWidth(text)))
			right := table.right[col] && len(wrapped[col]) == 1
			if right && text != "" {
				lines[line] = append(lines[line], reportSpan{text: gap})
			}
			lines[line] = append(lines[line], reportSpan{text, cell.tone})
			if col+1 < len(cells) {
				if right && text != "" {
					gap = ""
				}
				lines[line] = append(lines[line], reportSpan{text: gap + "  "})
			}
		}
	}
	return lines
}

func benchmarkLabel(label string) string {
	switch label {
	case "CPU":
		return "Процессор"
	case "Cores":
		return "Ядра и потоки"
	case "Frequency", "frequency":
		return "Частота"
	case "Flags":
		return "Инструкции"
	case "RAM":
		return "Память"
	case "Virtualization":
		return "Виртуализация"
	case "OS":
		return "ОС"
	case "Kernel":
		return "Ядро"
	case "Network":
		return "Связь"
	case "Uptime":
		return "Аптайм"
	case "Load":
		return "Нагрузка"
	case "kernel":
		return "Операция"
	case "1 thread":
		return "1 поток"
	case "scaling":
		return "Масштаб"
	case "cv":
		return "Разброс"
	case "core":
		return "Ядро"
	case "start":
		return "Начало"
	case "end":
		return "Конец"
	case "test":
		return "Замер"
	case "target":
		return "Зеркало"
	case "location":
		return "Локация"
	case "loss":
		return "Потери"
	case "jitter":
		return "Джиттер"
	case "dir":
		return "Напр."
	case "Mbps":
		return "Мбит/с"
	case "MB/s":
		return "МБ/с"
	case "peak":
		return "Пик"
	case "idle":
		return "Без нагрузки"
	case "loaded":
		return "Под нагрузкой"
	case "bloat":
		return "Рост RTT"
	case "source":
		return "Источник"
	case "country":
		return "Страна"
	case "city":
		return "Город"
	case "type":
		return "Тип"
	case "service":
		return "Сервис"
	case "status":
		return "Статус"
	case "region":
		return "Регион"
	case "detail":
		return "Подробности"
	case "list":
		return "Список"
	case "answer":
		return "Ответ"
	case "interval":
		return "Интервал"
	default:
		if threads, ok := strings.CutSuffix(label, " threads"); ok {
			return threads + " vCPU"
		}
		return label
	}
}
