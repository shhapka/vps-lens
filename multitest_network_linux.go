package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shhapka/vps-lens/internal/tested/netbench"
)

type catalogSpeedMirror struct {
	city string
	host string
	port int
}

// Each pair gives a published iPerf3 endpoint and an alternative in its region.
var russianSpeedMirrors = [...][2]catalogSpeedMirror{
	{{"Москва", "spd-rudp.hostkey.ru", 5201}, {"Москва", "mskst.st.mtsws.net", 3333}},
	{{"Санкт-Петербург", "st.spb.ertelecom.ru", 5201}, {"Владимир", "speed-vld.vtt.net", 5201}},
	{{"Нижний Новгород", "speed-nn.vtt.net", 5201}, {"Саранск", "speed-sar.vtt.net", 5201}},
	{{"Казань", "kazst.st.mtsws.net", 3333}, {"Саратов", "speed.vtt.net", 5201}},
	{{"Тюмень", "tumst.st.mtsws.net", 3333}, {"Воронеж", "voronezh-speedtest.corbina.net", 5201}},
}

func checkRussianIPerf(ctx context.Context, options catalogOptions, update progressUpdate) (string, error) {
	if err := requireCatalogTools("iperf3"); err != nil {
		return "", err
	}
	var report strings.Builder
	table := reportTable{
		title: "Замеры по городам", headers: []string{"Город", "Зеркало", "↓ Мбит/с", "↑ Мбит/с", "TCP RTT"},
		right: map[int]bool{2: true, 3: true, 4: true},
	}
	var bestDown, bestUp catalogThroughput
	defer func() {
		if bestDown > 0 {
			options.view.addMetrics(reportField{"Лучшая загрузка", fmt.Sprintf("%.1f Мбит/с", bestDown)})
		}
		if bestUp > 0 {
			options.view.addMetrics(reportField{"Лучшая отдача", fmt.Sprintf("%.1f Мбит/с", bestUp)})
		}
		options.view.addTable(table)
	}()
	successes := 0
	for _, alternatives := range russianSpeedMirrors {
		for _, mirror := range alternatives {
			if err := ctx.Err(); err != nil {
				return report.String(), err
			}
			fmt.Fprintf(&report, "%s · %s:%d\n", mirror.city, mirror.host, mirror.port)
			update.phase(mirror.city + " · загрузка")
			download, downloadErr := measureCatalogIPerf(ctx, mirror, true)
			update.phase(mirror.city + " · отдача")
			upload, uploadErr := measureCatalogIPerf(ctx, mirror, false)
			fmt.Fprintln(&report, "  Загрузка · "+download.speedText(downloadErr))
			fmt.Fprintln(&report, "  Отдача    · "+upload.speedText(uploadErr))
			address := net.JoinHostPort(mirror.host, strconv.Itoa(mirror.port))
			rttCell := "—"
			success := downloadErr == nil || uploadErr == nil
			if success {
				if rtt, err := netbench.TCPPing(ctx, address, 2*time.Second); err == nil {
					fmt.Fprintf(&report, "  TCP RTT   · %.1f мс\n", rtt)
					rttCell = fmt.Sprintf("%.1f мс", rtt)
				}
				successes++
			}
			bestDown, bestUp = max(bestDown, download), max(bestUp, upload)
			table.addRow(reportSpan{text: mirror.city}, reportSpan{address, ansiTrack},
				download.tableCell(downloadErr), upload.tableCell(uploadErr), reportSpan{rttCell, ansiMeasure})
			fmt.Fprintln(&report)
			if success {
				break
			}
		}
	}
	if ctx.Err() != nil {
		return report.String(), ctx.Err()
	}
	if successes == 0 {
		return report.String(), errors.New("ни одно зеркало iPerf3 не завершило замер")
	}
	return report.String(), nil
}

type catalogThroughput float64

func (throughput catalogThroughput) speedText(err error) string {
	if err != nil {
		return "нет замера · " + errorMessage(err)
	}
	return fmt.Sprintf("%.1f Мбит/с", throughput)
}

func (throughput catalogThroughput) tableCell(err error) reportSpan {
	if err != nil {
		return reportSpan{errorMessage(err), ansiPartial}
	}
	return reportSpan{fmt.Sprintf("%.1f", throughput), ansiMeasure}
}

func measureCatalogIPerf(ctx context.Context, mirror catalogSpeedMirror, reverse bool) (catalogThroughput, error) {
	args := []string{"-c", mirror.host, "-p", strconv.Itoa(mirror.port), "-t", "10", "-J"}
	if reverse {
		args = append(args, "-R")
	}
	attempt, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	output, err := runCatalogCommand(attempt, "", "iperf3", args...)
	if attempt.Err() != nil {
		return 0, attempt.Err()
	}
	var result struct {
		Error string `json:"error"`
		End   struct {
			Received struct {
				BPS float64 `json:"bits_per_second"`
			} `json:"sum_received"`
		} `json:"end"`
	}
	jsonErr := json.Unmarshal([]byte(output), &result)
	if result.Error != "" {
		return 0, errors.New(result.Error)
	}
	if err != nil {
		return 0, err
	}
	if jsonErr != nil || result.End.Received.BPS <= 0 {
		return 0, errors.New("iPerf3 не вернул скорость приёма")
	}
	return catalogThroughput(result.End.Received.BPS / 1e6), nil
}

var filteringSites = [...]string{
	"google.com", "youtube.com", "instagram.com", "facebook.com", "x.com", "patreon.com", "linkedin.com",
	"signal.org", "tiktok.com", "api.telegram.org", "discord.com", "chatgpt.com", "grok.com", "reddit.com",
	"twitch.tv", "netflix.com", "digitalocean.com", "api.cloudflare.com", "speedtest.net", "aws.amazon.com",
	"ooni.org", "torproject.org", "proton.me", "github.com",
}

func checkWebsiteFiltering(ctx context.Context, options catalogOptions, update progressUpdate) (string, error) {
	update.phase("DNS, HTTP и HTTPS")
	output, replies, table := catalogWebsiteChecks(ctx, filteringSites[:])
	options.view.addMetrics(reportField{"Ответы HTTP(S)", fmt.Sprintf("%d из %d", replies, len(filteringSites))})
	options.view.addTable(table)
	return output, ctx.Err()
}

type catalogWebsiteReading struct {
	site, dnsError      string
	http, https         string
	httpCode, httpsCode int
}

func catalogWebsiteChecks(ctx context.Context, sites []string) (string, int, reportTable) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		Timeout:   5 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	output := make([]catalogWebsiteReading, len(sites))
	parallel := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, site := range sites {
		wg.Go(func() {
			select {
			case parallel <- struct{}{}:
				defer func() { <-parallel }()
			case <-ctx.Done():
				return
			}
			output[i] = filterSite(ctx, client, site)
		})
	}
	wg.Wait()
	const notes = "HTTP 403 может быть ответом защиты сайта."
	table := reportTable{
		title: "Ответы сайтов", headers: []string{"Сайт", "DNS", "HTTP", "HTTPS"}, note: notes,
	}
	lines := make([]string, 0, len(output))
	answered := 0
	for _, row := range output {
		if row.site == "" {
			continue
		}
		if row.dnsError != "" {
			lines = append(lines, row.site+" · DNS: "+row.dnsError)
			table.addRow(reportSpan{text: row.site}, reportSpan{row.dnsError, ansiError}, reportSpan{}, reportSpan{})
			continue
		}
		if row.httpCode != 0 || row.httpsCode != 0 {
			answered++
		}
		lines = append(lines, fmt.Sprintf("%s · DNS ✓ · HTTP %s · HTTPS %s", row.site, row.http, row.https))
		table.addRow(reportSpan{text: row.site}, reportSpan{"✓", ansiSuccess},
			websiteCell(row.http, row.httpCode), websiteCell(row.https, row.httpsCode))
	}
	return "Ошибки DNS, TLS и коды HTTP показывают симптомы доступности. " + notes + "\n\n" + strings.Join(lines, "\n"), answered, table
}

func websiteCell(text string, code int) reportSpan {
	tone := ansiPartial
	switch {
	case code == 0 || code == http.StatusUnavailableForLegalReasons || code >= 500:
		tone = ansiError
	case code >= 200 && code < 300:
		tone = ansiSuccess
	case code >= 300 && code < 400:
		tone = ansiMeasure
	}
	return reportSpan{text, tone}
}

func filterSite(ctx context.Context, client *http.Client, site string) catalogWebsiteReading {
	reading := catalogWebsiteReading{site: site}
	target, err := url.Parse("https://" + site)
	if err != nil {
		reading.dnsError = "некорректный адрес"
		return reading
	}
	dnsCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if _, err := net.DefaultResolver.LookupHost(dnsCtx, target.Hostname()); err != nil {
		reading.dnsError = errorMessage(err)
		return reading
	}
	reading.http, reading.httpCode = websiteStatus(ctx, client, "http://"+site)
	reading.https, reading.httpsCode = websiteStatus(ctx, client, target.String())
	return reading
}

func websiteStatus(ctx context.Context, client *http.Client, endpoint string) (string, int) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return errorMessage(err), 0
	}
	request.Header.Set("User-Agent", "VPS-Lens/"+version)
	response, err := client.Do(request)
	if err != nil {
		return errorMessage(err), 0
	}
	defer response.Body.Close()
	status := strconv.Itoa(response.StatusCode)
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		if location, err := response.Location(); err == nil {
			status += " → " + location.Hostname()
		}
	}
	if response.StatusCode == http.StatusUnavailableForLegalReasons {
		status += " · ограничение по правовым причинам"
	}
	return status, response.StatusCode
}
