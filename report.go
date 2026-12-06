package main

import (
	"fmt"
	"strings"
	"time"
)

type sample struct {
	Bytes      int64   `json:"bytes"`
	DurationMS float64 `json:"duration_ms"`
}

func newSample(bytes int64, elapsed time.Duration) sample {
	return sample{Bytes: bytes, DurationMS: milliseconds(max(elapsed, time.Nanosecond))}
}

func milliseconds(elapsed time.Duration) float64 {
	return float64(elapsed) / float64(time.Millisecond)
}

func (s sample) mibPerSecond() float64 {
	return float64(s.Bytes) / (s.DurationMS / 1000) / (1 << 20)
}

func (s sample) megabitsPerSecond() float64 {
	return float64(s.Bytes) * 8 / (s.DurationMS / 1000) / 1_000_000
}

type report struct {
	SchemaVersion int           `json:"schema_version"`
	Version       string        `json:"version"`
	StartedAt     time.Time     `json:"started_at"`
	CPU           cpuResult     `json:"cpu"`
	Disk          diskResult    `json:"disk"`
	Network       networkResult `json:"network"`
	IP            ipResult      `json:"ip"`
}

func (r report) completedChecks() int {
	completed := 0
	for _, err := range []string{r.CPU.Error, r.Disk.Error, r.Network.Error, r.IP.Error} {
		if err == "" {
			completed++
		}
	}
	return completed
}

func (r report) text() string {
	var text strings.Builder
	fmt.Fprintf(&text, "VPS Lens %s\nЗамер %s\n", r.Version, r.StartedAt.Format("2006-01-02 15:04:05 MST"))

	fmt.Fprintln(&text, "\nПроцессор")
	if r.CPU.Model != "" {
		fmt.Fprintln(&text, "  Модель", r.CPU.Model)
	}
	fmt.Fprintf(&text, "  Архитектура %s, доступно vCPU %d\n", r.CPU.Architecture, r.CPU.VCPUs)
	for _, result := range r.CPU.SHA256 {
		if result.Bytes > 0 {
			fmt.Fprintf(&text, "  SHA-256, число потоков %d — %.1f МиБ/с\n", result.Workers, result.mibPerSecond())
		}
	}
	if r.CPU.StealPercent != nil {
		fmt.Fprintf(&text, "  CPU steal (ожидание гипервизора) %.2f %%\n", *r.CPU.StealPercent)
	}
	writeError(&text, r.CPU.Error)

	fmt.Fprintf(&text, "\nДиск (%q)\n", r.Disk.Directory)
	if r.Disk.Write != nil {
		fmt.Fprintf(&text, "  Запись %d МиБ с синхронизацией — %.1f МиБ/с\n", r.Disk.Write.Bytes/(1<<20), r.Disk.Write.mibPerSecond())
	}
	if r.Disk.Read != nil {
		fmt.Fprintf(&text, "  Чтение %d МиБ — %.1f МиБ/с\n", r.Disk.Read.Bytes/(1<<20), r.Disk.Read.mibPerSecond())
		if r.Disk.ReadCacheAdvice == "requested" {
			fmt.Fprintln(&text, "  Перед чтением запрошен сброс кеша тестового файла.")
		} else {
			fmt.Fprintln(&text, "  Сброс кеша недоступен. Скорость чтения может включать кеш.")
		}
	}
	writeError(&text, r.Disk.Error)

	fmt.Fprintf(&text, "\nСеть (%s)\n", r.Network.Target)
	if r.Network.ResponseMS != nil {
		fmt.Fprintf(&text, "  До заголовков ответа — %.1f мс\n", *r.Network.ResponseMS)
	}
	if r.Network.Download != nil {
		fmt.Fprintf(&text, "  Загрузка %d МиБ — %.1f Мбит/с\n", r.Network.Download.Bytes/(1<<20), r.Network.Download.megabitsPerSecond())
	}
	writeError(&text, r.Network.Error)

	fmt.Fprintf(&text, "\nПубличный IP (%s)\n", r.IP.Target)
	if r.IP.Address != "" {
		fmt.Fprintf(&text, "  %s %s\n", r.IP.Family, r.IP.Address)
	}
	writeError(&text, r.IP.Error)

	fmt.Fprintf(&text, "\nВыполнено %d из 4 проверок.\n", r.completedChecks())
	return text.String()
}

func writeError(text *strings.Builder, message string) {
	if message != "" {
		fmt.Fprintf(text, "  Ошибка — %s\n", strings.ReplaceAll(message, "\n", "\n           "))
	}
}
