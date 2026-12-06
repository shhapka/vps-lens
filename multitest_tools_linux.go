package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"
)

type catalogScript struct {
	url, sha256 string
	requires    []string
	args        []string
	usesDisk    bool
	prepare     func(context.Context, string, catalogOptions) ([]string, error)
}

const (
	censorcheckURL  = "https://raw.githubusercontent.com/vernette/censorcheck/b8a14ded7d46d65f55d1c62f6d2ee9c869290d9e/censorcheck.sh"
	censorcheckHash = "ee5f705ca900e74496bcde03fa21ca03a05a8641ef2bc8b167c48010f55f4b47"
)

var (
	ipRegionTool = catalogScript{
		url:      "https://raw.githubusercontent.com/Davoyan/ipregion/e2c6c83bdc90010d13bc5f9c747e3b77fa660791/ipregion.sh",
		sha256:   "17eb73e776f7ab292e30f12223a78c8f25a0ed6808e8204434d122f06e4b4b0e",
		requires: []string{"curl", "jq", "column"},
	}
	geoBlockTool = catalogScript{
		url: censorcheckURL, sha256: censorcheckHash,
		requires: []string{"curl", "dig", "jq", "column", "openssl"},
		args:     []string{"--mode", "geoblock"},
	}
	dpiTool = catalogScript{
		url: censorcheckURL, sha256: censorcheckHash,
		requires: []string{"curl", "dig", "jq", "column", "openssl"},
		args:     []string{"--mode", "dpi"},
	}
	yabsTool = catalogScript{
		url:      "https://raw.githubusercontent.com/masonr/yet-another-bench-script/77af031702958e401040332b42da9068836e998e/yabs.sh",
		sha256:   "dd6414ad37460cb6c872a15c79e09dd52cf7fc7f417f664dfba6473b775debf1",
		requires: []string{"curl", "fio", "iperf3"},
		args:     []string{"-4"},
		usesDisk: true,
		prepare:  prepareYABS,
	}
	ipQualityTool = catalogScript{
		url:      "https://raw.githubusercontent.com/xykt/IPQuality/625a7750e34ab10f5f70c9f806e654f6d066ad9a/ip.sh",
		sha256:   "5dd9e105cbf39bcbcf4143339ae9c2a6335a123690135097847e8b39b9c2a8ea",
		requires: []string{"curl", "jq", "bc", "nc", "dig"},
		args:     []string{"-E", "-n"},
		prepare:  prepareIPQuality,
	}
	benchTool = catalogScript{
		url:      "https://raw.githubusercontent.com/teddysun/across/fdb40962837b2e24bc94b87c2b1786ad2308489a/bench.sh",
		sha256:   "fbc7d7ec27f59939ba798f456ed3d31931c6d3d4604a63e6d563b19a4974ae04",
		requires: []string{"curl", "free", "ping", "speedtest"},
		usesDisk: true,
		prepare:  prepareBench,
	}
)

func upstreamCheck(tool catalogScript) catalogCheck {
	return func(ctx context.Context, options catalogOptions, update progressUpdate) (string, error) {
		if err := requireCatalogTools("bash"); err != nil {
			return "", err
		}
		if err := requireCatalogTools(tool.requires...); err != nil {
			return "", err
		}
		base := ""
		if tool.usesDisk && options.diskDir != "" {
			var err error
			base, err = filepath.Abs(options.diskDir)
			if err != nil {
				return "", err
			}
		}
		dir, err := os.MkdirTemp(base, "vps-lens-test-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(dir)

		args := append([]string{"--", filepath.Join(dir, "check.sh")}, tool.args...)
		if tool.prepare != nil {
			extra, err := tool.prepare(ctx, dir, options)
			if err != nil {
				return "", err
			}
			args = append(args, extra...)
		}
		update.phase("Загрузка утилиты и проверка SHA-256")
		if err := saveVerifiedCatalogScript(ctx, tool, args[1]); err != nil {
			return "", err
		}
		update.phase("Утилита выполняет замер")
		return runCatalogCommand(ctx, dir, "bash", args...)
	}
}

func prepareYABS(_ context.Context, _ string, options catalogOptions) ([]string, error) {
	if options.yabsGeekbench {
		return nil, nil
	}
	return []string{"-g"}, nil
}

func prepareIPQuality(ctx context.Context, _ string, _ catalogOptions) ([]string, error) {
	if checkIPFamily(ctx, &ipv4Endpoint, "IPv4").Address == "" && checkIPFamily(ctx, &ipv6Endpoint, "IPv6").Address != "" {
		return []string{"-6"}, nil
	}
	return []string{"-4"}, nil
}

func prepareBench(ctx context.Context, dir string, _ catalogOptions) ([]string, error) {
	speedtest, err := exec.LookPath("speedtest")
	if err != nil {
		return nil, missingCatalogTools{"speedtest"}
	}
	versionCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	output, err := runCatalogCommand(versionCtx, dir, speedtest, "--version")
	if err != nil || !strings.Contains(output, "Speedtest by Ookla") {
		return nil, errors.New("для bench.sh нужна официальная утилита speedtest от Ookla")
	}
	// bench.sh uses this path if present and can run with the locally installed binary.
	binDir := filepath.Join(dir, "speedtest-cli")
	if err := os.Mkdir(binDir, 0700); err != nil {
		return nil, err
	}
	return nil, os.Symlink(speedtest, filepath.Join(binDir, "speedtest"))
}

func saveVerifiedCatalogScript(ctx context.Context, tool catalogScript, path string) error {
	if !strings.HasPrefix(tool.url, "https://") {
		return errors.New("для утилиты нужен HTTPS-адрес")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, tool.url, nil)
	if err != nil {
		return err
	}
	client := http.Client{Timeout: 25 * time.Second, CheckRedirect: func(request *http.Request, previous []*http.Request) error {
		if request.URL.Scheme != "https" || len(previous) >= 5 {
			return fmt.Errorf("не удалось перейти к источнику утилиты")
		}
		return nil
	}}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("источник утилиты вернул HTTP %d", response.StatusCode)
	}
	const maxScriptSize = 4 << 20
	script, err := io.ReadAll(io.LimitReader(response.Body, maxScriptSize+1))
	if err != nil {
		return err
	}
	if len(script) > maxScriptSize {
		return errors.New("файл утилиты превышает допустимый размер")
	}
	if fmt.Sprintf("%x", sha256.Sum256(script)) != tool.sha256 {
		return errors.New("контрольная сумма скачанной утилиты не совпала")
	}
	return os.WriteFile(path, script, 0600)
}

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
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TERM=xterm", "NO_COLOR=1", "BASH_ENV=/dev/null")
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
