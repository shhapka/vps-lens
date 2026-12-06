package main

import (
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
	}
	for _, test := range cases {
		result := metricGrade("Замер", test.value, test.scale)
		if result.Grade != test.grade || result.Reason == "" {
			t.Errorf("unexpected result for %g %s: %+v", test.value, test.scale.unit, result)
		}
	}
}

func TestVerdictUsesWeakestSectionAndRequiresMeasurements(t *testing.T) {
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
	if verdict.Overall != gradeC || len(verdict.Limiting) != 1 || verdict.Limiting[0] != "Диск" || verdict.Sections[0].Grade != gradeA || verdict.Sections[1].Grade != gradeC {
		t.Fatalf("unexpected verdict: %+v", verdict)
	}
	if !strings.Contains(verdict.Sections[1].Checks[3].Reason, "≤ 5 мс") {
		t.Fatalf("missing explanation of write latency: %+v", verdict.Sections[1].Checks[3])
	}
	result.Network.Details.Upload.Transfer = nil
	verdict = buildVerdict(result)
	if verdict.Overall != "" || verdict.Sections[2].Grade != "" || verdict.Sections[1].Grade != gradeC {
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
