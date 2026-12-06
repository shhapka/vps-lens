package main

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"testing"
)

func TestOriginQueriesAndMetadata(t *testing.T) {
	v4 := netip.MustParseAddr("192.0.2.12")
	if query := originQuery(v4); query != "12.2.0.192.origin.asn.cymru.com." {
		t.Fatalf("unexpected IPv4 query: %s", query)
	}
	v6 := netip.MustParseAddr("2001:db8::1")
	if query := originQuery(v6); query != "1.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.b.d.0.1.0.0.2.origin6.asn.cymru.com." {
		t.Fatalf("unexpected IPv6 query: %s", query)
	}
	details := lookupIPDetails(t.Context(), v4.String(), ipTestResolver{})
	if details == nil || details.Prefix != "192.0.2.0/25" || details.RegistryCode != "US" || len(details.ASNs) != 2 || details.ASNs[0].Name != "Test Network" || len(details.PTR) != 1 || details.PTR[0] != "test.example" {
		t.Fatalf("unexpected IP details: %+v", details)
	}
}

type ipTestResolver struct{}

func (ipTestResolver) LookupAddr(_ context.Context, address string) ([]string, error) {
	if address == "192.0.2.12" {
		return []string{"test.example.", "test.example."}, nil
	}
	return nil, &net.DNSError{IsNotFound: true}
}

func (ipTestResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	switch name {
	case "12.2.0.192.origin.asn.cymru.com.":
		return []string{"64497 | 192.0.2.0/24 | GB | arin | NA", "64500 64496 | 192.0.2.0/25 | US | arin | NA", "64496 | 192.0.2.128/25 | US | arin | NA"}, nil
	case "AS64496.asn.cymru.com.":
		return []string{"64496 | US | arin | NA | Test Network"}, nil
	case "AS64500.asn.cymru.com.":
		return []string{"64500 | US | arin | NA | Alternate Network"}, nil
	default:
		return nil, fmt.Errorf("unexpected query %s", name)
	}
}
