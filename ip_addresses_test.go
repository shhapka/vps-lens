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
	var card reportCard
	addAddressIPTables(&card, []addressIPReport{item})
	output := strings.Join((textDisplay{}).lines(card.lines(100)), "\n")
	for _, expected := range []string{"192.0.2.2", "192.0.2.1", "Внешний сервис видит другой IP"} {
		if !strings.Contains(output, expected) {
			t.Fatalf("missing %q: %s", expected, output)
		}
	}
}
