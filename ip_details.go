package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
)

type ipDetails struct {
	PTR          []string `json:"ptr,omitempty"`
	PTRError     string   `json:"ptr_error,omitempty"`
	Prefix       string   `json:"prefix,omitempty"`
	ASNs         []ipASN  `json:"asns,omitempty"`
	Registry     string   `json:"registry,omitempty"`
	RegistryCode string   `json:"registry_country,omitempty"`
	RoutingError string   `json:"routing_error,omitempty"`
}

type ipASN struct {
	Number uint32 `json:"number"`
	Name   string `json:"name,omitempty"`
}

type ipResolver interface {
	LookupAddr(context.Context, string) ([]string, error)
	LookupTXT(context.Context, string) ([]string, error)
}

func enrichIP(ctx context.Context, result *ipResult, resolver ipResolver) {
	if len(result.Addresses) > 0 {
		for i := range result.Addresses {
			item := &result.Addresses[i]
			if item.Benchmark == nil || ctx.Err() != nil {
				continue
			}
			item.Details = lookupIPDetails(ctx, item.Address, resolver)
			for _, probe := range []*ipProbe{result.IPv4, result.IPv6, &result.ipProbe} {
				if probe != nil && probe.Address == item.Address {
					probe.Details = item.Details
				}
			}
		}
		return
	}
	if result.IPv4 == nil && result.IPv6 == nil {
		result.Details = lookupIPDetails(ctx, result.Address, resolver)
		return
	}
	var lookups sync.WaitGroup
	for _, probe := range []*ipProbe{result.IPv4, result.IPv6} {
		if probe != nil && probe.Address != "" {
			lookups.Go(func() { probe.Details = lookupIPDetails(ctx, probe.Address, resolver) })
		}
	}
	lookups.Wait()
}

func lookupIPDetails(ctx context.Context, text string, resolver ipResolver) *ipDetails {
	address, err := netip.ParseAddr(text)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, ipTimeout)
	defer cancel()
	var result ipDetails
	var reverse sync.WaitGroup
	reverse.Go(func() {
		names, err := resolver.LookupAddr(ctx, text)
		if err != nil {
			var dnsErr *net.DNSError
			if !errors.As(err, &dnsErr) || !dnsErr.IsNotFound {
				result.PTRError = errorMessage(err)
			}
			return
		}
		for i, name := range names {
			names[i] = strings.TrimSuffix(name, ".")
		}
		slices.Sort(names)
		result.PTR = slices.Compact(names)
	})

	records, err := resolver.LookupTXT(ctx, originQuery(address))
	if err != nil {
		result.RoutingError = errorMessage(err)
	} else if route, ok := selectOrigin(records, address); ok {
		result.Prefix = route.prefix.String()
		result.Registry, result.RegistryCode = route.registry, route.country
		for _, number := range route.numbers {
			nameRecords, _ := resolver.LookupTXT(ctx, fmt.Sprintf("AS%d.asn.cymru.com.", number))
			result.ASNs = append(result.ASNs, ipASN{Number: number, Name: asnName(nameRecords)})
		}
	} else {
		result.RoutingError = "сведения о маршруте недоступны"
	}
	reverse.Wait()
	return &result
}

func originQuery(address netip.Addr) string {
	if address.Is4() {
		ip := address.As4()
		return fmt.Sprintf("%d.%d.%d.%d.origin.asn.cymru.com.", ip[3], ip[2], ip[1], ip[0])
	}
	const hex = "0123456789abcdef"
	ip := address.As16()
	var name strings.Builder
	for i := len(ip) - 1; i >= 0; i-- {
		name.WriteByte(hex[ip[i]&15])
		name.WriteByte('.')
		name.WriteByte(hex[ip[i]>>4])
		name.WriteByte('.')
	}
	name.WriteString("origin6.asn.cymru.com.")
	return name.String()
}

type ipOrigin struct {
	prefix   netip.Prefix
	numbers  []uint32
	country  string
	registry string
}

func selectOrigin(records []string, address netip.Addr) (ipOrigin, bool) {
	var best ipOrigin
	for _, record := range records {
		fields := strings.Split(record, "|")
		if len(fields) < 4 {
			continue
		}
		prefix, err := netip.ParsePrefix(strings.TrimSpace(fields[1]))
		if err != nil || !prefix.Contains(address) || prefix.Bits() < best.prefix.Bits() {
			continue
		}
		var numbers []uint32
		for _, field := range strings.Fields(fields[0]) {
			if number, err := strconv.ParseUint(field, 10, 32); err == nil && number > 0 {
				numbers = append(numbers, uint32(number))
			}
		}
		if len(numbers) == 0 {
			continue
		}
		prefix = prefix.Masked()
		if prefix != best.prefix {
			best = ipOrigin{prefix: prefix, country: strings.TrimSpace(fields[2]), registry: strings.TrimSpace(fields[3])}
		}
		best.numbers = append(best.numbers, numbers...)
	}
	slices.Sort(best.numbers)
	best.numbers = slices.Compact(best.numbers)
	return best, len(best.numbers) > 0
}

func asnName(records []string) string {
	for _, record := range records {
		fields := strings.SplitN(record, "|", 5)
		if len(fields) == 5 {
			return strings.TrimSpace(fields[4])
		}
	}
	return ""
}
