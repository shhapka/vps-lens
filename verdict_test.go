package main

import (
	"slices"
	"strings"
	"testing"
)

func TestVerdictMeasurementThresholds(t *testing.T) {
	cases := []struct {
		value float64
		scale gradeScale
		grade grade
	}{
		{1800, cpuSpeedScale, gradeA},
		{1799.9, cpuSpeedScale, gradeB},
		{1000, cpuSpeedScale, gradeB},
		{450, cpuSpeedScale, gradeC},
		{449.9, cpuSpeedScale, gradeD},
		{1, diskReadScale, gradeA},
		{1.01, diskReadScale, gradeB},
		{3.01, diskReadScale, gradeC},
		{10.01, diskReadScale, gradeD},
		{200, locationScale, gradeA},
		{199.9, locationScale, gradeB},
		{100, locationScale, gradeB},
		{99.9, locationScale, gradeC},
		{30, locationScale, gradeC},
		{29.9, locationScale, gradeD},
	}
	for _, test := range cases {
		result := metricGrade("Замер", test.value, test.scale)
		if result.Grade != test.grade || result.Reason == "" {
			t.Errorf("unexpected result for %g %s: %+v", test.value, test.scale.unit, result)
		}
	}
}

func TestVerdictUsesTestedMeanAndRequiresMeasurements(t *testing.T) {
	const mib = 1 << 20
	read := &sample{Bytes: 500 * mib, DurationMS: 1000}
	latency := 80.0
	origin := &ipDetails{Prefix: "192.0.2.0/24", ASNs: []ipASN{{Number: 64496}}}
	result := report{
		CPU: cpuResult{SHA256: []cpuSample{{Workers: 1, sample: sample{Bytes: 2000 * mib, DurationMS: 1000}}}},
		Disk: diskResult{
			Read: read, Write: read,
			RandomRead:  &randomDiskResult{Operations: 256, P95MS: 0.8},
			RandomWrite: &randomDiskResult{Operations: 256, P95MS: 7.5},
		},
		Network: networkResult{
			downloadResult: downloadResult{Download: &sample{Bytes: 80 * mib, DurationMS: 1000}, ResponseMS: &latency},
			Details: &networkDetails{
				Upload:    uploadResult{Transfer: &sample{Bytes: 40 * mib, DurationMS: 1000}},
				Locations: []networkLocation{{downloadResult: downloadResult{Download: read}}},
			},
		},
		IP: ipResult{
			IPv4: &ipProbe{Address: "192.0.2.12", Family: "IPv4", Details: origin},
			IPv6: &ipProbe{Address: "2001:db8::1", Family: "IPv6", Details: origin},
		},
	}
	verdict := buildVerdict(result)
	if verdict.Overall != gradeA || !strings.Contains(verdict.Formula, "4.50 → A") || len(verdict.Limiting) != 1 || verdict.Limiting[0] != "Диск" || verdict.Sections[0].Grade != gradeA || verdict.Sections[1].Grade != gradeC {
		t.Fatalf("unexpected verdict: %+v", verdict)
	}
	if !strings.Contains(verdict.Sections[1].Checks[3].Reason, "≤ 5 мс") {
		t.Fatalf("missing explanation of write latency: %+v", verdict.Sections[1].Checks[3])
	}
	result.Disk.RandomWrite.P95MS = 0.8
	result.Network.Details.Locations = []networkLocation{
		{Name: "Сингапур, SG · sin-hetzner", downloadResult: downloadResult{Download: &sample{Bytes: 2 * mib, DurationMS: 1000}}},
		{Name: "Сингапур, SG · sin-simba", downloadResult: downloadResult{Download: &sample{Bytes: 3 * mib, DurationMS: 1000}}},
	}
	verdict = buildVerdict(result)
	if verdict.Overall != gradeB || !strings.Contains(verdict.Formula, "4.25 → B") || verdict.Sections[2].Grade != gradeD {
		t.Fatalf("expected A/A/D/A to produce B: %+v", verdict)
	}
	text := (textDisplay{width: 100}).renderVerdict(verdict)
	for _, want := range []string{"Снизили среднее · Сеть D", "Определили оценку · Сингапур, SG · sin-hetzner · Сингапур, SG · sin-simba", "Сингапур, SG · sin-hetzner · 16.8 Мбит/с"} {
		if !strings.Contains(text, want) {
			t.Errorf("verdict hides the contribution %q: %s", want, text)
		}
	}
	result.Network.Details.Upload.Transfer = nil
	verdict = buildVerdict(result)
	if verdict.Overall != "" || verdict.Formula != "" || verdict.Sections[2].Grade != "" || verdict.Sections[1].Grade != gradeA {
		t.Fatalf("unexpected verdict with a missing upload: %+v", verdict)
	}
}

func TestIPVerdictForOneFamily(t *testing.T) {
	result := gradeIP(ipResult{
		IPv4: &ipProbe{Address: "192.0.2.12", Family: "IPv4", Details: &ipDetails{Prefix: "192.0.2.0/24", ASNs: []ipASN{{Number: 64496}}}},
		IPv6: &ipProbe{Error: "нет соединения"},
	})
	if result.Grade != gradeB || result.Checks[0].Grade != gradeB || result.Checks[1].Grade != gradeA {
		t.Fatalf("unexpected one-family IP result: %+v", result)
	}
}

func TestNetworkVerdictUsesEachLocationDownload(t *testing.T) {
	transfer := func(rate float64) *sample {
		const bytes = 8 << 20
		return &sample{Bytes: bytes, DurationMS: float64(bytes*8) / (rate * 1000)}
	}
	headers := 53.6
	network := networkResult{
		downloadResult: downloadResult{Download: transfer(521.1), ResponseMS: &headers},
		Details: &networkDetails{
			Upload: uploadResult{Transfer: transfer(825.4)},
			Locations: []networkLocation{
				{Name: "Фалькенштайн, DE", downloadResult: downloadResult{Download: transfer(190.7)}},
				{Name: "Ашберн, US", downloadResult: downloadResult{Download: transfer(53)}},
				{Name: "Сингапур, SG", downloadResult: downloadResult{Download: transfer(32.7)}},
			},
		},
	}
	result := gradeNetwork(network)
	wantLimiting := []string{"Ашберн, US", "Сингапур, SG"}
	if result.Grade != gradeC || !slices.Equal(result.Limiting, wantLimiting) || len(result.Checks) != 7 {
		t.Fatalf("expected the measured regional downloads to determine grade C: %+v", result)
	}
	for i, want := range []struct {
		speed string
		grade grade
	}{{"190.7 Мбит/с", gradeB}, {"53.0 Мбит/с", gradeC}, {"32.7 Мбит/с", gradeC}} {
		check := result.Checks[i+4]
		if check.Value != want.speed || check.Grade != want.grade {
			t.Errorf("unexpected result for %s: %+v", check.Name, check)
		}
	}
	text := (textDisplay{width: 100}).renderVerdict(&runVerdict{Sections: []sectionVerdict{result}})
	if !strings.Contains(text, "Определили оценку · Ашберн, US · Сингапур, SG") {
		t.Fatalf("verdict hides the measurements that determined the network grade: %s", text)
	}

	network.Details.Locations[1].downloadResult = downloadResult{Error: "истекло время ожидания"}
	result = gradeNetwork(network)
	missing := result.Checks[4]
	if result.Grade != gradeC || !slices.Equal(result.Limiting, []string{"Сингапур, SG"}) || result.Checks[3].Grade != gradeB || missing.Name != "Ашберн, US" || missing.Grade != "" || missing.Reason != "истекло время ожидания" {
		t.Fatalf("expected the failed attempt to affect coverage and not have a speed grade: %+v", result)
	}
}

func TestMenuDurationsFitNarrowAndWideTerminals(t *testing.T) {
	for _, width := range []int{32, 41, 107} {
		text := (textDisplay{width: width, panels: true}).renderMenu()
		for _, item := range testMenu {
			if !strings.Contains(text, item.duration) {
				t.Fatalf("missing duration %q at width %d", item.duration, width)
			}
		}
		for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
			if cellWidth(line) > width {
				t.Errorf("menu line too wide at width %d: %q", width, line)
			}
		}
	}
}
