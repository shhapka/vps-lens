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

var testMenu = [...]struct {
	label string
	plan  testPlan
}{
	{"Быстрый прогон · все четыре проверки", testPlan{}},
	{"Полный прогон · расширенные диск, сеть и IP", testPlan{full: true}},
	{"Процессор", testPlan{only: testCPU}},
	{"Диск · последовательный и случайный доступ", testPlan{only: testDisk, full: true}},
	{"Сеть · локации и отдача", testPlan{only: testNetwork, full: true}},
	{"Публичный IP · IPv4, IPv6 и ASN", testPlan{only: testIP, full: true}},
}

func chooseTest(ctx context.Context, out io.Writer) (testPlan, bool, error) {
	// The launcher may come from a pipe. Read the answer from the terminal itself.
	terminal, err := os.Open("/dev/tty")
	if err != nil {
		return testPlan{}, true, nil
	}
	defer terminal.Close()
	if _, err := fmt.Fprintf(out, "VPS Lens %s\n\nВыбери тест\n", version); err != nil {
		return testPlan{}, false, err
	}
	for i, item := range testMenu {
		if _, err := fmt.Fprintf(out, "  %d  %s\n", i+1, item.label); err != nil {
			return testPlan{}, false, err
		}
	}
	if _, err := fmt.Fprintln(out, "  0  Выход"); err != nil {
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
