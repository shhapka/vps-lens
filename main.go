package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const version = "0.1.2"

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
		CPU:           checkCPU(ctx),
		Disk:          checkDisk(ctx, *diskDir),
		Network:       checkNetwork(ctx, networkTarget),
		IP:            checkIP(ctx, ipTarget),
	}
	if *jsonOutput {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		err = encoder.Encode(result)
	} else {
		_, err = io.WriteString(out, result.text(reportDisplay(out)))
	}
	if err != nil {
		fmt.Fprintln(errOut, "Не удалось вывести отчёт —", err)
		return 1
	}
	if result.completedChecks() != 4 {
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
