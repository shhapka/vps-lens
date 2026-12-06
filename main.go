package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const version = "0.2.2"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("vps-lens", flag.ContinueOnError)
	flags.SetOutput(errOut)
	diskDir := flags.String("disk-dir", ".", "каталог для временного файла теста диска")
	networkURL := flags.String("network-url", defaultNetworkURL, "HTTP(S)-адрес для загрузки 8 МиБ")
	ipURL := flags.String("ip-url", "", "HTTP(S)-адрес для одной проверки IP. По умолчанию проверяются IPv4 и IPv6")
	full := flags.Bool("full", false, "полная проверка с расширенными тестами диска, сети и IP")
	jsonOutput := flags.Bool("json", false, "вывести отчёт в JSON")
	showVersion := flags.Bool("version", false, "показать версию")
	flags.Usage = func() {
		fmt.Fprintln(errOut, "VPS Lens — проверка одного Linux VPS")
		fmt.Fprintln(errOut, "Запуск: vps-lens [параметры]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(errOut, "VPS Lens не принимает позиционные аргументы. Справка — vps-lens --help")
		return 2
	}
	if *showVersion {
		fmt.Fprintln(out, "VPS Lens", version)
		return 0
	}
	plan := testPlan{full: *full}
	display := reportDisplay(out)
	if len(args) == 0 && display.terminal {
		var proceed bool
		var err error
		plan, proceed, err = chooseTest(ctx, out, display)
		if err != nil {
			fmt.Fprintln(errOut, "Выбор теста —", errorMessage(err))
			return 1
		}
		if !proceed {
			return 0
		}
	}

	networkTarget, err := endpoint(*networkURL)
	if err != nil {
		fmt.Fprintln(errOut, "--network-url —", err)
		return 2
	}
	var ipTarget *url.URL
	if *ipURL != "" {
		ipTarget, err = endpoint(*ipURL)
		if err != nil {
			fmt.Fprintln(errOut, "--ip-url —", err)
			return 2
		}
	}

	result := report{
		SchemaVersion: 1,
		Version:       version,
		StartedAt:     time.Now().UTC(),
		plan:          plan,
	}
	if plan.full {
		result.Profile = "full"
	}
	var live *liveReport
	if display.terminal && !*jsonOutput {
		live = startLiveReport(result, display, out)
	}
	if plan.includes(testCPU) {
		result.CPU = checkCPU(ctx, live.start("Процессор"))
		live.show(result, testCPU)
	}
	if plan.includes(testDisk) {
		result.Disk = checkDisk(ctx, *diskDir, plan.full, live.start("Диск"))
		live.show(result, testDisk)
	}
	if plan.includes(testNetwork) {
		update := live.start("Сеть")
		if plan.full {
			result.Network = checkFullNetwork(ctx, networkTarget, regionalMirrors, &uploadEndpoint, update)
		} else {
			update.phase("Загрузка · " + networkTarget.Hostname())
			result.Network = checkNetwork(ctx, networkTarget)
		}
		live.show(result, testNetwork)
	}
	if plan.includes(testIP) {
		update := live.start("Публичный IP")
		phase := "IPv4 и IPv6"
		if ipTarget != nil {
			phase = ipTarget.Hostname()
		}
		update.phase(phase)
		result.IP = checkIP(ctx, ipTarget)
		if plan.full && result.IP.Error == "" {
			update.phase("PTR, префиксы и ASN")
			enrichIP(ctx, &result.IP, net.DefaultResolver)
		}
		live.show(result, testIP)
	}
	if result.Profile == "full" && plan.only == testAll {
		result.Verdict = buildVerdict(result)
	}
	if *jsonOutput {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		err = encoder.Encode(result)
	} else if live != nil {
		err = live.finish(result)
	} else {
		_, err = io.WriteString(out, result.text(display))
	}
	if err != nil {
		fmt.Fprintln(errOut, "Не удалось вывести отчёт —", err)
		return 1
	}
	if result.completedChecks() != plan.count() {
		return 1
	}
	return 0
}

func endpoint(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("укажите полный HTTP(S)-адрес")
	}
	if parsed.User != nil {
		return nil, fmt.Errorf("адрес должен быть без имени пользователя и пароля")
	}
	return parsed, nil
}
