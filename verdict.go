package main

import (
	"fmt"
	"math"
	"strings"

	testedreport "github.com/shhapka/vps-lens/internal/tested/report"
)

type grade string

const (
	gradeA grade = "A"
	gradeB grade = "B"
	gradeC grade = "C"
	gradeD grade = "D"
)

var gradeOrder = [...]grade{gradeA, gradeB, gradeC, gradeD}

type runVerdict struct {
	Scale    string           `json:"scale"`
	Overall  grade            `json:"overall,omitempty"`
	Formula  string           `json:"overall_formula,omitempty"`
	Limiting []string         `json:"limiting_sections,omitempty"`
	Sections []sectionVerdict `json:"sections"`
}

type sectionVerdict struct {
	Name     string           `json:"name"`
	Grade    grade            `json:"grade,omitempty"`
	Checks   []verdictMeasure `json:"checks"`
	Limiting []string         `json:"limiting_checks,omitempty"`
}

type verdictMeasure struct {
	Name     string `json:"name"`
	Value    string `json:"measurement"`
	Grade    grade  `json:"grade,omitempty"`
	Reason   string `json:"reason,omitempty"`
	optional bool
}

type gradeScale struct {
	unit        string
	digits      int
	thresholds  [3]float64
	lowerBetter bool
}

var (
	cpuSpeedScale  = gradeScale{"МиБ/с", 1, [3]float64{1800, 1000, 450}, false}
	cpuStealScale  = gradeScale{"%", 2, [3]float64{2, 5, 10}, true}
	diskSpeedScale = gradeScale{"МиБ/с", 1, [3]float64{300, 120, 40}, false}
	diskReadScale  = gradeScale{"мс", 2, [3]float64{1, 3, 10}, true}
	diskWriteScale = gradeScale{"мс", 2, [3]float64{2, 5, 15}, true}
	downloadScale  = gradeScale{"Мбит/с", 1, [3]float64{500, 200, 60}, false}
	locationScale  = gradeScale{"Мбит/с", 1, [3]float64{200, 100, 30}, false}
	uploadScale    = gradeScale{"Мбит/с", 1, [3]float64{250, 100, 30}, false}
	responseScale  = gradeScale{"мс", 1, [3]float64{150, 300, 600}, true}
	tcpRTTScale    = gradeScale{"мс", 1, [3]float64{50, 120, 240}, true}
)

func buildVerdict(result report) *runVerdict {
	verdict := &runVerdict{
		Scale: "v2",
		Sections: []sectionVerdict{
			gradeCPU(result.CPU),
			gradeDisk(result.Disk),
			gradeNetwork(result.Network),
			gradeIP(result.IP),
		},
	}
	if result.BenchmarkReference != "" {
		verdict.Scale = "v3"
	}
	var worst grade
	badges := make([]testedreport.Badge, 0, len(verdict.Sections))
	for _, section := range verdict.Sections {
		if section.Grade == "" {
			return verdict
		}
		worst = max(worst, section.Grade)
		badges = append(badges, testedreport.Badge{Area: section.Name, Grade: string(section.Grade)})
	}
	explanation := testedreport.Explain(badges)
	verdict.Overall, verdict.Formula = grade(explanation.Grade), explanation.Formula
	for _, section := range verdict.Sections {
		if section.Grade == worst {
			verdict.Limiting = append(verdict.Limiting, section.Name)
		}
	}
	return verdict
}

func gradeSection(name string, checks ...verdictMeasure) sectionVerdict {
	result := sectionVerdict{Name: name, Checks: checks}
	var worst grade
	for _, check := range checks {
		if check.Grade == "" && !check.optional {
			return result
		}
		worst = max(worst, check.Grade)
	}
	result.Grade = worst
	if worst > gradeA {
		for _, check := range checks {
			if check.Grade == worst {
				result.Limiting = append(result.Limiting, check.Name)
			}
		}
	}
	return result
}

func gradeCPU(cpu cpuResult) sectionVerdict {
	single := noMeasurement("SHA-256 · 1 поток")
	for _, measurement := range cpu.SHA256 {
		if measurement.Workers == 1 {
			single = rateGrade(single.Name, &measurement.sample, cpuSpeedScale, sample.mibPerSecond)
			break
		}
	}
	steal := noMeasurement("CPU steal")
	if cpu.StealPercent != nil {
		steal = metricGrade(steal.Name, *cpu.StealPercent, cpuStealScale)
	}
	steal.optional = true
	return gradeSection("Процессор", single, steal)
}

func gradeDisk(disk diskResult) sectionVerdict {
	writeLabel := "Запись 4 КиБ с синхронизацией, p95"
	if disk.Benchmark != nil && disk.RandomWrite != nil && !disk.RandomWrite.Sync {
		writeLabel = "Запись 4 КиБ QD1, p95"
	}
	return gradeSection("Диск",
		rateGrade("Последовательное чтение", disk.Read, diskSpeedScale, sample.mibPerSecond),
		rateGrade("Последовательная запись", disk.Write, diskSpeedScale, sample.mibPerSecond),
		latencyGrade("Чтение 4 КиБ, p95", disk.RandomRead, diskReadScale),
		latencyGrade(writeLabel, disk.RandomWrite, diskWriteScale),
	)
}

func gradeNetwork(network networkResult) sectionVerdict {
	download := rateGrade("Загрузка с основной точки", network.Download, downloadScale, sample.megabitsPerSecond)
	headers := noMeasurement("Время до заголовков HTTP")
	if network.ResponseMS != nil && network.Download != nil {
		headers = metricGrade(headers.Name, *network.ResponseMS, responseScale)
	}
	upload, coverage := noMeasurement("Отдача в Cloudflare"), noMeasurement("Доступность локаций")
	if network.Benchmark != nil {
		headers = noMeasurement("TCP RTT p50 до основной точки")
		if network.BaselineRTTMS != nil {
			headers = metricGrade(headers.Name, *network.BaselineRTTMS, tcpRTTScale)
		}
		upload = noMeasurement("Скорость отдачи")
		coverage = noMeasurement("Доступность зеркал")
	}
	var regionalSpeeds, missingSpeeds []verdictMeasure
	if network.Details != nil {
		upload = rateGrade(upload.Name, network.Details.Upload.Transfer, uploadScale, sample.megabitsPerSecond)
		if total := len(network.Details.Locations); total > 0 {
			succeeded := 0
			for _, location := range network.Details.Locations {
				check := noMeasurement(location.Name)
				if location.Error == "" {
					check = rateGrade(location.Name, location.Download, locationScale, sample.megabitsPerSecond)
				} else {
					check.Reason = location.Error
				}
				// Failed transfers affect coverage, without inventing a speed for them.
				check.optional = true
				if check.Grade != "" {
					succeeded++
					regionalSpeeds = append(regionalSpeeds, check)
				} else {
					missingSpeeds = append(missingSpeeds, check)
				}
			}
			coverage = coverageGrade(coverage.Name, succeeded, total)
		}
	}
	checks := append([]verdictMeasure{download, upload, headers, coverage}, missingSpeeds...)
	return gradeSection("Сеть", append(checks, regionalSpeeds...)...)
}

func gradeIP(ip ipResult) sectionVerdict {
	var probes []*ipProbe
	if ip.IPv4 != nil || ip.IPv6 != nil {
		probes = []*ipProbe{ip.IPv4, ip.IPv6}
	} else {
		probes = []*ipProbe{&ip.ipProbe}
	}
	addresses, routes := 0, 0
	var families []string
	for _, probe := range probes {
		if probe == nil || probe.Address == "" {
			continue
		}
		addresses++
		families = append(families, probe.Family)
		if details := probe.Details; details != nil && details.Prefix != "" && len(details.ASNs) > 0 {
			routes++
		}
	}
	if addresses == 0 {
		return gradeSection("IP", noMeasurement("Публичный адрес"))
	}
	availability := verdictMeasure{Name: "Адреса", Value: strings.Join(families, ", ")}
	if len(probes) == 1 {
		availability.Reason, availability.optional = "Проверен один сервис по --ip-url", true
	} else if addresses == 2 {
		availability.Grade, availability.Reason = gradeA, "Получены IPv4 и IPv6"
	} else {
		availability.Grade, availability.Reason = gradeB, "Для A нужны адреса IPv4 и IPv6"
	}
	routing := verdictMeasure{Name: "Префикс и ASN", Value: fmt.Sprintf("%d из %d адресов", routes, addresses), Grade: gradeA}
	if routes < addresses {
		routing.Grade, routing.Reason = gradeB, "Для A нужны сведения по всем полученным адресам"
	}
	if routes == 0 {
		routing.Grade, routing.Reason = gradeC, "Для B нужны сведения хотя бы по одному адресу"
	}
	return gradeSection("IP", availability, routing)
}

func noMeasurement(name string) verdictMeasure {
	return verdictMeasure{Name: name, Value: "Нет замера"}
}

func rateGrade(name string, data *sample, scale gradeScale, speed func(sample) float64) verdictMeasure {
	if data == nil || data.Bytes <= 0 || data.DurationMS <= 0 {
		return noMeasurement(name)
	}
	return metricGrade(name, speed(*data), scale)
}

func latencyGrade(name string, data *randomDiskResult, scale gradeScale) verdictMeasure {
	if data == nil || data.Operations == 0 {
		return noMeasurement(name)
	}
	return metricGrade(name, data.P95MS, scale)
}

func metricGrade(name string, reading float64, scale gradeScale) verdictMeasure {
	if reading < 0 || math.IsNaN(reading) || math.IsInf(reading, 0) {
		return noMeasurement(name)
	}
	// Grade the value shown to the reader, including at rounded boundaries.
	factor := math.Pow10(scale.digits)
	reading = math.Round(reading*factor) / factor
	index := len(scale.thresholds)
	for i, threshold := range scale.thresholds {
		if (scale.lowerBetter && reading <= threshold) || (!scale.lowerBetter && reading >= threshold) {
			index = i
			break
		}
	}
	limit := "≥"
	if scale.lowerBetter {
		limit = "≤"
	}
	next := max(0, index-1)
	return verdictMeasure{
		Name: name, Value: fmt.Sprintf("%.*f %s", scale.digits, reading, scale.unit), Grade: gradeOrder[index],
		Reason: fmt.Sprintf("Для %s — %s %g %s", gradeOrder[next], limit, scale.thresholds[next], scale.unit),
	}
}

func coverageGrade(name string, succeeded, total int) verdictMeasure {
	result := verdictMeasure{Name: name, Value: fmt.Sprintf("%d из %d точек", succeeded, total)}
	switch {
	case succeeded == total:
		result.Grade, result.Reason = gradeA, "Отвечают все точки"
	case succeeded*3 >= total*2:
		result.Grade, result.Reason = gradeB, "Для A должны завершиться все замеры"
	case succeeded > 0:
		result.Grade, result.Reason = gradeC, "Для B нужно завершить не меньше двух третей замеров"
	default:
		result.Grade, result.Reason = gradeD, "Для C нужен хотя бы один завершённый замер"
	}
	return result
}
