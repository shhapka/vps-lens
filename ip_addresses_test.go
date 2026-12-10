package main

import (
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"

	testedip "github.com/shhapka/vps-lens/internal/tested/ipcheck"
)

func TestPublicInterfaceIPs(t *testing.T) {
	var configured []net.Addr
	for _, value := range []string{
		"8.8.8.8/32", "1.1.1.1/32", "1.1.1.1/24", "10.0.0.1/24", "127.0.0.1/8", "100.64.0.1/24",
		"2001:4860::1/128", "fe80::1/64", "fd00::1/64", "192.0.2.1/24", "2001:db8::1/64",
	} {
		address, prefix, err := net.ParseCIDR(value)
		if err != nil {
			t.Fatal(err)
		}
		prefix.IP = address
		configured = append(configured, prefix)
	}
	want := []netip.Addr{
		netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("2001:4860::1"),
	}
	got := publicInterfaceIPs(configured)
	if !slices.Equal(got, want) {
		t.Fatalf("public interfaces = %v, want %v", got, want)
	}
	targets := ipTargets(got, "1.1.1.1", "2001:4860::2")
	if len(targets) != 4 || !targets[0].bound || targets[3].bound || targets[3].address.String() != "2001:4860::2" {
		t.Fatalf("unexpected targets: %+v", targets)
	}
}

func TestAddressReportShowsDifferentEgress(t *testing.T) {
	target := ipTargetAddress{netip.MustParseAddr("192.0.2.2"), true}
	item := addressFromBenchmark(target, &testedip.Result{IPv4: "192.0.2.2"}, netip.MustParseAddr("192.0.2.1"))
	if item.Address != "192.0.2.2" || item.SourceError == "" {
		t.Fatalf("the observed address replaced the assigned address: %+v", item)
	}
	card := reportCard{sections: ipAddressCards([]addressIPReport{item})}
	output := strings.Join(card.render(textDisplay{}, 100), "\n")
	for _, expected := range []string{"192.0.2.2", "192.0.2.1", "Внешний сервис видит другой IP"} {
		if !strings.Contains(output, expected) {
			t.Fatalf("missing %q: %s", expected, output)
		}
	}
}

func TestMultiAddressReportSeparatesCardsAndPutsSummaryLast(t *testing.T) {
	first := addressIPReport{
		ipProbe:  ipProbe{Address: "192.0.2.1", Family: "IPv4"},
		SourceIP: "192.0.2.1", ObservedIP: "192.0.2.1",
		Benchmark: &testedip.Result{
			IPv4: "192.0.2.1", Country: "PL", Mismatch: true, ASN: 64510,
			DNSBL:    &testedip.DNSBL{Checked: 24, Errors: 2, Listed: []testedip.DNSBLHit{{Zone: "list.example"}}},
			Services: []testedip.Service{{Name: "Service A", Status: "ok"}, {Name: "Service B", Status: "error"}},
		},
	}
	target := ipTargetAddress{netip.MustParseAddr("192.0.2.2"), true}
	second := addressFromBenchmark(target, &testedip.Result{
		IPv4: "192.0.2.2", Country: "DE", DNSBL: &testedip.DNSBL{Checked: 2, Errors: 2},
	}, netip.MustParseAddr("192.0.2.1"))
	third := addressIPReport{
		ipProbe:  ipProbe{Address: "2001:db8:0:1:0:2:0:3", Family: "IPv6"},
		SourceIP: "2001:db8:0:1:0:2:0:3", SourceError: "проверка прервана",
	}
	addresses := []addressIPReport{first, second, third}
	result := report{plan: testPlan{only: testIP}, IP: ipResult{Addresses: addresses}}
	wide := textDisplay{width: 108, panels: true}
	output := result.text(wide)
	headings := []string{"╭─ IPv4 · 192.0.2.1 ", "╭─ IPv4 · 192.0.2.2 ", "╭─ IPv6 · 2001:db8:0:1:0:2:0:3 ", "╭─ Сводка по IP "}
	last := -1
	for _, heading := range headings {
		index := strings.Index(output, heading)
		if index <= last {
			t.Fatalf("missing or misplaced heading %q:\n%s", heading, output)
		}
		last = index
	}
	details := output[:last]
	for _, value := range []string{"Service A", "Внешний сервис видит другой IP", "проверка прервана"} {
		if !strings.Contains(details, value) {
			t.Fatalf("missing address details %q:\n%s", value, details)
		}
	}
	summary := output[last:]
	for _, value := range []string{"PL (спорно) · AS64510", "1/22", "1/2", "→ 192.0.2.1", "Нет ответов", "Не подтверждён"} {
		if !strings.Contains(summary, value) {
			t.Fatalf("missing summary value %q:\n%s", value, summary)
		}
	}
	for _, width := range []int{32, 42, 76} {
		narrow := textDisplay{width: width, panels: true}
		for _, line := range strings.Split(result.text(narrow), "\n") {
			if cellWidth(line) > width {
				t.Fatalf("line exceeds width %d: %q", width, line)
			}
		}
	}

	item := catalogResult{
		Name: "IPQuality", Status: catalogCompleted, Output: "дублирующий текст",
		view: reportCard{sections: append(ipAddressCards(addresses), ipAddressSummary(addresses))},
	}
	catalogue := strings.Join(item.card().render(textDisplay{}, 100), "\n")
	if strings.Contains(catalogue, item.Output) || strings.Count(catalogue, "Сводка по IP") != 1 {
		t.Fatalf("duplicated catalogue output:\n%s", catalogue)
	}
}
