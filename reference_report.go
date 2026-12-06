package main

import (
	"fmt"
	"strings"

	testedreport "github.com/shhapka/vps-lens/internal/tested/report"
	"github.com/shhapka/vps-lens/internal/tested/sysinfo"
)

func attachReferenceTables(r report, cards *[4]reportCard) {
	if bench := r.CPU.Benchmark; bench != nil {
		cards[0].rows = nil
		cards[0].trend = nil
		if r.CPU.Error == "" {
			for _, run := range bench.Single {
				if run.Workload == "sha256" {
					for _, sample := range run.Samples {
						cards[0].trend = append(cards[0].trend, sample.Rate*1e6/(1<<20))
					}
					break
				}
			}
		}
		cards[0].benchmarks = (&testedreport.Report{CPU: bench}).Tables()
	}
	if bench := r.Disk.Benchmark; bench != nil {
		cards[1].rows = []reportField{{"Режим доступа", bench.Mode}}
		if r.Disk.Read == nil && r.Disk.Write != nil {
			cards[1].caption = "Последовательная запись"
		}
		cards[1].benchmarks = (&testedreport.Report{Disk: bench}).Tables()
	}
	if bench := r.Network.Benchmark; bench != nil {
		cards[2].rows = nil
		if bench.BestDL > 0 {
			cards[2].metric, cards[2].caption = fmt.Sprintf("%.1f Мбит/с", bench.BestDL), "Наибольшая скорость загрузки"
		}
		if bench.BestUL > 0 {
			cards[2].rows = append(cards[2].rows, reportField{"Наибольшая отдача", fmt.Sprintf("%.1f Мбит/с", bench.BestUL)})
		}
		if r.Network.Target != "" {
			cards[2].rows = append(cards[2].rows, reportField{"Точка для оценки", r.Network.Target})
		}
		cards[2].benchmarks = (&testedreport.Report{Net: bench}).Tables()
	}
	if bench := r.IP.Benchmark; bench != nil {
		cards[3].benchmarks = (&testedreport.Report{IP: bench}).Tables()
	}
}

func referenceSystemCard(info *sysinfo.Info) reportCard {
	card := reportCard{title: "Система"}
	if info == nil {
		return card
	}
	if info.Hostname != "" {
		card.rows = append(card.rows, reportField{"Имя сервера", info.Hostname})
	}
	if info.DiskBytes > 0 {
		card.rows = append(card.rows, reportField{"Корневой диск", fmt.Sprintf("%.1f ГиБ · свободно %.1f ГиБ", float64(info.DiskBytes)/(1<<30), float64(info.DiskFree)/(1<<30))})
	}
	card.benchmarks = (&testedreport.Report{System: info}).Tables()
	return card
}

func referenceMonitorCard(result report) reportCard {
	card := reportCard{title: "Мониторинг CPU и сети", problem: result.MonitoringError}
	if result.Monitoring != nil {
		card.benchmarks = (&testedreport.Report{Long: result.Monitoring}).Tables()
	}
	return card
}

func benchmarkTableLines(table testedreport.Table, width int) []reportLine {
	if len(table.Rows) == 0 {
		return nil
	}
	var lines []reportLine
	add := func(text, tone string) {
		for _, row := range wrapCells(text, width) {
			lines = append(lines, reportLine{{text: row, tone: tone}})
		}
	}
	add(benchmarkTableTitle(table.Title), ansiTitle)

	columns := make([]int, len(table.Headers))
	measure := func(row []string) {
		for i, value := range row {
			if i >= len(columns) {
				columns = append(columns, make([]int, i-len(columns)+1)...)
			}
			columns[i] = max(columns[i], cellWidth(value))
		}
	}
	measure(table.Headers)
	for _, row := range table.Rows {
		measure(row)
	}
	needed := max(0, len(columns)-1) * 2
	for _, size := range columns {
		needed += size
	}
	if needed <= width {
		rowText := func(row []string) string {
			values := make([]string, len(row))
			for i, value := range row {
				fill := strings.Repeat(" ", max(0, columns[i]-cellWidth(value)))
				if table.Right[i] {
					values[i] = fill + value
				} else {
					values[i] = value + fill
				}
			}
			return strings.TrimRight(strings.Join(values, "  "), " ")
		}
		if len(table.Headers) != 0 {
			add(rowText(table.Headers), ansiTrack)
		}
		for _, row := range table.Rows {
			add(rowText(row), "")
		}
	} else {
		for _, row := range table.Rows {
			var cells []string
			for i, value := range row {
				if value == "" {
					continue
				}
				if i > 0 && i < len(table.Headers) && table.Headers[i] != "" {
					value = table.Headers[i] + " " + value
				}
				cells = append(cells, value)
			}
			add(strings.Join(cells, " · "), "")
		}
	}
	if table.Note != "" {
		add(table.Note, "")
	}
	return lines
}

func benchmarkTableTitle(title string) string {
	for _, prefix := range []struct{ from, to string }{
		{"CPU sustained", "Длительная нагрузка CPU"}, {"CPU · frequency", "Частота CPU"},
		{"System", "Характеристики"}, {"Network", "Сеть"}, {"Disk", "Диск"}, {"Long", "Мониторинг"},
	} {
		if strings.HasPrefix(title, prefix.from) {
			return prefix.to + strings.TrimPrefix(title, prefix.from)
		}
	}
	return title
}
