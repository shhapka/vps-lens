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
	catalog []int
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

type menuItem struct {
	label    string
	detail   string
	duration string
}

type menuTest struct {
	menuItem
	plan testPlan
}

var testMenu = [...]menuTest{
	{menuItem{"Быстрый прогон", "CPU, диск, сеть и IP", "≈30–60 с"}, testPlan{}},
	{menuItem{"Полный прогон", "Нагрузка CPU, диск, все зеркала и IP", "≈3–6 мин"}, testPlan{full: true}},
	{menuItem{"Процессор", "SHA-256, AES-GCM и решето простых чисел", "≈8–12 с"}, testPlan{only: testCPU}},
	{menuItem{"Диск", "O_DIRECT, QD1 и QD16", "≈30–90 с"}, testPlan{only: testDisk, full: true}},
	{menuItem{"Сеть", "19 зеркал, скорость и задержка под нагрузкой", "≈2–4 мин"}, testPlan{only: testNetwork, full: true}},
	{menuItem{"Публичный IP", "Гео, ASN, DNSBL и доступность сервисов", "≈10–35 с/IP"}, testPlan{only: testIP, full: true}},
	{menuItem{"Длительный прогон", "Полный тест и мониторинг CPU и сети", "≈2 ч + прогон"}, testPlan{full: true, monitor: true}},
}

var catalogMenuItem = menuItem{"Каталог MultiTest", "Выбор из 12 отдельных проверок", "по выбору"}

func chooseTest(ctx context.Context, out io.Writer, display textDisplay) (testPlan, bool, error) {
	// The launcher may come from a pipe. Read the answer from the terminal itself.
	terminal, err := os.Open("/dev/tty")
	if err != nil {
		return testPlan{}, true, nil
	}
	defer terminal.Close()

	reader := bufio.NewReader(terminal)
	for {
		if _, err := io.WriteString(out, display.renderMenu()); err != nil {
			return testPlan{}, false, err
		}
		for {
			choice, err := readMenuAnswer(ctx, out, reader, "\nВыбор [1] > ")
			switch err {
			case io.EOF:
				return testPlan{}, false, nil
			case nil:
			default:
				return testPlan{}, false, err
			}
			switch choice {
			case "":
				return testMenu[0].plan, true, nil
			case "0":
				return testPlan{}, false, nil
			case strconv.Itoa(len(testMenu) + 1):
				selected, err := chooseCatalog(ctx, out, reader, display)
				if err == io.EOF {
					return testPlan{}, false, nil
				}
				if err != nil || len(selected) != 0 {
					return testPlan{catalog: selected}, err == nil, err
				}
			default:
				if index, err := strconv.Atoi(choice); err == nil && index >= 1 && index <= len(testMenu) {
					return testMenu[index-1].plan, true, nil
				}
				if _, err := fmt.Fprintf(out, "Введи номер от 0 до %d.\n", len(testMenu)+1); err != nil {
					return testPlan{}, false, err
				}
				continue
			}
			break
		}
	}
}

func readMenuAnswer(ctx context.Context, out io.Writer, reader *bufio.Reader, prompt string) (string, error) {
	if _, err := io.WriteString(out, prompt); err != nil {
		return "", err
	}
	type answer struct {
		line string
		err  error
	}
	answers := make(chan answer, 1)
	go func() {
		line, err := reader.ReadString('\n')
		answers <- answer{line, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case input := <-answers:
		return strings.TrimSpace(input.line), input.err
	}
}

func chooseCatalog(ctx context.Context, out io.Writer, reader *bufio.Reader, display textDisplay) ([]int, error) {
	if _, err := io.WriteString(out, display.renderCatalogMenu()); err != nil {
		return nil, err
	}
	for {
		choice, err := readMenuAnswer(ctx, out, reader, "\nНомера или диапазоны · Enter — все · 0 — назад > ")
		if err != nil || choice == "0" {
			return nil, err
		}
		selected, err := selectCatalogTests(choice)
		if err == nil {
			return selected, nil
		}
		if _, err := fmt.Fprintln(out, err); err != nil {
			return nil, err
		}
	}
}

func (display textDisplay) renderMenu() string {
	items := make([]menuItem, 0, len(testMenu)+1)
	for _, test := range testMenu {
		items = append(items, test.menuItem)
	}
	items = append(items, catalogMenuItem)
	return display.renderOptions("Выбери тест", items, 2, "Выход")
}

func (display textDisplay) renderCatalogMenu() string {
	items := make([]menuItem, 0, len(testCatalog))
	for _, test := range testCatalog {
		items = append(items, test.menuItem)
	}
	return display.renderOptions("Каталог MultiTest", items, -1, "Назад")
}

func (display textDisplay) renderOptions(title string, items []menuItem, gapBefore int, back string) string {
	width := min(display.width, 94)
	inner := display.contentWidth(width)
	var lines []reportLine
	digits := 1
	if len(items) >= 10 {
		digits = 2
	}
	appendChoice := func(number int, item menuItem) {
		key := fmt.Sprintf("%*d  ", digits, number)
		label := item.label
		inline := item.detail
		detail := ""
		if inline != "" && cellWidth(key+label+" · "+inline)+2+cellWidth(item.duration) <= inner {
			detail = " · " + inline
			inline = ""
		}
		gap := inner - cellWidth(key+label+detail) - cellWidth(item.duration)
		if gap >= 2 {
			lines = append(lines, reportLine{
				{text: key, tone: ansiAccent}, {text: label, tone: ansiTitle}, {text: detail, tone: ansiTrack},
				{text: strings.Repeat(" ", gap)}, {text: item.duration, tone: ansiMeasure},
			})
		} else {
			for _, row := range wrapCells(key+label, inner) {
				lines = append(lines, reportLine{{text: row, tone: ansiTitle}})
			}
			indent := min(3, max(0, inner-1))
			for _, row := range wrapCells(item.duration, inner-indent) {
				lines = append(lines, reportLine{{text: strings.Repeat(" ", indent) + row, tone: ansiMeasure}})
			}
		}
		if inline != "" {
			indent := min(3, max(0, inner-1))
			for _, row := range wrapCells(inline, inner-indent) {
				lines = append(lines, reportLine{{text: strings.Repeat(" ", indent) + row, tone: ansiTrack}})
			}
		}
	}
	for i, item := range items {
		if i == gapBefore || (gapBefore >= 0 && i == len(items)-1) {
			lines = append(lines, nil)
		}
		appendChoice(i+1, item)
	}
	lines = append(lines, nil)
	appendChoice(0, menuItem{label: back, duration: "сразу"})
	var out strings.Builder
	menuDisplay := display
	menuDisplay.width = width
	out.WriteByte('\n')
	out.WriteString(menuDisplay.heading("VPS Lens "+version, ""))
	fmt.Fprintln(&out, strings.Join(display.panel(reportSpan{title, ansiTitle}, reportSpan{"Время прогона", ansiTrack}, lines, width), "\n"))
	return out.String()
}
