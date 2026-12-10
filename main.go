package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	testedlong "github.com/shhapka/vps-lens/internal/tested/long"
	"github.com/shhapka/vps-lens/internal/tested/netbench"
	"github.com/shhapka/vps-lens/internal/tested/sysinfo"
)

const version = "0.4.4"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("vps-lens", flag.ContinueOnError)
	flags.SetOutput(errOut)
	diskDir := flags.String("disk-dir", "", "каталог для временного файла теста диска")
	networkURL := flags.String("network-url", "", "заменить стандартную загрузку замером через указанный HTTP(S)-адрес")
	ipURL := flags.String("ip-url", "", "HTTP(S)-адрес для одной проверки IP. По умолчанию проверяются IPv4 и IPv6")
	full := flags.Bool("full", false, "полная проверка с расширенными тестами диска, сети и IP")
	monitor := flags.Bool("long", false, "полный прогон и длительный мониторинг CPU и сети")
	duration := flags.Duration("duration", 2*time.Hour, "продолжительность мониторинга в режиме --long")
	dpi := flags.Bool("dpi", false, "выполнить проверку фильтрации при IP-проверке")
	noDPI := flags.Bool("no-dpi", false, "отключить автоматическую проверку фильтрации для российского IP")
	catalogSelection := flags.String("tests", "", "запустить проверки из каталога MultiTest · номера, ID, диапазоны либо all")
	yabsGeekbench := flags.Bool("yabs-geekbench", false, "запустить установленный Geekbench 6 и отправить баллы в Geekbench Browser")
	sshPort := flags.Int("ssh-port", 0, "порт SSH для проверки из России · 0 определяет порт автоматически")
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
	if (*dpi && *noDPI) || *duration <= 0 {
		fmt.Fprintln(errOut, "Укажи положительную длительность и один режим проверки DPI.")
		return 2
	}
	if *sshPort < 0 || *sshPort > 65535 {
		fmt.Fprintln(errOut, "--ssh-port — укажи порт от 1 до 65535 или 0 для автоопределения.")
		return 2
	}
	plan := testPlan{full: *full || *monitor, monitor: *monitor}
	display := reportDisplay(out)
	if *catalogSelection != "" {
		if *full || *monitor || *networkURL != "" || *ipURL != "" || *dpi || *noDPI {
			fmt.Fprintln(errOut, "--tests выбирает отдельный прогон каталога MultiTest.")
			return 2
		}
		var err error
		plan.catalog, err = selectCatalogTests(*catalogSelection)
		if err != nil {
			fmt.Fprintln(errOut, err)
			return 2
		}
	}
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
	if len(plan.catalog) != 0 {
		options := catalogOptions{diskDir: *diskDir, sshPort: *sshPort, yabsGeekbench: *yabsGeekbench}
		if err := runCatalog(ctx, plan.catalog, options, display, *jsonOutput, out); err != nil {
			if !errors.Is(err, errCatalogIncomplete) {
				fmt.Fprintln(errOut, err)
			}
			return 1
		}
		return 0
	}
	if *yabsGeekbench || *sshPort != 0 {
		fmt.Fprintln(errOut, "--yabs-geekbench и --ssh-port применяются вместе с --tests.")
		return 2
	}

	var networkTarget *url.URL
	var err error
	if *networkURL != "" {
		networkTarget, err = endpoint(*networkURL)
		if err != nil {
			fmt.Fprintln(errOut, "--network-url —", err)
			return 2
		}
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
		SchemaVersion:      1,
		Version:            version,
		StartedAt:          time.Now().UTC(),
		BenchmarkReference: benchmarkReference,
		plan:               plan,
	}
	if plan.monitor {
		result.Profile = "long"
	} else if plan.full {
		result.Profile = "full"
	}
	var live *liveReport
	if display.terminal && !*jsonOutput {
		live = startLiveReport(result, display, out)
	}
	result.System = sysinfo.Collect(ctx)
	if live != nil {
		live.showCard(referenceSystemCard(result.System))
	}
	if plan.includes(testCPU) {
		result.CPU = checkBenchmarkCPU(ctx, plan.full, result.System, live.start("Процессор"))
		live.show(result, testCPU)
	}
	if plan.includes(testDisk) {
		result.Disk = checkBenchmarkDisk(ctx, *diskDir, plan.full, result.System.RAMBytes, live.start("Диск"))
		live.show(result, testDisk)
	}
	if plan.includes(testNetwork) {
		update := live.start("Сеть")
		if networkTarget == nil {
			result.Network = checkBenchmarkNetwork(ctx, plan.full, update)
		} else if plan.full {
			result.Network = checkFullNetwork(ctx, networkTarget, regionalMirrors, &uploadEndpoint, update)
		} else {
			update.phase("Загрузка · " + networkTarget.Hostname())
			result.Network = checkNetwork(ctx, networkTarget)
		}
		live.show(result, testNetwork)
	}
	if plan.includes(testIP) {
		update := live.start("Публичный IP")
		if ipTarget != nil {
			update.phase(ipTarget.Hostname())
			result.IP = checkIP(ctx, ipTarget)
		} else {
			mode := "auto"
			if *dpi {
				mode = "on"
			} else if *noDPI {
				mode = "off"
			}
			result.IP = checkBenchmarkIP(ctx, plan.full, mode, update)
		}
		if plan.full && (result.IP.Error == "" || len(result.IP.Addresses) > 0) {
			update.phase("PTR, префиксы и ASN")
			enrichIP(ctx, &result.IP, net.DefaultResolver)
		}
		live.show(result, testIP)
	}
	if plan.monitor {
		if ctx.Err() == nil {
			update := live.start("Мониторинг")
			update.phase("До " + duration.String())
			result.Monitoring = testedlong.Run(ctx, testedlong.Options{
				Duration: *duration, Targets: netbench.LongTargets(result.Network.Benchmark), Progress: update.phase,
			})
		}
		if ctx.Err() != nil {
			result.MonitoringError = errorMessage(ctx.Err())
		}
		if live != nil {
			live.showCard(referenceMonitorCard(result))
		}
	}
	if plan.full && plan.only == testAll {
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
