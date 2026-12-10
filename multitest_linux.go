package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type catalogOptions struct {
	diskDir       string
	sshPort       int
	yabsGeekbench bool
	view          *reportCard
	ipSources     []netip.Addr
}

type catalogCheck func(context.Context, catalogOptions, progressUpdate) (string, error)

type catalogTest struct {
	id string
	menuItem
	timeout time.Duration
	check   catalogCheck
}

var testCatalog = [...]catalogTest{
	{"ip-region", menuItem{"IP Region", "Геобазы и регионы сервисов по IPv4 и IPv6", "≈5–35 с"}, time.Minute, checkCatalogIPRegion},
	{"geoblock", menuItem{"Censorcheck · геоблок", "Доступность зарубежных сайтов", "≈10–45 с"}, 2 * time.Minute, checkCatalogGeoBlock},
	{"dpi", menuItem{"Censorcheck · DPI", "DNS, Telegram и доступность сайтов", "≈5–30 с"}, time.Minute, checkCatalogDPI},
	{"tlab", menuItem{"Фильтрация сайтов · TLab", "DNS, TLS и ответы HTTP", "≈10–45 с"}, 2 * time.Minute, checkWebsiteFiltering},
	{"iperf3-ru", menuItem{"iPerf3 · Россия", "Загрузка и отдача до пяти городов", "≈2–4 мин"}, 6 * time.Minute, checkRussianIPerf},
	{"yabs", menuItem{"YABS", "Система, CPU, смешанная нагрузка диска и сеть", "≈30–90 с"}, 25 * time.Minute, checkCatalogYABS},
	{"ip-check-place", menuItem{"IP Check Place", "Доступ к стримингам и AI-сервисам", "≈5–35 с"}, time.Minute, checkCatalogIPAccess},
	{"bench", menuItem{"bench.sh", "Система, три замера записи и международная сеть", "≈20–75 с"}, 3 * time.Minute, checkCatalogBench},
	{"ipquality", menuItem{"IPQuality", "Тип IP, данные о репутации, DNSBL и порт 25", "≈5–35 с"}, time.Minute, checkCatalogIPQuality},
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
	view   reportCard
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
	completed := 0
	for _, index := range selected {
		test := testCatalog[index]
		update := live.start(test.label)
		item := executeCatalogTest(ctx, test, options, update)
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
		if err := live.finishText(result.summary(display, completed, time.Since(result.StartedAt))); err != nil {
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
	timeout := test.timeout
	switch test.id {
	case "ip-region", "ip-check-place", "ipquality":
		options.ipSources = assignedPublicIPs()
		if len(options.ipSources) > 1 {
			timeout *= time.Duration(len(options.ipSources) + 2)
		}
	}
	testCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	options.view = &item.view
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
	card := item.view
	card.title = item.Name
	card.badge = item.badge()
	card.problem = item.Reason
	if card.body == "" && len(card.tables) == 0 && len(card.metrics) == 0 && len(card.rows) == 0 && len(card.sections) == 0 {
		card.body = item.Output
	}
	return card
}

func (item catalogResult) badge() reportSpan {
	switch item.Status {
	case catalogFailed:
		return reportSpan{"× Ошибка", ansiError}
	case catalogSkipped:
		return reportSpan{"– Пропущено", ansiPartial}
	default:
		return reportSpan{"✓ Готово", ansiSuccess}
	}
}

func (report catalogReport) summary(display textDisplay, completed int, elapsed time.Duration) string {
	tone := ansiSuccess
	if completed < len(report.Tests) {
		tone = ansiPartial
	}
	status := fmt.Sprintf("Выполнено %d из %d проверок.", completed, len(report.Tests))
	if len(report.Tests) < 2 {
		return strings.Join(display.lines(textRows(status, tone, display.width)), "\n") + "\n"
	}
	table := reportTable{headers: []string{"Проверка", "Статус", "Время"}, right: map[int]bool{2: true}}
	var failed, skipped int
	for _, test := range report.Tests {
		if test.Status == catalogFailed {
			failed++
		}
		if test.Status == catalogSkipped {
			skipped++
		}
		table.addRow(reportSpan{text: test.Name}, test.badge(), reportSpan{measuredDuration(time.Duration(test.TimeMS) * time.Millisecond), ansiMeasure})
	}
	card := reportCard{
		title: "Итоги каталога",
		badge: reportSpan{status, tone},
		metrics: []reportField{
			{"Общее время", measuredDuration(elapsed)},
		},
		tables: []reportTable{table},
	}
	if failed > 0 || skipped > 0 {
		card.metrics = append(card.metrics, reportField{"Ошибки / пропуски", fmt.Sprintf("%d / %d", failed, skipped)})
	}
	return strings.Join(card.render(display, display.width), "\n") + "\n"
}
