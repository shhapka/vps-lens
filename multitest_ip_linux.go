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

func checkCatalogIPRegion(ctx context.Context, _ catalogOptions, update progressUpdate) (string, error) {
	return catalogIPServices(ctx, update, true)
}

func checkCatalogIPAccess(ctx context.Context, _ catalogOptions, update progressUpdate) (string, error) {
	return catalogIPServices(ctx, update, false)
}

type catalogIPObservation struct {
	family   string
	address  string
	problem  string
	geo      []ipcheck.Geo
	services []ipcheck.Service
}

func catalogIPServices(ctx context.Context, update progressUpdate, includeGeo bool) (string, error) {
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
			continue
		}
		fmt.Fprintln(&output, result.family+" · "+result.address)
		if includeGeo {
			if writeCatalogGeo(&output, result.geo) > 0 {
				observed = true
			}
		}
		replies, regions := writeCatalogServices(&output, result.services)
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

func writeCatalogGeo(output *strings.Builder, rows []ipcheck.Geo) int {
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
	if total == 0 {
		fmt.Fprintln(output, "  Регион по геобазам · нет результата")
	} else if tied {
		fmt.Fprintln(output, "  Регион по геобазам · нет единого ответа")
	} else {
		fmt.Fprintf(output, "  Регион по геобазам · %s · %d из %d ответивших баз\n", country, votes[country], total)
	}
	if mismatch {
		slices.Sort(countries)
		for i, code := range countries {
			countries[i] = fmt.Sprintf("%s %d", code, votes[code])
		}
		fmt.Fprintln(output, "  Ответы баз · "+strings.Join(countries, " · "))
	}
	for _, row := range rows {
		fmt.Fprintf(output, "  %s · ", row.Source)
		if row.Error != "" {
			fmt.Fprintln(output, row.Error)
			continue
		}
		var details []string
		for _, value := range []string{row.Country, row.City, row.Org} {
			if value != "" {
				details = append(details, value)
			}
		}
		if row.ASN > 0 {
			details = append(details, fmt.Sprintf("AS%d", row.ASN))
		}
		for _, flag := range []struct {
			label string
			value *bool
		}{{"хостинг", row.Hosting}, {"прокси", row.Proxy}, {"VPN", row.VPN}, {"Tor", row.Tor}, {"жалобы", row.Abuser}} {
			if flag.value != nil && *flag.value {
				details = append(details, flag.label)
			}
		}
		if row.Type != "" && row.Type != "hosting" && row.Type != "datacenter" {
			details = append(details, row.Type)
		} else if (row.Type == "hosting" || row.Type == "datacenter") && (row.Hosting == nil || !*row.Hosting) {
			details = append(details, "хостинг")
		}
		if len(details) == 0 {
			details = append(details, "сведений нет")
		}
		fmt.Fprintln(output, strings.Join(details, " · "))
	}
	return total
}

func writeCatalogServices(output *strings.Builder, services []ipcheck.Service) (replies, regions int) {
	fmt.Fprintln(output, "  Сервисы")
	for _, service := range services {
		status := "ошибка запроса"
		switch service.Status {
		case "ok":
			status = "ответ получен"
		case "blocked":
			status = "доступ ограничен"
		case "unsupported":
			status = "регион не поддерживается"
		case "captcha":
			status = "проверка защиты сайта"
		}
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
	return replies, regions
}

func checkCatalogIPQuality(ctx context.Context, _ catalogOptions, update progressUpdate) (string, error) {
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
	}
	if result.IPv6 != "" {
		fmt.Fprintln(&output, "IPv6 · "+result.IPv6)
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
	}
	if result.RDNS != "" {
		fmt.Fprintln(&output, "PTR · "+result.RDNS)
	}
	fmt.Fprintf(&output, "\nРепутация адреса %s\n", primary)
	geoReplies := writeCatalogGeo(&output, result.Geo)
	dnsblReplies := writeCatalogDNSBL(&output, result.DNSBL)
	reputationReply := writeCatalogDTIH(&output, result.DTIH)
	hasEvidence := geoReplies > 0 || dnsblReplies > 0 || reputationReply
	if hasEvidence {
		fmt.Fprintf(&output, "\nОценка VPS Lens · %d/100\n", result.Score)
		for _, penalty := range ipcheck.Penalties(result) {
			fmt.Fprintf(&output, "  −%d · %s\n", penalty.Points, penalty.Text)
		}
	} else {
		fmt.Fprintln(&output, "\nОценка VPS Lens · недостаточно данных")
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
	writeCatalogSMTP(ctx, &output, network)
	if ctx.Err() != nil {
		return output.String(), ctx.Err()
	}
	if !hasEvidence {
		return output.String(), errors.New("данные о репутации и геолокации не получены")
	}
	return output.String(), nil
}

func writeCatalogDNSBL(output *strings.Builder, result *ipcheck.DNSBL) int {
	if result == nil {
		fmt.Fprintln(output, "DNSBL IPv4 · нет замера")
		return 0
	}
	answered := max(0, result.Checked-result.Errors)
	fmt.Fprintf(output, "DNSBL IPv4 · ответили %d · совпадений %d · ошибок %d · отказов %d\n",
		answered, len(result.Listed), result.Errors, len(result.Refused))
	for _, hit := range result.Listed {
		fmt.Fprintf(output, "  %s · %s\n", hit.Zone, hit.Answer)
	}
	if len(result.Refused) > 0 {
		fmt.Fprintln(output, "  Отказали · "+strings.Join(result.Refused, ", "))
	}
	return answered
}

func writeCatalogDTIH(output *strings.Builder, result *ipcheck.DTIH) bool {
	if result == nil {
		fmt.Fprintln(output, "Kinetio DTIH · нет данных")
		return false
	}
	if result.Error != "" {
		fmt.Fprintln(output, "Kinetio DTIH · "+result.Error)
		return false
	}
	fmt.Fprintf(output, "Kinetio DTIH · записей проверено %d\n", result.TotalEntries)
	if result.Listed {
		fmt.Fprintln(output, "  Адрес в списке · "+result.MatchNetwork)
	} else {
		fmt.Fprintln(output, "  Адрес · совпадений 0")
	}
	if result.Subnet24 != "" {
		fmt.Fprintf(output, "  %s · совпадений %d\n", result.Subnet24, result.Subnet24Hits)
	}
	if result.ASNPrefixes > 0 {
		fmt.Fprintf(output, "  AS%d · совпадений %d из %d префиксов\n", result.ASN, result.ASNHits, result.ASNPrefixes)
	}
	return result.TotalEntries > 0
}

func writeCatalogSMTP(ctx context.Context, output *strings.Builder, network string) {
	domains := [...]string{"gmail.com", "outlook.com"}
	rows := [len(domains)]string{}
	var wg sync.WaitGroup
	for i, domain := range domains {
		wg.Go(func() {
			rows[i] = catalogSMTPProbe(ctx, domain, network)
		})
	}
	wg.Wait()
	for _, row := range rows {
		fmt.Fprintln(output, "  "+row)
	}
}

func catalogSMTPProbe(ctx context.Context, domain, network string) string {
	query, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	mail, err := net.DefaultResolver.LookupMX(query, domain)
	if err != nil {
		return domain + " · DNS MX · " + errorMessage(err)
	}
	if len(mail) == 0 || mail[0].Host == "." {
		return domain + " · нет MX-записи"
	}
	// Either of the first two MX hosts can confirm reachability for the chosen IP family.
	var failures []string
	for _, host := range mail[:min(2, len(mail))] {
		name := strings.TrimSuffix(host.Host, ".")
		dialer := net.Dialer{Timeout: 2 * time.Second}
		start := time.Now()
		conn, err := dialer.DialContext(query, network, net.JoinHostPort(name, "25"))
		if err == nil {
			conn.Close()
			return fmt.Sprintf("%s · %s · TCP доступен · %.1f мс", domain, name, milliseconds(time.Since(start)))
		}
		failures = append(failures, errorMessage(err))
	}
	failures = slices.Compact(failures)
	return domain + " · " + strings.Join(failures, " · ")
}
