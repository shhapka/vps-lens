package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/shhapka/vps-lens/internal/tested/ipcheck"
)

var catalogGeoBlockSites = []string{
	"spotify.com", "netflix.com", "patreon.com", "swagger.io", "snyk.io",
	"mongodb.com", "autodesk.com", "graylog.org", "redis.io", "copilot.microsoft.com",
}

var catalogDPISites = []string{
	"youtube.com", "redirector.googlevideo.com/report_mapping?di=no", "discord.com",
	"instagram.com", "facebook.com", "x.com", "linkedin.com", "rutracker.org",
	"digitalocean.com", "amnezia.org", "getoutline.org", "mailfence.com",
	"flibusta.is", "rezka.ag", "api.telegram.org", "play.google.com", "github.com", "raw.githubusercontent.com",
}

func checkCatalogGeoBlock(ctx context.Context, options catalogOptions, update progressUpdate) (string, error) {
	update.phase("Ответы сайтов по HTTP и HTTPS")
	output, replies, table := catalogWebsiteChecks(ctx, catalogGeoBlockSites)
	options.view.addMetrics(reportField{"Ответы HTTP(S)", fmt.Sprintf("%d из %d", replies, len(catalogGeoBlockSites))})
	options.view.addTable(table)
	if ctx.Err() != nil {
		return output, ctx.Err()
	}
	if replies == 0 {
		return output, errors.New("сайты не вернули ответов HTTP или HTTPS")
	}
	return output, nil
}

func checkCatalogDPI(ctx context.Context, options catalogOptions, update progressUpdate) (string, error) {
	update.phase("DNS, HTTP, TLS и Telegram")
	var (
		dns       string
		dnsTables []reportTable
		web       string
		webTable  reportTable
		dpi       *ipcheck.DPI
		wg        sync.WaitGroup
	)
	wg.Go(func() { dns, dnsTables = catalogDNSChecks(ctx) })
	wg.Go(func() { web, _, webTable = catalogWebsiteChecks(ctx, catalogDPISites) })
	wg.Go(func() { dpi = ipcheck.RunDPI(ctx, "каталог VPS Lens", true) })
	wg.Wait()

	var output strings.Builder
	fmt.Fprintln(&output, "Доступность DNS · запросы записей A")
	fmt.Fprintln(&output, dns)
	fmt.Fprintln(&output, "\nДоступность сайтов")
	fmt.Fprintln(&output, web)
	fmt.Fprintln(&output, "\nTLS, получение данных и Telegram")
	for _, table := range dnsTables {
		options.view.addTable(table)
	}
	options.view.addTable(webTable)
	probes := reportTable{title: "TLS, передача данных и Telegram", headers: []string{"Узел", "Проба", "Статус", "Подробности"}}
	for _, probe := range dpi.Probes {
		status := "ошибка запроса"
		tone := ansiError
		switch probe.Status {
		case "ok":
			status = "ответ получен"
			tone = ansiSuccess
		case "blocked":
			status = "соединение не завершилось"
		case "throttled":
			status = "передача остановилась"
			tone = ansiPartial
		}
		kind := probe.Kind
		switch kind {
		case "sni":
			kind = "TLS"
		case "tcp16":
			kind = "загрузка"
		case "mtproto":
			kind = "MTProto"
		}
		probes.addRow(reportSpan{text: probe.Name}, reportSpan{kind, ansiTrack}, reportSpan{status, tone}, reportSpan{text: probe.Detail})
		if probe.Detail != "" {
			status += " · " + probe.Detail
		}
		fmt.Fprintf(&output, "  %s · %s · %s\n", probe.Name, kind, status)
	}
	options.view.addMetrics(reportField{"Сбои / пробы", fmt.Sprintf("%d / %d", dpi.Blocked, dpi.Total)})
	options.view.addTable(probes)
	fmt.Fprintf(&output, "Сбои соединения и зависания передачи · %d из %d проб\n", dpi.Blocked, dpi.Total)
	return output.String(), ctx.Err()
}

type catalogDNSProvider struct {
	name, address, tlsName, dohURL string
}

var catalogDNSProviders = []catalogDNSProvider{
	{"Cloudflare", "1.1.1.1", "one.one.one.one", "https://cloudflare-dns.com/dns-query"},
	{"Google", "8.8.8.8", "dns.google", "https://dns.google/resolve"},
}

type catalogDNSQuery struct {
	label  string
	lookup func(context.Context, string) ([]netip.Addr, error)
}

func catalogDNSChecks(ctx context.Context) (string, []reportTable) {
	queries := []catalogDNSQuery{{
		"Системный DNS", func(ctx context.Context, domain string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip4", domain)
		},
	}}
	for _, provider := range catalogDNSProviders {
		plain, encrypted := catalogResolver(provider, false), catalogResolver(provider, true)
		queries = append(queries,
			catalogDNSQuery{provider.name + " :53", func(ctx context.Context, domain string) ([]netip.Addr, error) {
				return plain.LookupNetIP(ctx, "ip4", domain)
			}},
			catalogDNSQuery{provider.name + " DoT", func(ctx context.Context, domain string) ([]netip.Addr, error) {
				return encrypted.LookupNetIP(ctx, "ip4", domain)
			}},
			catalogDNSQuery{provider.name + " DoH", func(ctx context.Context, domain string) ([]netip.Addr, error) {
				return catalogDoH(ctx, provider.dohURL, domain)
			}},
		)
	}
	domains := [...]string{"example.com.", "www.youtube.com."}
	var report strings.Builder
	var tables []reportTable
	for _, domain := range domains {
		fmt.Fprintln(&report, "  "+domain)
		output := make([]reportSpan, len(queries))
		var wg sync.WaitGroup
		for i, query := range queries {
			wg.Go(func() {
				probe, cancel := context.WithTimeout(ctx, 4*time.Second)
				defer cancel()
				addresses, err := query.lookup(probe, domain)
				if err != nil {
					output[i] = reportSpan{errorMessage(err), ansiError}
					return
				}
				slices.SortFunc(addresses, netip.Addr.Compare)
				addresses = slices.Compact(addresses)
				names := make([]string, 0, len(addresses))
				for _, address := range addresses {
					names = append(names, address.String())
				}
				output[i] = reportSpan{strings.Join(names, ", "), ansiMeasure}
			})
		}
		wg.Wait()
		table := reportTable{title: "Записи A · " + domain, headers: []string{"Резолвер", "Ответ"}}
		for i, line := range output {
			fmt.Fprintln(&report, "    "+queries[i].label+" · "+line.text)
			table.addRow(reportSpan{text: queries[i].label}, line)
		}
		tables = append(tables, table)
	}
	fmt.Fprintln(&report, "  Сравнивай наличие ответов. Разные адреса могут быть нормой для CDN.")
	return strings.TrimSpace(report.String()), tables
}

func catalogResolver(provider catalogDNSProvider, encrypted bool) *net.Resolver {
	dialer := &net.Dialer{}
	if encrypted {
		tlsDialer := &tls.Dialer{NetDialer: dialer, Config: &tls.Config{
			ServerName: provider.tlsName, MinVersion: tls.VersionTLS12,
		}}
		return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return tlsDialer.DialContext(ctx, "tcp", net.JoinHostPort(provider.address, "853"))
		}}
	}
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, net.JoinHostPort(provider.address, "53"))
	}}
}

func catalogDoH(ctx context.Context, address, domain string) ([]netip.Addr, error) {
	target, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	target.RawQuery = url.Values{"name": {domain}, "type": {"A"}}.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/dns-json")
	response, err := performRequest(request, 4*time.Second)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", response.StatusCode)
	}
	var result struct {
		Status *int
		Answer []struct {
			Type int
			Data string
		}
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 32<<10)).Decode(&result); err != nil {
		return nil, err
	}
	if result.Status == nil {
		return nil, errors.New("DoH не вернул статус DNS")
	}
	if *result.Status != 0 {
		return nil, fmt.Errorf("код DNS %d", *result.Status)
	}
	var addresses []netip.Addr
	for _, answer := range result.Answer {
		if answer.Type == 1 {
			if address, err := netip.ParseAddr(answer.Data); err == nil && address.Is4() {
				addresses = append(addresses, address)
			}
		}
	}
	if len(addresses) == 0 {
		return nil, errors.New("DNS не вернул запись A")
	}
	return addresses, nil
}
