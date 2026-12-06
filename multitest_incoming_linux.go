package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const checkHostBase = "https://check-host.net"

func checkIncomingPing(ctx context.Context, options catalogOptions, update progressUpdate) (string, error) {
	ip, err := catalogPublicIPv4(ctx)
	if err != nil {
		return "", err
	}
	return runCheckHost(ctx, checkHostBase, "ping", ip, update, options.view)
}

func checkIncomingSSH(ctx context.Context, options catalogOptions, update progressUpdate) (string, error) {
	ip, err := catalogPublicIPv4(ctx)
	if err != nil {
		return "", err
	}
	port := options.sshPort
	if port == 0 {
		port = detectCatalogSSHPort(ctx)
	}
	return runCheckHost(ctx, checkHostBase, "tcp", net.JoinHostPort(ip, strconv.Itoa(port)), update, options.view)
}

func catalogPublicIPv4(ctx context.Context) (string, error) {
	address := checkIPFamily(ctx, &ipv4Endpoint, "IPv4")
	ip, err := netip.ParseAddr(address.Address)
	if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("не удалось определить публичный IPv4 этого VPS")
	}
	return ip.String(), nil
}

func detectCatalogSSHPort(ctx context.Context) int {
	connection := strings.Fields(os.Getenv("SSH_CONNECTION"))
	if len(connection) == 4 {
		if port, err := strconv.Atoi(connection[3]); err == nil && port > 0 && port <= 65535 {
			return port
		}
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	output, err := runCatalogCommand(probe, "", "sshd", "-T")
	if err == nil {
		for _, line := range strings.Split(output, "\n") {
			value, ok := strings.CutPrefix(line, "port ")
			if ok {
				if port, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && port > 0 && port <= 65535 {
					return port
				}
			}
		}
	}
	return 22
}

type checkHostNode struct {
	ASN      string
	Location []string
}

type checkHostJob struct {
	OK        int                        `json:"ok"`
	RequestID string                     `json:"request_id"`
	Nodes     map[string]json.RawMessage `json:"nodes"`
}

var safeCheckHostID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func runCheckHost(ctx context.Context, base, mode, target string, update progressUpdate, view *reportCard) (string, error) {
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	update.phase("Список узлов Check-Host")
	var available struct {
		Nodes map[string]checkHostNode `json:"nodes"`
	}
	if err := checkHostJSON(ctx, client, base+"/nodes/hosts", &available); err != nil {
		return "", err
	}
	selected := pickCheckHostNodes(available.Nodes, mode == "tcp")
	if len(selected) == 0 {
		return "", errors.New("Check-Host не вернул подходящих узлов")
	}
	params := url.Values{"host": {target}, "node": selected, "max_nodes": {strconv.Itoa(len(selected))}}
	var job checkHostJob
	if err := checkHostJSON(ctx, client, base+"/check-"+mode+"?"+params.Encode(), &job); err != nil {
		return "", err
	}
	if job.OK != 1 || !safeCheckHostID.MatchString(job.RequestID) || len(job.Nodes) == 0 {
		return "", errors.New("Check-Host не принял запрос")
	}
	update.phase("Ожидание результатов узлов")
	results, pollErr := pollCheckHost(ctx, client, base+"/check-result/"+job.RequestID, job.Nodes)
	var report strings.Builder
	link := base + "/check-report/" + job.RequestID
	fmt.Fprintln(&report, "Цель · "+target)
	fmt.Fprintln(&report, "Источник · "+link)
	table := reportTable{
		title: "Замеры с внешних узлов", headers: []string{"Локация", "Узел / ASN", "Ответы", "Потери", "Средняя задержка"},
		right: map[int]bool{2: true, 3: true, 4: true},
	}
	if mode == "tcp" {
		fmt.Fprintln(&report, "Доступность TCP с выбранных узлов России")
		table.title = "TCP-подключения с узлов России"
		table.headers = []string{"Локация", "Узел / ASN", "Статус", "Задержка", "Подробности"}
		table.right = map[int]bool{3: true}
	}
	answered := 0
	for _, id := range selected {
		node := available.Nodes[id]
		location := node.Location[2] + ", " + strings.ToUpper(node.Location[0])
		source := id
		if node.ASN != "" {
			source += " · " + node.ASN
		}
		status := "узел не запустил проверку"
		cells := []reportSpan{{status, ansiPartial}}
		if _, scheduled := job.Nodes[id]; scheduled {
			status = "результат не получен"
			cells[0].text = status
			if reading, ok := checkHostReading(mode, results[id]); ok {
				answered++
				status, cells = reading.text, reading.cells
			}
		}
		fmt.Fprintln(&report, location+" · "+source+" · "+status)
		table.addRow(append([]reportSpan{{text: location}, {source, ansiTrack}}, cells...)...)
	}
	view.addMetrics(reportField{"Цель", target}, reportField{"Ответили узлы", fmt.Sprintf("%d из %d", answered, len(selected))})
	if view != nil {
		view.rows = append(view.rows, reportField{"Отчёт Check-Host", link})
	}
	view.addTable(table)
	if pollErr != nil {
		return report.String(), pollErr
	}
	if answered == 0 {
		return report.String(), errors.New("узлы Check-Host не вернули измерений")
	}
	return report.String(), nil
}

func pickCheckHostNodes(available map[string]checkHostNode, russiaOnly bool) []string {
	ordered := make([]string, 0, len(available))
	for id := range available {
		ordered = append(ordered, id)
	}
	slices.Sort(ordered)
	countries := []string{"ru", "kz", "tr", "de", "fi", "pl", "nl", "gb", "us", "sg", "jp"}
	if russiaOnly {
		countries = countries[:1]
	}
	var selected []string
	for _, country := range countries {
		limit := 1
		if country == "ru" {
			limit = 4
		}
		seenASN := map[string]bool{}
		for _, id := range ordered {
			node := available[id]
			if len(node.Location) < 3 || !strings.EqualFold(node.Location[0], country) || (node.ASN != "" && seenASN[node.ASN]) {
				continue
			}
			seenASN[node.ASN] = true
			selected = append(selected, id)
			limit--
			if limit == 0 {
				break
			}
		}
	}
	return selected
}

func checkHostJSON(ctx context.Context, client *http.Client, endpoint string, result any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "VPS-Lens/"+version)
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("Check-Host ответил HTTP %d", response.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(result); err != nil {
		return fmt.Errorf("не удалось прочитать ответ Check-Host · %w", err)
	}
	return nil
}

func pollCheckHost(ctx context.Context, client *http.Client, endpoint string, nodes map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	pollCtx, cancel := context.WithTimeout(ctx, 42*time.Second)
	defer cancel()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	results := make(map[string]json.RawMessage, len(nodes))
	for {
		var reply map[string]json.RawMessage
		lastErr := checkHostJSON(pollCtx, client, endpoint, &reply)
		if lastErr == nil {
			for id := range nodes {
				if reading := reply[id]; len(reading) != 0 && string(reading) != "null" {
					results[id] = reading
				}
			}
			if len(results) == len(nodes) {
				return results, nil
			}
		}
		select {
		case <-pollCtx.Done():
			if ctx.Err() != nil {
				return results, ctx.Err()
			}
			if len(results) == 0 {
				if lastErr != nil {
					return results, lastErr
				}
				return results, pollCtx.Err()
			}
			return results, nil
		case <-ticker.C:
		}
	}
}

type incomingReading struct {
	text  string
	cells []reportSpan
}

func checkHostReading(mode string, raw json.RawMessage) (incomingReading, bool) {
	if mode == "tcp" {
		var readings []struct {
			Seconds *float64 `json:"time"`
			Error   string   `json:"error"`
		}
		if err := json.Unmarshal(raw, &readings); err == nil && len(readings) != 0 {
			if readings[0].Seconds != nil {
				delay := fmt.Sprintf("%.1f мс", *readings[0].Seconds*1000)
				return incomingReading{"TCP доступен · " + delay, []reportSpan{{"✓ Доступен", ansiSuccess}, {delay, ansiMeasure}}}, true
			}
			if readings[0].Error != "" {
				return incomingReading{"TCP недоступен · " + readings[0].Error, []reportSpan{
					{"× Недоступен", ansiError}, {}, {text: readings[0].Error},
				}}, true
			}
		}
		return incomingReading{}, false
	}
	var readings [][][]json.RawMessage
	if err := json.Unmarshal(raw, &readings); err != nil {
		return incomingReading{}, false
	}
	sent, received, total := 0, 0, 0.0
	for _, group := range readings {
		for _, ping := range group {
			if len(ping) == 0 {
				continue
			}
			sent++
			var seconds float64
			if len(ping) >= 2 && string(ping[0]) == `"OK"` && json.Unmarshal(ping[1], &seconds) == nil {
				received++
				total += seconds
			}
		}
	}
	if sent == 0 {
		return incomingReading{}, false
	}
	loss := float64(sent-received) * 100 / float64(sent)
	tone := ansiSuccess
	if received == 0 {
		tone = ansiError
	} else if loss > 0 {
		tone = ansiPartial
	}
	count := fmt.Sprintf("%d/%d", received, sent)
	lossValue := fmt.Sprintf("%.0f %%", loss)
	status := "ответов " + count + " · потери " + lossValue
	delay := "—"
	if received > 0 {
		delay = fmt.Sprintf("%.1f мс", total*1000/float64(received))
		status += " · среднее " + delay
	}
	return incomingReading{status, []reportSpan{{text: count}, {lossValue, tone}, {delay, ansiMeasure}}}, true
}
