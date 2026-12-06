package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"
)

type missingCatalogTools []string

func (missing missingCatalogTools) Error() string {
	return "нужны установленные утилиты · " + strings.Join(missing, ", ")
}

func requireCatalogTools(names ...string) error {
	var missing missingCatalogTools
	for _, name := range names {
		if _, err := exec.LookPath(name); err != nil {
			missing = append(missing, name)
		}
	}
	if len(missing) != 0 {
		return missing
	}
	return nil
}

func checkSysbenchCPU(ctx context.Context, options catalogOptions, update progressUpdate) (string, error) {
	if err := requireCatalogTools("sysbench"); err != nil {
		return "", err
	}
	update.phase("Нагрузка на один поток")
	output, err := runCatalogCommand(ctx, "", "sysbench", "cpu", "run", "--threads=1")
	if options.view != nil && err == nil {
		presentSysbench(options.view, output)
	}
	return output, err
}

func presentSysbench(card *reportCard, output string) {
	latency := reportTable{title: "Задержка операций", headers: []string{"Показатель", "мс"}, right: map[int]bool{1: true}}
	fairness := reportTable{title: "Распределение нагрузки", headers: []string{"Показатель", "Среднее / СКО"}}
	keys := map[string]string{
		"min": "Минимум", "avg": "Средняя", "max": "Максимум", "95th percentile": "p95", "sum": "Сумма",
	}
	var section string
	for _, line := range strings.Split(cleanCatalogOutput(output), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch key {
		case "events per second":
			card.addMetrics(reportField{"Событий в секунду", value})
		case "total number of events":
			card.addMetrics(reportField{"Всего событий", value})
		case "total time":
			if seconds, ok := strings.CutSuffix(value, "s"); ok {
				value = seconds + " с"
			}
			card.addMetrics(reportField{"Время нагрузки", value})
		case "Prime numbers limit":
			card.rows = append(card.rows, reportField{"Предел поиска простых", value})
		case "Number of threads":
			card.rows = append(card.rows, reportField{"Потоки", value})
		case "Latency (ms)", "Threads fairness":
			section = key
		default:
			if label, exists := keys[key]; exists && section == "Latency (ms)" {
				latency.addPlainRow(label, value)
			}
			if section == "Threads fairness" && value != "" {
				switch key {
				case "events (avg/stddev)":
					key = "События"
				case "execution time (avg/stddev)":
					key = "Время выполнения"
				}
				fairness.addPlainRow(key, value)
			}
		}
	}
	card.addTable(latency)
	card.addTable(fairness)
}

type catalogOutput struct {
	buffer    bytes.Buffer
	truncated bool
}

func (buffer *catalogOutput) Write(data []byte) (int, error) {
	const maxOutput = 512 << 10
	remaining := maxOutput - buffer.buffer.Len()
	if len(data) > remaining {
		buffer.truncated = true
	}
	_, _ = buffer.buffer.Write(data[:min(len(data), remaining)])
	return len(data), nil
}

func runCatalogCommand(ctx context.Context, dir, program string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TERM=xterm", "NO_COLOR=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 2 * time.Second
	var buffer catalogOutput
	cmd.Stdout, cmd.Stderr = &buffer, &buffer
	err := cmd.Run()
	output := buffer.buffer.String()
	if buffer.truncated {
		output += "\nВывод теста сокращён.\n"
	}
	if err != nil && ctx.Err() != nil {
		return output, ctx.Err()
	}
	return output, err
}

var catalogTerminalEscape = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[@-_])`)

func cleanCatalogOutput(text string) string {
	text = catalogTerminalEscape.ReplaceAllString(text, "")
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", "    ").Replace(text)
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, text))
}
