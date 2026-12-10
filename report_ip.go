package main

import (
	"fmt"
	"strings"

	testedreport "github.com/shhapka/vps-lens/internal/tested/report"
)

func ipAddressCards(addresses []addressIPReport) []reportCard {
	cards := make([]reportCard, 0, len(addresses))
	for _, item := range addresses {
		badge := reportSpan{"✓ Адрес совпадает", ansiSuccess}
		switch {
		case item.SourceError != "" && item.ObservedIP == "":
			badge = reportSpan{"Выход не подтверждён", ansiPartial}
		case item.SourceError != "":
			badge = reportSpan{"Другой внешний IP", ansiPartial}
		case item.SourceIP == "":
			badge = reportSpan{"Выход по умолчанию", ansiMeasure}
		}
		card := reportCard{title: item.Family + " · " + item.Address, badge: badge}
		observed := item.ObservedIP
		if observed == "" {
			observed = "Не определён"
		}
		card.addMetrics(reportField{"Внешний IP", observed})
		if item.SourceError != "" {
			card.rows = append(card.rows, reportField{"Подробности", item.SourceError})
		}
		appendIPDetails(&card, item.Family, &item.ipProbe)
		if item.Benchmark != nil {
			card.addBenchmarks((&testedreport.Report{IP: item.Benchmark}).Tables()...)
		}
		cards = append(cards, card)
	}
	return cards
}

func ipAddressSummary(addresses []addressIPReport) reportCard {
	card := reportCard{title: "Сводка по IP"}
	table := reportTable{
		headers: []string{"IP", "Внешний адрес", "Гео / ASN", "DNSBL", "Сервисы"},
		right:   map[int]bool{3: true, 4: true},
	}
	hasDNSBL, hasServices := false, false
	for _, item := range addresses {
		egress := reportSpan{"Совпадает", ansiSuccess}
		switch {
		case item.ObservedIP == "":
			egress = reportSpan{"Не подтверждён", ansiPartial}
		case item.ObservedIP != item.Address:
			egress = reportSpan{"→ " + item.ObservedIP, ansiPartial}
		case item.SourceIP == "":
			egress = reportSpan{"По умолчанию", ansiMeasure}
		}

		geo, dnsbl, services := "—", reportSpan{text: "—"}, "—"
		var identity []string
		if item.Benchmark != nil {
			bench := item.Benchmark
			if bench.Country != "" {
				country := bench.Country
				if bench.Mismatch {
					country += " (спорно)"
				}
				identity = append(identity, country)
			}
			if bench.ASN > 0 {
				identity = append(identity, fmt.Sprintf("AS%d", bench.ASN))
			}
			if bench.DNSBL != nil {
				hasDNSBL = true
				listed := len(bench.DNSBL.Listed)
				replies := max(0, bench.DNSBL.Checked-bench.DNSBL.Errors)
				switch {
				case listed > 0:
					dnsbl = reportSpan{fmt.Sprintf("%d/%d", listed, replies), ansiError}
				case replies > 0:
					dnsbl = reportSpan{fmt.Sprintf("0/%d", replies), ansiMeasure}
				default:
					dnsbl = reportSpan{"Нет ответов", ansiPartial}
				}
			}
			if len(bench.Services) > 0 {
				hasServices = true
				replies := 0
				for _, service := range bench.Services {
					if service.Status != "" && service.Status != "error" {
						replies++
					}
				}
				services = fmt.Sprintf("%d/%d", replies, len(bench.Services))
			}
		}
		if len(identity) > 0 {
			geo = strings.Join(identity, " · ")
		}
		table.addRow(reportSpan{text: item.Address}, egress, reportSpan{text: geo}, dnsbl, reportSpan{services, ansiMeasure})
	}
	var legend []string
	if hasDNSBL {
		legend = append(legend, "DNSBL — попадания / ответившие списки")
	}
	if hasServices {
		legend = append(legend, "Сервисы — ответы / пробы")
	}
	table.note = strings.Join(legend, "  ·  ")
	card.addTable(table)
	return card
}
