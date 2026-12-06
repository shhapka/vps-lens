package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

type testChoice uint8

const (
	testAll testChoice = iota
	testCPU
	testDisk
	testNetwork
	testIP
)

type testPlan struct {
	only    testChoice
	full    bool
	monitor bool
}

func (plan testPlan) includes(test testChoice) bool {
	return plan.only == testAll || plan.only == test
}

func (plan testPlan) count() int {
	if plan.only == testAll {
		if plan.monitor {
			return 5
		}
		return 4
	}
	return 1
}

type menuTest struct {
	label    string
	detail   string
	duration string
	plan     testPlan
}

var testMenu = [...]menuTest{
	{"Быстрый прогон", "CPU, диск, сеть и IP", "≈30–60 с", testPlan{}},
	{"Полный прогон", "Нагрузка CPU, диск, все зеркала и IP", "≈3–6 мин", testPlan{full: true}},
	{"Процессор", "SHA-256, AES-GCM и решето простых чисел", "≈8–12 с", testPlan{only: testCPU}},
	{"Диск", "O_DIRECT, QD1 и QD16", "≈30–90 с", testPlan{only: testDisk, full: true}},
	{"Сеть", "19 зеркал, скорость и задержка под нагрузкой", "≈2–4 мин", testPlan{only: testNetwork, full: true}},
	{"Публичный IP", "Гео, ASN, DNSBL и доступность сервисов", "≈10–35 с", testPlan{only: testIP, full: true}},
	{"Длительный прогон", "Полный тест и мониторинг CPU и сети", "≈2 ч + прогон", testPlan{full: true, monitor: true}},
}

func chooseTest(ctx context.Context, out io.Writer, display textDisplay) (testPlan, bool, error) {
	// The launcher may come from a pipe. Read the answer from the terminal itself.
	terminal, err := os.Open("/dev/tty")
	if err != nil {
		return testPlan{}, true, nil
	}
	defer terminal.Close()
	if _, err := io.WriteString(out, display.renderMenu()); err != nil {
		return testPlan{}, false, err
	}

	type answer struct {
		line string
		err  error
	}
	reader := bufio.NewReader(terminal)
	for {
		if _, err := fmt.Fprint(out, "\nВыбор [1] > "); err != nil {
			return testPlan{}, false, err
		}
		answers := make(chan answer, 1)
		go func() {
			line, err := reader.ReadString('\n')
			answers <- answer{line, err}
		}()
		select {
		case <-ctx.Done():
			return testPlan{}, false, ctx.Err()
		case input := <-answers:
			if input.err != nil {
				if input.err == io.EOF {
					return testPlan{}, false, nil
				}
				return testPlan{}, false, input.err
			}
			choice := strings.TrimSpace(input.line)
			if choice == "" {
				return testMenu[0].plan, true, nil
			}
			if choice == "0" {
				return testPlan{}, false, nil
			}
			if index, err := strconv.Atoi(choice); err == nil && index >= 1 && index <= len(testMenu) {
				return testMenu[index-1].plan, true, nil
			}
			if _, err := fmt.Fprintf(out, "Введи номер от 0 до %d.\n", len(testMenu)); err != nil {
				return testPlan{}, false, err
			}
		}
	}
}

func (display textDisplay) renderMenu() string {
	width := min(display.width, 78)
	inner := width
	if display.panels {
		inner -= 4
	}
	var lines []reportLine
	appendChoice := func(number int, item menuTest) {
		key := fmt.Sprintf("%d  ", number)
		label := item.label
		inline := item.detail
		if inline != "" && cellWidth(key+label+" · "+inline)+2+cellWidth(item.duration) <= inner {
			label += " · " + inline
			inline = ""
		}
		gap := inner - cellWidth(key+label) - cellWidth(item.duration)
		if gap >= 2 {
			lines = append(lines, reportLine{
				{text: key, tone: ansiAccent}, {text: label},
				{text: strings.Repeat(" ", gap)}, {text: item.duration, tone: ansiMeasure},
			})
		} else {
			for _, row := range wrapCells(key+label, inner) {
				lines = append(lines, reportLine{{text: row}})
			}
			indent := min(3, max(0, inner-1))
			for _, row := range wrapCells(item.duration, inner-indent) {
				lines = append(lines, reportLine{{text: strings.Repeat(" ", indent) + row, tone: ansiMeasure}})
			}
		}
		if inline != "" {
			indent := min(3, max(0, inner-1))
			for _, row := range wrapCells(inline, inner-indent) {
				lines = append(lines, reportLine{{text: strings.Repeat(" ", indent) + row}})
			}
		}
	}
	const title = "Выбери тест"
	const timeTitle = "Ориентир"
	if gap := inner - cellWidth(title) - cellWidth(timeTitle); gap >= 2 {
		lines = append(lines, reportLine{{title, ansiTitle}, {text: strings.Repeat(" ", gap)}, {timeTitle, ansiTitle}})
	} else {
		for _, row := range wrapCells(title, inner) {
			lines = append(lines, reportLine{{text: row, tone: ansiTitle}})
		}
	}
	lines = append(lines, nil)
	for i, item := range testMenu {
		if i == 2 {
			lines = append(lines, nil)
		}
		appendChoice(i+1, item)
	}
	lines = append(lines, nil)
	appendChoice(0, menuTest{label: "Выход", duration: "сразу"})
	var out strings.Builder
	fmt.Fprintln(&out, display.paint("VPS Lens "+version, ansiAccent))
	fmt.Fprintln(&out)
	if display.panels {
		fmt.Fprintln(&out, strings.Join(display.frame(lines, width), "\n"))
	} else {
		for _, line := range lines {
			fmt.Fprintln(&out, display.drawLine(line))
		}
	}
	return out.String()
}
