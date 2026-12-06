package main

import (
	"strings"
	"testing"
	"time"
)

func TestReportLayoutKeepsLongResultsInsideTerminal(t *testing.T) {
	table := reportTable{
		title:   "Доступность сайтов",
		headers: []string{"Сайт", "DNS", "HTTP", "HTTPS"},
	}
	table.addRow(
		reportSpan{text: "redirector.googlevideo.com/report_mapping?di=no"},
		reportSpan{"✓", ansiSuccess},
		reportSpan{"lookup speedtest-secondary.example.com: i/o timeout", ansiError},
		reportSpan{"451 · ограничение по правовым причинам", ansiPartial},
	)
	table.addRow(reportSpan{text: "\x1b[2Juntrusted.example"}, reportSpan{"197.9", ansiMeasure})
	card := reportCard{
		title: "Проверка доступности зарубежных сайтов",
		badge: reportSpan{"✓ Готово  00:17", ansiSuccess},
		metrics: []reportField{
			{"IPv6", "2001:db8:ffff:ffff:ffff:ffff:ffff:ffff"},
			{"Ответы HTTP(S)", "1 из 2"},
		},
		tables: []reportTable{table},
	}
	catalog := catalogReport{Tests: []catalogResult{
		{Name: card.title, Status: catalogCompleted, TimeMS: 17700},
		{Name: "Недоступный тест", Status: catalogSkipped},
	}}
	for _, width := range []int{24, 32, 41, 58, 76, 110} {
		display := textDisplay{width: width, panels: width >= 32}
		report := strings.Join(card.render(display, width), "\n") + "\n" + catalog.summary(display, 1, 21*time.Second)
		for _, line := range strings.Split(report, "\n") {
			if cellWidth(line) > width {
				t.Errorf("width %d overflow: %q", width, line)
			}
		}
		for _, value := range []string{"451", "timeout", "Пропущено"} {
			if !strings.Contains(report, value) {
				t.Errorf("width %d lost %q", width, value)
			}
		}
		if strings.ContainsRune(report, '\x1b') {
			t.Errorf("width %d produced escapes for monochrome output", width)
		}
	}
}

func TestProgressFitsLongCatalogPhases(t *testing.T) {
	for _, width := range []int{24, 32, 58, 72, 110} {
		live := liveReport{
			display: textDisplay{width: width}, step: 10, total: 12,
			name:  "Доступность SSH из России",
			phase: "Ожидание результатов узлов из Москвы и Санкт-Петербурга",
			marks: []reportSpan{
				{"✓", ansiSuccess}, {"✓", ansiSuccess}, {"✓", ansiSuccess},
				{"✓", ansiSuccess}, {"✓", ansiSuccess}, {"✓", ansiSuccess},
				{"×", ansiError}, {"✓", ansiSuccess}, {"–", ansiPartial},
			},
		}
		line := live.progressLine(25*time.Second, 2*time.Hour)
		if line.width() > width || !strings.Contains(live.display.drawLine(line), "10/12") {
			t.Errorf("invalid progress at width %d: %s", width, live.display.drawLine(line))
		}
	}
}
