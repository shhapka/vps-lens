package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/shhapka/vps-lens/internal/tested/cpubench"
	"github.com/shhapka/vps-lens/internal/tested/disk"
	"github.com/shhapka/vps-lens/internal/tested/netbench"
	testedreport "github.com/shhapka/vps-lens/internal/tested/report"
	"github.com/shhapka/vps-lens/internal/tested/sysinfo"
)

type catalogBenchmark struct {
	cpu  *cpubench.Options
	disk disk.Options
	net  netbench.SuiteOptions
}

func checkCatalogYABS(ctx context.Context, options catalogOptions, update progressUpdate) (string, error) {
	plan := catalogBenchmark{
		cpu: &cpubench.Options{SingleDur: time.Second, MultiDur: 1500 * time.Millisecond},
		disk: disk.Options{
			Profile: disk.MixedProfile, TargetBytes: 512 << 20,
			WriteCap: 20 * time.Second, PhaseDur: 3 * time.Second,
		},
		net: catalogBenchmarkNetwork("waw-orange", "ams-retn", "lon-ukservers", "nyc-clouvider", "sin-simba"),
	}
	output, err := runCatalogBenchmark(ctx, options.diskDir, update, plan, options.view)
	if !options.yabsGeekbench || ctx.Err() != nil {
		return output, err
	}
	if missing := requireCatalogTools("geekbench6"); missing != nil {
		return output, combineCatalogErrors(err, errors.New("Geekbench 6 · команда geekbench6 не найдена в PATH"))
	}
	update.phase("Geekbench 6 · отправка баллов включена")
	geekbench, geekErr := runCatalogCommand(ctx, "", "geekbench6", "--upload")
	if options.view != nil && geekbench != "" {
		options.view.body = "Geekbench 6\n" + cleanCatalogOutput(geekbench)
	}
	if geekErr != nil {
		geekErr = fmt.Errorf("Geekbench 6 · %w", geekErr)
	}
	return output + "\nGeekbench 6\n" + geekbench, combineCatalogErrors(err, geekErr)
}

func checkCatalogBench(ctx context.Context, options catalogOptions, update progressUpdate) (string, error) {
	plan := catalogBenchmark{
		disk: disk.Options{
			Profile: disk.SequentialWriteProfile, TargetBytes: 256 << 20, WriteCap: 12 * time.Second,
		},
		net: catalogBenchmarkNetwork("cf-anycast", "fra-fdc", "lon-ukservers", "ash-hetzner", "sin-simba"),
	}
	return runCatalogBenchmark(ctx, options.diskDir, update, plan, options.view)
}

func catalogBenchmarkNetwork(ids ...string) netbench.SuiteOptions {
	targets := make([]netbench.Target, 0, len(ids))
	for _, target := range netbench.Mirrors {
		if slices.Contains(ids, target.ID) {
			targets = append(targets, target)
		}
	}
	return netbench.SuiteOptions{
		Full: true, Targets: targets,
		Speed: &netbench.SpeedOptions{
			Streams: 4, Duration: 4 * time.Second, Warmup: 750 * time.Millisecond,
			MaxBytes: 256 << 20, Probe: true,
		},
	}
}

func runCatalogBenchmark(ctx context.Context, diskDir string, update progressUpdate, plan catalogBenchmark, view *reportCard) (string, error) {
	var output strings.Builder
	fmt.Fprintln(&output, "Методика замеров VPS Lens")
	update.phase("Параметры VPS")
	host := sysinfo.Collect(ctx)
	writeCatalogBenchmarkTables(&output, testedreport.Report{System: host}, view)
	var failures []string
	if plan.cpu != nil && ctx.Err() == nil {
		options := *plan.cpu
		options.Progress = func(stage string) { update.phase("CPU · " + stage) }
		cpu := cpubench.RunSuite(ctx, options)
		writeCatalogBenchmarkTables(&output, testedreport.Report{CPU: cpu}, view)
		if cpu.ScoreSingle > 0 {
			view.addMetrics(reportField{"CPU · 1 поток", fmt.Sprintf("%.0f баллов", cpu.ScoreSingle)})
		}
		if cpu.ScoreSingle <= 0 {
			failures = append(failures, "нет замера CPU")
		}
	}
	if ctx.Err() == nil {
		plan.disk.Progress = func(stage string) { update.phase("Диск · " + stage) }
		result := measureCatalogDisk(ctx, diskDir, plan.disk)
		if err := writeCatalogDisk(&output, result, plan.disk.Profile, view); err != nil {
			failures = append(failures, err.Error())
		}
	}
	if ctx.Err() == nil {
		plan.net.Progress = func(stage string) { update.phase("Сеть · " + stage) }
		network := netbench.Suite(ctx, plan.net)
		fmt.Fprintln(&output, "\nСкорость сети · публичные зеркала по HTTP(S)")
		writeCatalogBenchmarkTables(&output, testedreport.Report{Net: network}, view)
		if network.BestDL > 0 {
			view.addMetrics(reportField{"Лучшая загрузка", fmt.Sprintf("%.1f Мбит/с", network.BestDL)})
		}
		if network.BestUL > 0 {
			view.addMetrics(reportField{"Лучшая отдача", fmt.Sprintf("%.1f Мбит/с", network.BestUL)})
		}
		if !slices.ContainsFunc(network.Speeds, func(speed netbench.Speed) bool {
			return speed.Dir == "download" && speed.Error == "" && speed.Mbps > 0
		}) {
			failures = append(failures, "ни одно зеркало не завершило загрузку")
		}
	}
	if ctx.Err() != nil {
		return output.String(), ctx.Err()
	}
	if len(failures) > 0 {
		return output.String(), errors.New(strings.Join(failures, " · "))
	}
	return output.String(), nil
}

func writeCatalogBenchmarkTables(output *strings.Builder, report testedreport.Report, view *reportCard) {
	tables := report.Tables()
	view.addBenchmarks(tables...)
	for _, table := range tables {
		table.Title = benchmarkTableTitle(table.Title)
		table.Text(output)
	}
}

func measureCatalogDisk(ctx context.Context, directory string, options disk.Options) *disk.Result {
	parent, _ := disk.PickDir(directory)
	private, err := os.MkdirTemp(parent, ".vps-lens-")
	if err != nil {
		return &disk.Result{Dir: parent, Error: errorMessage(err)}
	}
	options.Dir = private
	result := disk.Run(ctx, options)
	result.Dir = parent
	if err := os.Remove(private); err != nil && result.Error == "" {
		result.Error = "удаление каталога замера · " + errorMessage(err)
	}
	return result
}

func writeCatalogDisk(output *strings.Builder, result *disk.Result, profile disk.Profile, view *reportCard) error {
	context := "Диск · " + result.Dir
	if result.Mode != "" {
		context += " · " + result.Mode
	}
	if result.FileBytes > 0 {
		context += fmt.Sprintf(" · файл %d МиБ", result.FileBytes>>20)
	}
	fmt.Fprintln(output, "\n"+context)
	table := reportTable{
		title: "Диск", headers: []string{"Замер", "МБ/с", "IOPS", "p95, мкс"},
		right: map[int]bool{1: true, 2: true, 3: true},
		note:  strings.Join(append([]string{context}, result.Warnings...), " · "),
	}
	for _, warning := range result.Warnings {
		fmt.Fprintln(output, "  "+warning)
	}
	if result.Error != "" {
		fmt.Fprintln(output, "  "+result.Error)
		table.addRow(reportSpan{result.Error, ansiError})
		view.addTable(table)
		return fmt.Errorf("диск · %s", result.Error)
	}
	if profile == disk.MixedProfile {
		fmt.Fprintln(output, "  Смешанная случайная нагрузка · 8 потоков чтения и 8 записи")
		table.title = "Случайное чтение и запись · 8 + 8 потоков"
		completed := 0
		for _, phase := range result.Mixed {
			fmt.Fprintf(output, "  %d КиБ · чтение %s · запись %s\n",
				phase.Read.Block>>10, catalogIOSpeed(phase.Read), catalogIOSpeed(phase.Write))
			addCatalogIORow(&table, fmt.Sprintf("%d КиБ · чтение", phase.Read.Block>>10), phase.Read)
			addCatalogIORow(&table, fmt.Sprintf("%d КиБ · запись", phase.Write.Block>>10), phase.Write)
			if phase.Read.Error == "" && phase.Write.Error == "" && phase.Read.Ops > 0 && phase.Write.Ops > 0 {
				completed++
			}
		}
		view.addTable(table)
		if completed < 4 {
			return fmt.Errorf("диск · завершено %d из 4 смешанных замеров", completed)
		}
		return nil
	}
	fmt.Fprintln(output, "  Последовательная запись с синхронизацией")
	table.title = "Последовательная запись с синхронизацией"
	var total float64
	successes := 0
	for index, phase := range result.WriteRuns {
		fmt.Fprintf(output, "  %d · %s\n", index+1, catalogIOSpeed(phase))
		addCatalogIORow(&table, fmt.Sprintf("Прогон %d", index+1), phase)
		if phase.Error == "" && phase.Ops > 0 {
			successes++
			total += phase.MBps
		}
	}
	if successes > 0 {
		fmt.Fprintf(output, "  Средняя скорость · %.1f МБ/с · %d из 3 замеров\n", total/float64(successes), successes)
		view.addMetrics(reportField{"Средняя запись", fmt.Sprintf("%.1f МБ/с", total/float64(successes))})
	}
	view.addTable(table)
	if successes < 3 {
		return fmt.Errorf("диск · завершено %d из 3 замеров записи", successes)
	}
	return nil
}

func addCatalogIORow(table *reportTable, label string, phase *disk.Phase) {
	if phase.Error != "" || phase.Ops == 0 {
		table.addRow(reportSpan{text: label}, reportSpan{catalogIOSpeed(phase), ansiPartial})
		return
	}
	table.addPlainRow(label, fmt.Sprintf("%.1f", phase.MBps), fmt.Sprintf("%.0f", phase.IOPS), fmt.Sprintf("%.0f", phase.LatP95))
}

func catalogIOSpeed(phase *disk.Phase) string {
	if phase.Error != "" {
		return "нет замера · " + phase.Error
	}
	if phase.Ops == 0 {
		return "нет замера"
	}
	return fmt.Sprintf("%.1f МБ/с · %.0f IOPS · p95 %.0f мкс", phase.MBps, phase.IOPS, phase.LatP95)
}

func combineCatalogErrors(first, second error) error {
	if first == nil {
		return second
	}
	if second == nil {
		return first
	}
	return fmt.Errorf("%s · %w", first, second)
}
