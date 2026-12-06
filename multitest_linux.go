package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type catalogOptions struct {
	diskDir       string
	sshPort       int
	yabsGeekbench bool
}

type catalogCheck func(context.Context, catalogOptions, progressUpdate) (string, error)

type catalogTest struct {
	id string
	menuItem
	timeout time.Duration
	check   catalogCheck
}

var testCatalog = [...]catalogTest{
	{"ip-region", menuItem{"IP Region", "Геобазы и регионы сервисов по IPv4 и IPv6", "≈40 с"}, 3 * time.Minute, upstreamCheck(ipRegionTool)},
	{"geoblock", menuItem{"Censorcheck · геоблок", "Доступность зарубежных сайтов", "≈1–2 мин"}, 5 * time.Minute, upstreamCheck(geoBlockTool)},
	{"dpi", menuItem{"Censorcheck · DPI", "DNS, Telegram и доступность сайтов", "≈2–3 мин"}, 7 * time.Minute, upstreamCheck(dpiTool)},
	{"tlab", menuItem{"Фильтрация сайтов · TLab", "DNS, TLS и ответы HTTP", "≈10–45 с"}, 2 * time.Minute, checkWebsiteFiltering},
	{"iperf3-ru", menuItem{"iPerf3 · Россия", "Загрузка и отдача до пяти городов", "≈2–4 мин"}, 6 * time.Minute, checkRussianIPerf},
	{"yabs", menuItem{"YABS", "Система, fio и iPerf3", "≈5–12 мин"}, 25 * time.Minute, upstreamCheck(yabsTool)},
	{"ip-check-place", menuItem{"IP Check Place", "Доступ к стримингам и AI-сервисам", "≈1–3 мин"}, 7 * time.Minute, upstreamCheck(ipQualityTool)},
	{"bench", menuItem{"bench.sh", "Система, запись на диск и Ookla", "≈3–5 мин"}, 12 * time.Minute, upstreamCheck(benchTool)},
	{"ipquality", menuItem{"IPQuality", "Тип IP, базы риска, DNSBL и порт 25", "≈1–3 мин"}, 7 * time.Minute, upstreamCheck(ipQualityTool)},
	{"sysbench-cpu", menuItem{"sysbench CPU", "Бенчмарк одного потока", "≈10–15 с"}, time.Minute, checkSysbenchCPU},
	{"ping-map", menuItem{"Пинг-карта", "Задержка и потери из разных стран", "≈15–60 с"}, 75 * time.Second, checkIncomingPing},
	{"ssh-ru", menuItem{"Доступность SSH из России", "Проверка TCP-порта с российских узлов", "≈15–60 с"}, 75 * time.Second, checkIncomingSSH},
}

func selectCatalogTests(input string) ([]int, error) {
	input = strings.TrimSpace(input)
	selected := [len(testCatalog)]bool{}
	if input == "" || strings.EqualFold(input, "all") {
		for i := range selected {
			selected[i] = true
		}
	} else {
		for _, token := range strings.FieldsFunc(input, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
			start, end, ok := catalogRange(token)
			if !ok {
				return nil, fmt.Errorf("неизвестный тест %q · укажи номера от 1 до %d, диапазон или ID теста", token, len(testCatalog))
			}
			for i := start; i <= end; i++ {
				selected[i] = true
			}
		}
	}
	var result []int
	for i, include := range selected {
		if include {
			result = append(result, i)
		}
	}
	if len(result) == 0 {
		return nil, errors.New("выбери хотя бы один тест")
	}
	return result, nil
}

func catalogRange(value string) (int, int, bool) {
	for i, test := range testCatalog {
		if value == test.id {
			return i, i, true
		}
	}
	left, right, rangeSelected := strings.Cut(value, "-")
	first, firstErr := strconv.Atoi(left)
	last, lastErr := first, firstErr
	if rangeSelected {
		last, lastErr = strconv.Atoi(right)
	}
	return first - 1, last - 1, firstErr == nil && lastErr == nil && first >= 1 && first <= last && last <= len(testCatalog)
}

const (
	catalogCompleted = "completed"
	catalogFailed    = "failed"
	catalogSkipped   = "skipped"
)

type catalogResult struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
	TimeMS int64  `json:"duration_ms"`
	Output string `json:"output,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type catalogReport struct {
	SchemaVersion int             `json:"schema_version"`
	Version       string          `json:"version"`
	Profile       string          `json:"profile"`
	StartedAt     time.Time       `json:"started_at"`
	Tests         []catalogResult `json:"tests"`
}

func runCatalog(ctx context.Context, selected []int, options catalogOptions, display textDisplay, jsonOutput bool, out io.Writer) error {
	result := catalogReport{SchemaVersion: 1, Version: version, Profile: "multitest", StartedAt: time.Now().UTC()}
	title := "VPS Lens " + version + " · MultiTest"
	var live *liveReport
	if !jsonOutput {
		live = beginLiveReport(title, result.StartedAt, len(selected), display, out)
	}
	// Both menu entries use the same upstream IPQuality command.
	var ipQuality *catalogResult
	completed := 0
	for _, index := range selected {
		test := testCatalog[index]
		update := live.start(test.label)
		var item catalogResult
		if test.id == "ipquality" && ipQuality != nil && ipQuality.Status == catalogCompleted && ctx.Err() == nil {
			item = *ipQuality
			item.ID, item.Name, item.TimeMS = test.id, test.label, 0
			item.Output = "Результат того же замера, что и в IP Check Place.\n\n" + item.Output
		} else {
			item = executeCatalogTest(ctx, test, options, update)
		}
		if test.id == "ip-check-place" {
			ipQuality = &item
		}
		if item.Status == catalogCompleted {
			completed++
		}
		result.Tests = append(result.Tests, item)
		if live != nil {
			live.showCard(item.card())
		}
	}
	if jsonOutput {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(result); err != nil {
			return fmt.Errorf("вывод отчёта — %w", err)
		}
	} else {
		tone := ansiSuccess
		if completed < len(selected) {
			tone = ansiPartial
		}
		status := fmt.Sprintf("Выполнено %d из %d проверок.", completed, len(selected))
		if err := live.finishText(display.paint(status, tone) + "\n"); err != nil {
			return fmt.Errorf("вывод отчёта — %w", err)
		}
	}
	if completed < len(selected) {
		return errCatalogIncomplete
	}
	return nil
}

var errCatalogIncomplete = errors.New("часть проверок не завершилась")

func executeCatalogTest(ctx context.Context, test catalogTest, options catalogOptions, update progressUpdate) catalogResult {
	item := catalogResult{ID: test.id, Name: test.label, Status: catalogCompleted}
	if ctx.Err() != nil {
		item.Status, item.Reason = catalogSkipped, errorMessage(ctx.Err())
		return item
	}
	start := time.Now()
	testCtx, cancel := context.WithTimeout(ctx, test.timeout)
	defer cancel()
	output, err := test.check(testCtx, options, update)
	item.Output, item.TimeMS = cleanCatalogOutput(output), time.Since(start).Milliseconds()
	if err == nil && item.Output == "" {
		err = errors.New("тест завершился без результатов")
	}
	if err != nil {
		item.Status, item.Reason = catalogFailed, cleanCatalogOutput(errorMessage(err))
	}
	var missing missingCatalogTools
	if errors.As(err, &missing) {
		item.Status = catalogSkipped
	}
	return item
}

func (item catalogResult) card() reportCard {
	state := "Выполнено"
	switch item.Status {
	case catalogFailed:
		state = "Ошибка"
	case catalogSkipped:
		state = "Пропущено"
	}
	rows := []reportField{{"Статус", state + " · " + (time.Duration(item.TimeMS) * time.Millisecond).String()}}
	if item.Reason != "" {
		rows = append(rows, reportField{"Причина", item.Reason})
	}
	return reportCard{title: item.Name, rows: rows, body: item.Output}
}
