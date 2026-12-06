package main

import (
	"fmt"
	"strings"
)

func appendDiskDetails(card *reportCard, result diskResult) {
	for _, measurement := range []struct {
		label string
		data  *randomDiskResult
	}{{"Чтение 4 КиБ", result.RandomRead}, {"Запись 4 КиБ", result.RandomWrite}} {
		d := measurement.data
		if d == nil {
			continue
		}
		value := fmt.Sprintf("%.0f IOPS · p50 %.2f мс · p95 %.2f мс · p99 %.2f мс · операций %d",
			d.IOPS, d.P50MS, d.P95MS, d.P99MS, d.Operations)
		if d.Sync {
			value += " · синхронизация каждой записи"
		}
		if d.CacheAdvice == "unavailable" {
			value += " · чтение может включать кеш"
		}
		card.rows = append(card.rows, reportField{measurement.label, value})
	}
}

func appendNetworkDetails(card *reportCard, details *networkDetails, graphical bool) {
	var comparison []chartDatum
	for _, location := range details.Locations {
		if location.Download != nil {
			rate := location.Download.megabitsPerSecond()
			comparison = append(comparison, chartDatum{location.Name, fmt.Sprintf("%.1f Мбит/с", rate), rate, ansiMeasure})
		}
	}
	showChart := graphical && len(comparison) > 1
	if showChart {
		card.chart = reportChart{title: "Загрузка по локациям", values: comparison}
	}
	if upload := details.Upload; upload.Transfer != nil {
		card.rows = append(card.rows, reportField{"Отдача", fmt.Sprintf("%.1f Мбит/с · %d МиБ · до ответа Cloudflare", upload.Transfer.megabitsPerSecond(), upload.Transfer.Bytes/(1<<20))})
	} else {
		card.rows = append(card.rows, reportField{"Отдача", "Cloudflare · " + upload.Error})
	}
	for _, location := range details.Locations {
		var parts []string
		if location.Download != nil && !showChart {
			parts = append(parts, fmt.Sprintf("%.1f Мбит/с", location.Download.megabitsPerSecond()))
		}
		if location.ResponseMS != nil {
			parts = append(parts, fmt.Sprintf("до заголовков %.1f мс", *location.ResponseMS))
		}
		if location.Error != "" {
			parts = append(parts, location.Error)
		}
		card.rows = append(card.rows, reportField{location.Name, strings.Join(parts, " · ")})
	}
}

func appendIPDetails(card *reportCard, family string, probe *ipProbe) {
	details := probe.Details
	if details == nil {
		return
	}
	ptr := "Запись отсутствует"
	if details.PTRError != "" {
		ptr = details.PTRError
	} else if len(details.PTR) > 0 {
		ptr = strings.Join(details.PTR, ", ")
	}
	card.rows = append(card.rows, reportField{family + " PTR", ptr})
	if details.RoutingError != "" {
		card.rows = append(card.rows, reportField{family + " ASN", details.RoutingError})
		return
	}
	var names []string
	for _, asn := range details.ASNs {
		name := fmt.Sprintf("AS%d", asn.Number)
		if asn.Name != "" {
			name += " · " + asn.Name
		}
		names = append(names, name)
	}
	card.rows = append(card.rows,
		reportField{family + " ASN", strings.Join(names, " / ")},
		reportField{family + " Префикс", details.Prefix},
		reportField{family + " Реестр", details.Registry + " · " + details.RegistryCode},
	)
}
