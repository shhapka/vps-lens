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
	only testChoice
	full bool
}

func (plan testPlan) includes(test testChoice) bool {
	return plan.only == testAll || plan.only == test
}

func (plan testPlan) count() int {
	if plan.only == testAll {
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
	{"Быстрый прогон", "Все четыре проверки", "≈3–12 с", testPlan{}},
	{"Полный прогон", "Расширенные диск, сеть и IP", "≈10–45 с", testPlan{full: true}},
	{"Процессор", "SHA-256 и CPU steal", "≈1–3 с", testPlan{only: testCPU}},
	{"Диск", "Последовательный и случайный доступ", "≈2–12 с", testPlan{only: testDisk, full: true}},
	{"Сеть", "Локации и отдача", "≈6–35 с", testPlan{only: testNetwork, full: true}},
	{"Публичный IP", "IPv4, IPv6 и ASN", "≈1–8 с", testPlan{only: testIP, full: true}},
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
			for _, row := range wrapCells(key+label+" · "+item.duration, inner) {
				lines = append(lines, reportLine{{text: row}})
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
