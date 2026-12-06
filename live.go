package main

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

type progressUpdate func(string)

func (update progressUpdate) phase(text string) {
	if update != nil {
		update(text)
	}
}

type liveReport struct {
	out     io.Writer
	display textDisplay
	total   int
	mu      sync.Mutex
	step    int
	name    string
	phase   string
	started time.Time
	begin   time.Time
	marks   []reportSpan
	err     error
	stop    chan struct{}
	done    chan struct{}
}

func startLiveReport(result report, display textDisplay, out io.Writer) *liveReport {
	return beginLiveReport(result.title(), result.StartedAt, result.plan.count(), display, out)
}

func beginLiveReport(title string, startedAt time.Time, total int, display textDisplay, out io.Writer) *liveReport {
	live := &liveReport{out: out, display: display, total: total, begin: startedAt}
	live.write("\n" + display.heading(title, startedAt.Format("2006-01-02 15:04:05 MST")) + "\n")
	if display.terminal && display.color {
		live.stop, live.done = make(chan struct{}), make(chan struct{})
		go live.refresh()
	}
	return live
}

func (live *liveReport) refresh() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	defer close(live.done)
	for {
		select {
		case <-live.stop:
			return
		case <-ticker.C:
			live.mu.Lock()
			if live.name != "" {
				live.drawProgress()
			}
			live.mu.Unlock()
		}
	}
}

func (live *liveReport) start(name string) progressUpdate {
	if live == nil {
		return nil
	}
	live.mu.Lock()
	defer live.mu.Unlock()
	live.step++
	live.name, live.phase, live.started = name, "", time.Now()
	live.drawProgress()
	return live.setPhase
}

func (live *liveReport) setPhase(phase string) {
	live.mu.Lock()
	defer live.mu.Unlock()
	phase = strings.Join(strings.Fields(cleanCatalogOutput(phase)), " ")
	if live.phase == phase {
		return
	}
	live.phase = phase
	live.drawProgress()
}

func (live *liveReport) drawProgress() {
	if !live.display.terminal {
		return
	}
	line := live.progressLine(time.Since(live.started), time.Since(live.begin))
	if live.display.color {
		live.write("\r\x1b[2K" + live.display.drawLine(line))
		return
	}
	live.write(live.display.drawLine(line) + "\n")
}

func (live *liveReport) progressLine(stepElapsed, totalElapsed time.Duration) reportLine {
	width := live.display.width
	prefix := fmt.Sprintf("%d/%d", live.step, live.total)
	if cellWidth(prefix)+5 >= width {
		return reportLine{{ellipsisCells(prefix+" "+live.name, width), ansiTitle}}
	}
	timeLabel := elapsedLabel(stepElapsed) + " / " + elapsedLabel(totalElapsed)
	if width < 72 {
		timeLabel = elapsedLabel(stepElapsed)
	}
	line := reportLine{{prefix, ansiAccent}, {text: "  "}}
	if width >= 58 && live.total <= 12 {
		line = append(line, live.marks...)
		line = append(line, reportSpan{"●", ansiAccent})
		line = append(line, reportSpan{strings.Repeat("·", max(0, live.total-live.step)), ansiBorder}, reportSpan{text: "  "})
	}
	available := max(1, width-line.width()-cellWidth(timeLabel)-2)
	name := ellipsisCells(live.name, available)
	detail := ""
	if remaining := available - cellWidth(name) - 3; live.phase != "" && remaining >= 8 {
		detail = " · " + ellipsisCells(live.phase, remaining)
	}
	line = append(line, reportSpan{name, ansiTitle}, reportSpan{detail, ansiTrack})
	line = append(line, reportSpan{text: strings.Repeat(" ", max(1, width-line.width()-cellWidth(timeLabel)))}, reportSpan{timeLabel, ansiMeasure})
	if line.width() > width {
		return reportLine{{ellipsisCells(prefix+" "+live.name, width), ansiTitle}}
	}
	return line
}

func (live *liveReport) show(result report, test testChoice) {
	if live == nil {
		return
	}
	live.showCard(result.cards(live.display.panels)[test-1])
}

func (live *liveReport) showCard(card reportCard) {
	live.mu.Lock()
	defer live.mu.Unlock()
	if live.display.color {
		live.write("\r\x1b[2K")
	}
	if live.name != "" {
		if card.badge.text == "" {
			card.badge = reportSpan{"✓ Готово", ansiSuccess}
			if card.problem != "" {
				card.badge = reportSpan{"× Ошибка", ansiError}
			}
		}
		mark := "✓"
		switch card.badge.tone {
		case ansiError:
			mark = "×"
		case ansiPartial:
			mark = "–"
		}
		live.marks = append(live.marks, reportSpan{mark, card.badge.tone})
		card.badge.text += "  " + measuredDuration(time.Since(live.started))
	}
	live.name = ""
	live.write(strings.Join(card.render(live.display, live.display.width), "\n") + "\n\n")
}

func (live *liveReport) finish(result report) error {
	status, tone := result.status()
	footer := live.display.renderVerdict(result.Verdict)
	if footer != "" {
		footer += "\n"
	}
	footer += strings.Join(live.display.lines(textRows(status, tone, live.display.width)), "\n") + "\n"
	return live.finishText(footer)
}

func (live *liveReport) finishText(footer string) error {
	if live.stop != nil {
		close(live.stop)
		<-live.done
	}
	live.write(footer)
	return live.err
}

func (live *liveReport) write(text string) {
	if live.err == nil {
		_, live.err = io.WriteString(live.out, text)
	}
}
