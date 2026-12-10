package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/shhapka/vps-lens/internal/tested/ipcheck"
)

func checkCatalogIPRegion(ctx context.Context, options catalogOptions, update progressUpdate) (string, error) {
	if len(options.ipSources) > 1 {
		return catalogAssignedIPs(ctx, options, update, ipcheck.Options{Full: true, DPI: "off", SkipReputation: true})
	}
	return catalogIPServices(ctx, update, true, options.view)
}

func checkCatalogIPAccess(ctx context.Context, options catalogOptions, update progressUpdate) (string, error) {
	if len(options.ipSources) > 1 {
		return catalogAssignedIPs(ctx, options, update, ipcheck.Options{Full: true, DPI: "off", SkipGeo: true, SkipReputation: true})
	}
	return catalogIPServices(ctx, update, false, options.view)
}

type catalogIPObservation struct {
	family   string
	address  string
	problem  string
	geo      []ipcheck.Geo
	services []ipcheck.Service
}

func catalogIPServices(ctx context.Context, update progressUpdate, includeGeo bool, view *reportCard) (string, error) {
	update.phase("Публичные IPv4 и IPv6")
	addresses := checkBothIPFamilies(ctx, &ipv4Endpoint, &ipv6Endpoint)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if addresses.Error != "" {
		return "", errors.New(addresses.Error)
	}
	observations := [2]catalogIPObservation{
		{family: "IPv4", address: addresses.IPv4.Address, problem: addresses.IPv4.Error},
		{family: "IPv6", address: addresses.IPv6.Address, problem: addresses.IPv6.Error},
	}
	phase := "Доступность сервисов по семействам IP"
	if includeGeo {
		phase = "Геобазы и регионы сервисов"
	}
	update.phase(phase)
	var wg sync.WaitGroup
	for index := range observations {
		result := &observations[index]
		if result.address == "" {
			continue
		}
		address := netip.MustParseAddr(result.address)
		wg.Go(func() {
			result.services = ipcheck.ProbeServices(ctx, address.Is6(), true)
		})
		if includeGeo {
			wg.Go(func() {
				result.geo = ipcheck.LookupGeo(ctx, address, true)
			})
		}
	}
	wg.Wait()

	var output strings.Builder
	observed := false
	for _, result := range observations {
		if result.address == "" {
			fmt.Fprintln(&output, result.family+" · "+result.problem)
			if view != nil {
				view.rows = append(view.rows, reportField{result.family, "Адрес не получен · " + result.problem})
			}
			continue
		}
		fmt.Fprintln(&output, result.family+" · "+result.address)
		view.addMetrics(reportField{result.family, result.address})
		if includeGeo {
			if writeCatalogGeo(&output, result.geo, view, result.family+" · Геобазы") > 0 {
				observed = true
			}
		}
		replies, regions := writeCatalogServices(&output, result.services, view, result.family+" · Сервисы")
		if (!includeGeo && replies > 0) || regions > 0 {
			observed = true
		}
		fmt.Fprintln(&output)
	}
	if ctx.Err() != nil {
		return output.String(), ctx.Err()
	}
	if !observed {
		if includeGeo {
			return output.String(), errors.New("регионы не получены ни от одной базы или сервиса")
		}
		return output.String(), errors.New("сервисы не вернули результатов проверки")
	}
	return output.String(), nil
}

func writeCatalogGeo(output *strings.Builder, rows []ipcheck.Geo, view *reportCard, title string) int {
	country, votes, mismatch := ipcheck.Consensus(rows)
	total := 0
	var countries []string
	tied := false
	for code, count := range votes {
		total += count
		countries = append(countries, code)
		if code != country && count == votes[country] {
			tied = true
		}
	}
	summary := "Регион по геобазам · нет результата"
	if tied {
		summary = "Регион по геобазам · нет единого ответа"
	} else if total > 0 {
		summary = fmt.Sprintf("Регион по геобазам · %s · %d из %d ответивших баз", country, votes[country], total)
	}
	fmt.Fprintln(output, "  "+summary)
	table := reportTable{title: title, headers: []string{"Источник", "Страна", "Город", "ASN", "Сведения"}, note: summary}
	if mismatch {
		slices.Sort(countries)
		for i, code := range countries {
			countries[i] = fmt.Sprintf("%s %d", code, votes[code])
		}
		disagreement := "Ответы баз · " + strings.Join(countries, " · ")
		fmt.Fprintln(output, "  "+disagreement)
		table.note += "  •  " + disagreement
	}
	for _, row := range rows {
		fmt.Fprintf(output, "  %s · ", row.Source)
		if row.Error != "" {
			fmt.Fprintln(output, row.Error)
			table.addRow(reportSpan{text: row.Source}, reportSpan{}, reportSpan{}, reportSpan{}, reportSpan{row.Error, ansiPartial})
			continue
		}
		var details []string
		for _, value := range []string{row.Country, row.City, row.Org} {
			if value != "" {
				details = append(details, value)
			}
		}
		asn := ""
		if row.ASN > 0 {
			asn = fmt.Sprintf("AS%d", row.ASN)
			details = append(details, asn)
		}
		var flags []string
		for _, flag := range []struct {
			label string
			value *bool
		}{{"хостинг", row.Hosting}, {"прокси", row.Proxy}, {"VPN", row.VPN}, {"Tor", row.Tor}, {"жалобы", row.Abuser}} {
			if flag.value != nil && *flag.value {
				flags = append(flags, flag.label)
			}
		}
		if row.Type != "" && row.Type != "hosting" && row.Type != "datacenter" {
			flags = append(flags, row.Type)
		} else if (row.Type == "hosting" || row.Type == "datacenter") && (row.Hosting == nil || !*row.Hosting) {
			flags = append(flags, "хостинг")
		}
		details = append(details, flags...)
		if len(details) == 0 {
			details = append(details, "сведений нет")
		}
		fmt.Fprintln(output, strings.Join(details, " · "))
		if row.Org != "" {
			flags = append([]string{row.Org}, flags...)
		}
		table.addPlainRow(row.Source, row.Country, row.City, asn, strings.Join(flags, " · "))
	}
	view.addTable(table)
	return total
}

func writeCatalogServices(output *strings.Builder, services []ipcheck.Service, view *reportCard, title string) (replies, regions int) {
	fmt.Fprintln(output, "  Сервисы")
	table := reportTable{title: title, headers: []string{"Сервис", "Статус", "Регион", "Подробности"}}
	for _, service := range services {
		status := "ошибка запроса"
		tone := ansiError
		switch service.Status {
		case "ok":
			status = "ответ получен"
			tone = ansiSuccess
			if strings.Contains(service.Detail, "HTTP 403") {
				tone = ansiPartial
			}
		case "blocked":
			status = "доступ ограничен"
		case "unsupported":
			status = "регион не поддерживается"
			tone = ansiPartial
		case "captcha":
			status = "проверка защиты сайта"
			tone = ansiPartial
		}
		table.addRow(reportSpan{text: service.Name}, reportSpan{status, tone},
			reportSpan{service.Region, ansiMeasure}, reportSpan{service.Detail, ansiTrack})
		if service.Status != "" && service.Status != "error" {
			replies++
		}
		if service.Region != "" {
			regions++
			status += " · " + service.Region
		}
		if service.Detail != "" {
			status += " · " + service.Detail
		}
		fmt.Fprintf(output, "  %s · %s\n", service.Name, status)
	}
	table.note = fmt.Sprintf("Ответили %d из %d · регион сообщили %d", replies, len(services), regions)
	view.addTable(table)
	return replies, regions
}

func checkCatalogIPQuality(ctx context.Context, options catalogOptions, update progressUpdate) (string, error) {
	if len(options.ipSources) > 1 {
		return catalogAssignedIPs(ctx, options, update, ipcheck.Options{Full: true, DPI: "off", SkipServices: true})
	}
	update.phase("Публичные адреса, геобазы и репутация")
	result := ipcheck.Run(ctx, ipcheck.Options{Full: true, DPI: "off", SkipServices: true})
	var output strings.Builder
	primary := result.IPv4
	if primary == "" {
		primary = result.IPv6
	}
	if primary == "" {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("публичный IP не получен")
	}
	if result.IPv4 != "" {
		fmt.Fprintln(&output, "IPv4 · "+result.IPv4)
		options.view.addMetrics(reportField{"IPv4", result.IPv4})
	}
	if result.IPv6 != "" {
		fmt.Fprintln(&output, "IPv6 · "+result.IPv6)
		options.view.addMetrics(reportField{"IPv6", result.IPv6})
	}
	var identity []string
	if result.ASN > 0 {
		identity = append(identity, fmt.Sprintf("AS%d", result.ASN))
	}
	if result.Org != "" {
		identity = append(identity, result.Org)
	}
	if result.Hosting {
		identity = append(identity, "хостинг / дата-центр")
	}
	identity = append(identity, result.Flags...)
	if len(identity) > 0 {
		fmt.Fprintln(&output, "Сеть · "+strings.Join(identity, " · "))
		if options.view != nil {
			options.view.rows = append(options.view.rows, reportField{"Сеть", strings.Join(identity, " · ")})
		}
	}
	if result.RDNS != "" {
		fmt.Fprintln(&output, "PTR · "+result.RDNS)
		if options.view != nil {
			options.view.rows = append(options.view.rows, reportField{"PTR", result.RDNS})
		}
	}
	fmt.Fprintf(&output, "\nРепутация адреса %s\n", primary)
	geoReplies := writeCatalogGeo(&output, result.Geo, options.view, "Геобазы · "+primary)
	dnsblReplies := writeCatalogDNSBL(&output, result.DNSBL, options.view)
	reputationReply := writeCatalogDTIH(&output, result.DTIH, options.view)
	hasEvidence := geoReplies > 0 || dnsblReplies > 0 || reputationReply
	if hasEvidence {
		fmt.Fprintf(&output, "\nОценка VPS Lens · %d/100\n", result.Score)
		options.view.addMetrics(reportField{"Репутация VPS Lens", fmt.Sprintf("%d / 100", result.Score)})
		penalties := reportTable{title: "Что повлияло на оценку", headers: []string{"Баллы", "Причина"}, right: map[int]bool{0: true}}
		for _, penalty := range ipcheck.Penalties(result) {
			fmt.Fprintf(&output, "  −%d · %s\n", penalty.Points, penalty.Text)
			penalties.addRow(reportSpan{fmt.Sprintf("−%d", penalty.Points), ansiPartial}, reportSpan{text: penalty.Text})
		}
		options.view.addTable(penalties)
	} else {
		fmt.Fprintln(&output, "\nОценка VPS Lens · недостаточно данных")
		options.view.addMetrics(reportField{"Репутация VPS Lens", "недостаточно данных"})
	}
	if ctx.Err() != nil {
		return output.String(), ctx.Err()
	}
	update.phase("Исходящий TCP-порт 25")
	network := "tcp4"
	if result.IPv4 == "" {
		network = "tcp6"
	}
	fmt.Fprintln(&output, "\nИсходящий SMTP · TCP 25")
	writeCatalogSMTP(ctx, &output, network, options.view)
	if ctx.Err() != nil {
		return output.String(), ctx.Err()
	}
	if !hasEvidence {
		return output.String(), errors.New("данные о репутации и геолокации не получены")
	}
	return output.String(), nil
}

func catalogAssignedIPs(ctx context.Context, options catalogOptions, update progressUpdate, probes ipcheck.Options) (string, error) {
	result := checkAssignedIPs(ctx, options.ipSources, probes, update)
	var card reportCard
	addAddressIPTables(&card, result.Addresses)
	if !probes.SkipReputation {
		for _, item := range result.Addresses {
			if item.Benchmark == nil || ctx.Err() != nil {
				continue
			}
			bench := item.Benchmark
			score := "Недостаточно данных"
			_, votes, _ := ipcheck.Consensus(bench.Geo)
			if len(votes) > 0 || (bench.DNSBL != nil && bench.DNSBL.Checked > bench.DNSBL.Errors) || (bench.DTIH != nil && bench.DTIH.TotalEntries > 0) {
				score = fmt.Sprintf("%d / 100", bench.Score)
			}
			table := reportTable{title: item.Address + " · Оценка репутации"}
			table.addPlainRow("VPS Lens", score)
			for _, penalty := range ipcheck.Penalties(bench) {
				table.addPlainRow(fmt.Sprintf("−%d", penalty.Points), penalty.Text)
			}
			card.addTable(table)
			start := len(card.tables)
			if item.SourceError != "" {
				smtp := reportTable{title: item.Address + " · Исходящий SMTP · TCP 25"}
				smtp.addPlainRow("Пропущено", item.SourceError)
				card.addTable(smtp)
				continue
			}
			update.phase("Исходящий TCP-порт 25 · " + item.Address)
			smtpCtx := ctx
			closeConnections := func() {}
			if item.SourceIP != "" {
				smtpCtx, closeConnections = ipcheck.WithSource(ctx, netip.MustParseAddr(item.SourceIP))
			}
			network := "tcp4"
			if item.Family == "IPv6" {
				network = "tcp6"
			}
			var plain strings.Builder
			writeCatalogSMTP(smtpCtx, &plain, network, &card)
			closeConnections()
			card.tables[start].title = item.Address + " · " + card.tables[start].title
		}
	}
	if options.view != nil {
		options.view.tables = append(options.view.tables, card.tables...)
	}
	output := strings.Join((textDisplay{}).lines(card.lines(100)), "\n")
	if result.Error != "" {
		return output, errors.New(result.Error)
	}
	return output, ctx.Err()
}

func writeCatalogDNSBL(output *strings.Builder, result *ipcheck.DNSBL, view *reportCard) int {
	table := reportTable{title: "DNSBL IPv4", headers: []string{"Зона", "Результат"}}
	if result == nil {
		fmt.Fprintln(output, "DNSBL IPv4 · нет замера")
		table.addRow(reportSpan{text: "IPv4"}, reportSpan{"Нет замера", ansiPartial})
		view.addTable(table)
		return 0
	}
	answered := max(0, result.Checked-result.Errors)
	table.note = fmt.Sprintf("Ответили %d · совпадений %d · ошибок %d · отказов %d",
		answered, len(result.Listed), result.Errors, len(result.Refused))
	fmt.Fprintln(output, "DNSBL IPv4 · "+strings.ToLower(table.note))
	for _, hit := range result.Listed {
		fmt.Fprintf(output, "  %s · %s\n", hit.Zone, hit.Answer)
		table.addRow(reportSpan{text: hit.Zone}, reportSpan{hit.Answer, ansiError})
	}
	if len(result.Refused) > 0 {
		fmt.Fprintln(output, "  Отказали · "+strings.Join(result.Refused, ", "))
		table.addRow(reportSpan{text: "Отказали"}, reportSpan{strings.Join(result.Refused, ", "), ansiPartial})
	}
	if len(table.rows) == 0 {
		if answered == 0 {
			table.addRow(reportSpan{text: "Проверка"}, reportSpan{"Нет ответов", ansiPartial})
		} else {
			table.addRow(reportSpan{text: "Совпадения"}, reportSpan{"0", ansiSuccess})
		}
	}
	view.addTable(table)
	return answered
}

func writeCatalogDTIH(output *strings.Builder, result *ipcheck.DTIH, view *reportCard) bool {
	table := reportTable{title: "Kinetio DTIH", headers: []string{"Область", "Результат"}}
	if result == nil {
		fmt.Fprintln(output, "Kinetio DTIH · нет данных")
		table.addRow(reportSpan{text: "Репутация"}, reportSpan{"Нет данных", ansiPartial})
		view.addTable(table)
		return false
	}
	if result.Error != "" {
		fmt.Fprintln(output, "Kinetio DTIH · "+result.Error)
		table.addRow(reportSpan{text: "Репутация"}, reportSpan{result.Error, ansiError})
		view.addTable(table)
		return false
	}
	fmt.Fprintf(output, "Kinetio DTIH · записей проверено %d\n", result.TotalEntries)
	table.note = fmt.Sprintf("Проверено записей %d", result.TotalEntries)
	if result.Listed {
		fmt.Fprintln(output, "  Адрес в списке · "+result.MatchNetwork)
		table.addRow(reportSpan{text: "Адрес"}, reportSpan{"В списке · " + result.MatchNetwork, ansiError})
	} else {
		fmt.Fprintln(output, "  Адрес · совпадений 0")
		table.addRow(reportSpan{text: "Адрес"}, reportSpan{"Совпадений 0", ansiSuccess})
	}
	if result.Subnet24 != "" {
		fmt.Fprintf(output, "  %s · совпадений %d\n", result.Subnet24, result.Subnet24Hits)
		table.addPlainRow(result.Subnet24, fmt.Sprintf("Совпадений %d", result.Subnet24Hits))
	}
	if result.ASNPrefixes > 0 {
		fmt.Fprintf(output, "  AS%d · совпадений %d из %d префиксов\n", result.ASN, result.ASNHits, result.ASNPrefixes)
		table.addPlainRow(fmt.Sprintf("AS%d", result.ASN), fmt.Sprintf("Совпадений %d из %d префиксов", result.ASNHits, result.ASNPrefixes))
	}
	view.addTable(table)
	return result.TotalEntries > 0
}

func writeCatalogSMTP(ctx context.Context, output *strings.Builder, network string, view *reportCard) {
	domains := [...]string{"gmail.com", "outlook.com"}
	rows := [len(domains)]reportSpan{}
	var wg sync.WaitGroup
	for i, domain := range domains {
		wg.Go(func() {
			rows[i] = catalogSMTPProbe(ctx, domain, network)
		})
	}
	wg.Wait()
	table := reportTable{title: "Исходящий SMTP · TCP 25", headers: []string{"Домен", "Результат"}}
	for i, row := range rows {
		fmt.Fprintln(output, "  "+domains[i]+" · "+row.text)
		table.addRow(reportSpan{text: domains[i]}, row)
	}
	view.addTable(table)
}

func catalogSMTPProbe(ctx context.Context, domain, network string) reportSpan {
	query, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	mail, err := net.DefaultResolver.LookupMX(query, domain)
	if err != nil {
		return reportSpan{"DNS MX · " + errorMessage(err), ansiError}
	}
	if len(mail) == 0 || mail[0].Host == "." {
		return reportSpan{"нет MX-записи", ansiPartial}
	}
	// Either of the first two MX hosts can confirm reachability for the chosen IP family.
	var failures []string
	for _, host := range mail[:min(2, len(mail))] {
		name := strings.TrimSuffix(host.Host, ".")
		start := time.Now()
		conn, err := ipcheck.DialFromSource(query, network, net.JoinHostPort(name, "25"), 2*time.Second)
		if err == nil {
			conn.Close()
			return reportSpan{fmt.Sprintf("%s · TCP доступен · %.1f мс", name, milliseconds(time.Since(start))), ansiSuccess}
		}
		failures = append(failures, errorMessage(err))
	}
	failures = slices.Compact(failures)
	return reportSpan{strings.Join(failures, " · "), ansiError}
}
