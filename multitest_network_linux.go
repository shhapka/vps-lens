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

func checkRussianIPerf(ctx context.Context, _ catalogOptions, update progressUpdate) (string, error) {
	if err := requireCatalogTools("iperf3"); err != nil {
		return "", err
	}
	var report strings.Builder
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
			if downloadErr == nil || uploadErr == nil {
				address := net.JoinHostPort(mirror.host, strconv.Itoa(mirror.port))
				if rtt, err := netbench.TCPPing(ctx, address, 2*time.Second); err == nil {
					fmt.Fprintf(&report, "  TCP RTT   · %.1f мс\n", rtt)
				}
				fmt.Fprintln(&report)
				successes++
				break
			}
			fmt.Fprintln(&report)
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

func checkWebsiteFiltering(ctx context.Context, _ catalogOptions, update progressUpdate) (string, error) {
	update.phase("DNS, HTTP и HTTPS")
	output, _ := catalogWebsiteChecks(ctx, filteringSites[:])
	return output, ctx.Err()
}

func catalogWebsiteChecks(ctx context.Context, sites []string) (string, int) {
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
	type reading struct {
		line    string
		replied bool
	}
	output := make([]reading, len(sites))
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
			output[i].line, output[i].replied = filterSite(ctx, client, site)
		})
	}
	wg.Wait()
	const notes = "Ошибки DNS, TLS и коды HTTP показывают симптомы доступности. HTTP 403 может быть ответом защиты сайта.\n\n"
	lines := make([]string, 0, len(output))
	answered := 0
	for _, row := range output {
		if row.line != "" {
			lines = append(lines, row.line)
		}
		if row.replied {
			answered++
		}
	}
	return notes + strings.Join(lines, "\n"), answered
}

func filterSite(ctx context.Context, client *http.Client, site string) (string, bool) {
	target, err := url.Parse("https://" + site)
	if err != nil {
		return site + " · некорректный адрес", false
	}
	dnsCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if _, err := net.DefaultResolver.LookupHost(dnsCtx, target.Hostname()); err != nil {
		return fmt.Sprintf("%s · DNS: %s", site, errorMessage(err)), false
	}
	plain, httpReply := websiteStatus(ctx, client, "http://"+site)
	secure, httpsReply := websiteStatus(ctx, client, target.String())
	return fmt.Sprintf("%s · DNS ✓ · HTTP %s · HTTPS %s", site, plain, secure), httpReply || httpsReply
}

func websiteStatus(ctx context.Context, client *http.Client, endpoint string) (string, bool) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return errorMessage(err), false
	}
	request.Header.Set("User-Agent", "VPS-Lens/"+version)
	response, err := client.Do(request)
	if err != nil {
		return errorMessage(err), false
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
	return status, true
}
