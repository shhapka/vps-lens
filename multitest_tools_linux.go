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

func checkSysbenchCPU(ctx context.Context, _ catalogOptions, update progressUpdate) (string, error) {
	if err := requireCatalogTools("sysbench"); err != nil {
		return "", err
	}
	update.phase("Нагрузка на один поток")
	return runCatalogCommand(ctx, "", "sysbench", "cpu", "run", "--threads=1")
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
