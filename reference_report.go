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
		if bench.ScoreSingle > 0 {
			cards[0].metrics = append(cards[0].metrics, reportField{"1 поток", fmt.Sprintf("%.0f баллов", bench.ScoreSingle)})
		}
		if bench.ScoreMulti > 0 {
			cards[0].metrics = append(cards[0].metrics, reportField{"Все vCPU", fmt.Sprintf("%.0f баллов", bench.ScoreMulti)})
		}
		cards[0].addBenchmarks((&testedreport.Report{CPU: bench}).Tables()...)
	}
	if bench := r.Disk.Benchmark; bench != nil {
		cards[1].rows = []reportField{{"Режим доступа", bench.Mode}}
		if cards[1].chart.title != "" {
			cards[1].chart.title = "Последовательное чтение и запись"
		}
		if r.Disk.Read == nil && r.Disk.Write != nil {
			cards[1].caption = "Последовательная запись"
		}
		cards[1].addBenchmarks((&testedreport.Report{Disk: bench}).Tables()...)
	}
	if bench := r.Network.Benchmark; bench != nil {
		cards[2].rows = nil
		if bench.BestDL > 0 {
			cards[2].metric, cards[2].caption = "", ""
			cards[2].metrics = append(cards[2].metrics, reportField{"Лучшая загрузка", fmt.Sprintf("%.1f Мбит/с", bench.BestDL)})
		}
		if bench.BestUL > 0 {
			cards[2].metrics = append(cards[2].metrics, reportField{"Лучшая отдача", fmt.Sprintf("%.1f Мбит/с", bench.BestUL)})
		}
		if r.Network.Target != "" {
			cards[2].rows = append(cards[2].rows, reportField{"Точка для оценки", r.Network.Target})
		}
		cards[2].addBenchmarks((&testedreport.Report{Net: bench}).Tables()...)
	}
	if len(r.IP.Addresses) > 0 {
		addAddressIPTables(&cards[3], r.IP.Addresses)
	} else if bench := r.IP.Benchmark; bench != nil {
		cards[3].addBenchmarks((&testedreport.Report{IP: bench}).Tables()...)
	}
}

func addAddressIPTables(card *reportCard, addresses []addressIPReport) {
	card.rows = nil
	overview := reportTable{title: "Исходящие IP", headers: []string{"Адрес в Linux", "Внешний IP", "Результат"}}
	for _, item := range addresses {
		source, observed := item.SourceIP, item.ObservedIP
		status := reportSpan{"Адрес совпадает", ansiSuccess}
		if source == "" {
			source = "Выход по умолчанию"
			status = reportSpan{"Обнаружен извне", ansiMeasure}
		}
		if item.SourceError != "" {
			status = reportSpan{item.SourceError, ansiPartial}
		}
		if observed == "" {
			observed = "—"
		}
		overview.addRow(reportSpan{text: source}, reportSpan{observed, ansiMeasure}, status)
	}
	card.addTable(overview)
	for _, item := range addresses {
		if item.Benchmark == nil {
			continue
		}
		var details reportCard
		appendIPDetails(&details, item.Family, &item.ipProbe)
		routing := reportTable{title: item.Address + " · PTR и маршрут"}
		for _, row := range details.rows {
			routing.addPlainRow(row.label, row.value)
		}
		card.addTable(routing)
		start := len(card.tables)
		card.addBenchmarks((&testedreport.Report{IP: item.Benchmark}).Tables()...)
		for i := start; i < len(card.tables); i++ {
			card.tables[i].title = item.Address + " · " + card.tables[i].title
		}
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
	card.addBenchmarks((&testedreport.Report{System: info}).Tables()...)
	return card
}

func referenceMonitorCard(result report) reportCard {
	card := reportCard{title: "Мониторинг CPU и сети", problem: result.MonitoringError}
	if result.Monitoring != nil {
		card.addBenchmarks((&testedreport.Report{Long: result.Monitoring}).Tables()...)
	}
	return card
}

func benchmarkTableTitle(title string) string {
	if threads, ok := strings.CutPrefix(title, "CPU · "); ok {
		if count, numeric := strings.CutSuffix(threads, " threads"); numeric {
			return "Нагрузка CPU · " + count + " vCPU"
		}
	}
	for _, prefix := range []struct{ from, to string }{
		{"Network · TCP RTT", "Задержка до зеркал · TCP RTT"},
		{"Network · throughput & latency under load", "Скорость и задержка под нагрузкой"},
		{"IP · identity", "Адреса и сеть"},
		{"IP · geolocation databases", "Геобазы"},
		{"IP · how services see this IP", "Регионы и доступность сервисов"},
		{"CPU sustained", "Длительная нагрузка CPU"}, {"CPU · frequency", "Частота CPU"},
		{"System", "Характеристики"}, {"Network", "Сеть"}, {"Disk", "Диск"}, {"Long run", "Мониторинг"},
	} {
		if strings.HasPrefix(title, prefix.from) {
			return prefix.to + strings.TrimPrefix(title, prefix.from)
		}
	}
	return title
}
