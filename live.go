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
	err     error
	stop    chan struct{}
	done    chan struct{}
}

func startLiveReport(result report, display textDisplay, out io.Writer) *liveReport {
	return beginLiveReport(result.title(), result.StartedAt, result.plan.count(), display, out)
}

func beginLiveReport(title string, startedAt time.Time, total int, display textDisplay, out io.Writer) *liveReport {
	live := &liveReport{out: out, display: display, total: total}
	live.write("\n" + display.paint(title, ansiAccent) + "\n")
	live.write("Замер " + startedAt.Format("2006-01-02 15:04:05 MST") + "\n\n")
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
	live.phase = phase
	live.drawProgress()
}

func (live *liveReport) drawProgress() {
	if !live.display.terminal {
		return
	}
	elapsed := time.Since(live.started).Truncate(time.Second)
	text := fmt.Sprintf("%d/%d  %s  %s", live.step, live.total, elapsed, live.name)
	if live.phase != "" {
		text += " · " + live.phase
	}
	if live.display.color {
		line := wrapCells(text, live.display.width)[0]
		live.write("\r\x1b[2K" + live.display.paint(line, ansiAccent))
		return
	}
	live.write(text + "\n")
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
	live.name = ""
	if live.display.panels {
		width := live.display.width
		live.write(strings.Join(live.display.frame(card.lines(width-4), width), "\n") + "\n\n")
		return
	}
	for _, line := range card.lines(live.display.width) {
		live.write(live.display.drawLine(line) + "\n")
	}
	live.write("\n")
}

func (live *liveReport) finish(result report) error {
	status, tone := result.status()
	return live.finishText(live.display.paint(status, tone) + "\n" + live.display.renderVerdict(result.Verdict))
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
