package main

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"slices"

	testedip "github.com/shhapka/vps-lens/internal/tested/ipcheck"
)

type addressIPReport struct {
	ipProbe
	SourceIP    string           `json:"source_ip,omitempty"`
	ObservedIP  string           `json:"observed_ip,omitempty"`
	SourceError string           `json:"source_error,omitempty"`
	Benchmark   *testedip.Result `json:"benchmarks,omitempty"`
}

type ipTargetAddress struct {
	address netip.Addr
	bound   bool
}

func assignedPublicIPs() []netip.Addr {
	configured, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	return publicInterfaceIPs(configured)
}

var nonPublicIPRanges = [...]netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("3fff::/20"),
}

var globalIPv6Unicast = netip.MustParsePrefix("2000::/3")

func publicInterfaceIPs(configured []net.Addr) []netip.Addr {
	var addresses []netip.Addr
	for _, local := range configured {
		prefix, err := netip.ParsePrefix(local.String())
		if err != nil {
			continue
		}
		address := prefix.Addr().Unmap()
		if !address.IsGlobalUnicast() || address.IsPrivate() || (address.Is6() && !globalIPv6Unicast.Contains(address)) {
			continue
		}
		if slices.ContainsFunc(nonPublicIPRanges[:], func(prefix netip.Prefix) bool { return prefix.Contains(address) }) {
			continue
		}
		addresses = append(addresses, address)
	}
	slices.SortFunc(addresses, netip.Addr.Compare)
	return slices.Compact(addresses)
}

// Keep the default public egress in the report when it comes from provider NAT.
func ipTargets(sources []netip.Addr, v4, v6 string) []ipTargetAddress {
	var targets []ipTargetAddress
	for _, source := range sources {
		targets = append(targets, ipTargetAddress{source, true})
	}
	for _, external := range []string{v4, v6} {
		if address, err := netip.ParseAddr(external); err == nil && !slices.Contains(sources, address) {
			targets = append(targets, ipTargetAddress{address, false})
		}
	}
	return targets
}

func (target ipTargetAddress) label() string {
	if target.bound {
		return target.address.String()
	}
	return target.address.String() + " · выход по умолчанию"
}

func addressFromBenchmark(target ipTargetAddress, bench *testedip.Result, observed netip.Addr) addressIPReport {
	family := "IPv4"
	if target.address.Is6() {
		family = "IPv6"
	}
	item := addressIPReport{
		ipProbe:   ipProbe{Address: target.address.String(), Family: family, Target: "Геобазы и репутация"},
		Benchmark: bench,
	}
	if target.bound {
		item.SourceIP = target.address.String()
	}
	if observed.IsValid() {
		item.ObservedIP = observed.String()
	}
	switch {
	case !observed.IsValid():
		item.SourceError = "Не удалось подтвердить внешний адрес с этого IP"
	case observed != target.address:
		item.SourceError = "Внешний сервис видит другой IP"
	}
	return item
}

func checkAssignedIPs(ctx context.Context, sources []netip.Addr, options testedip.Options, update progressUpdate) ipResult {
	update.phase("Исходящие IPv4 и IPv6 по умолчанию")
	v4, v6 := testedip.PublicIPs(ctx)
	result := ipResult{
		IPv4: &ipProbe{Target: "Cloudflare / ipify", Address: v4, Family: "IPv4"},
		IPv6: &ipProbe{Target: "Cloudflare / ipify", Address: v6, Family: "IPv6"},
	}
	targets := ipTargets(sources, v4, v6)
	ctx = testedip.ShareDTIH(ctx)
	for i, target := range targets {
		update.phase(fmt.Sprintf("%d/%d · %s", i+1, len(targets), target.label()))
		if ctx.Err() != nil {
			item := addressFromBenchmark(target, nil, netip.Addr{})
			item.SourceError = errorMessage(ctx.Err())
			result.Addresses = append(result.Addresses, item)
			continue
		}
		bench, observed := testedip.RunAddress(ctx, options, target.address, target.bound)
		item := addressFromBenchmark(target, bench, observed)
		result.Addresses = append(result.Addresses, item)
		if item.SourceError != "" {
			continue
		}
		probe := result.IPv4
		if target.address.Is6() {
			probe = result.IPv6
		}
		if probe.Address == "" {
			probe.Address = item.Address
		}
	}
	result.ipProbe = *result.IPv4
	if result.Address == "" {
		result.ipProbe = *result.IPv6
	}
	for _, item := range result.Addresses {
		if item.Address == result.Address {
			result.Benchmark = item.Benchmark
			break
		}
	}
	if result.Address == "" {
		result.Error = "Публичный выход в интернет не подтверждён"
	}
	if ctx.Err() != nil {
		result.Error = errorMessage(ctx.Err())
	}
	return result
}
