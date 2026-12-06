package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckBothIPFamilies(t *testing.T) {
	const ipv4 = "203.0.113.42"
	const ipv6 = "2001:db8::123"
	tests := []struct {
		name        string
		ipv4Body    string
		ipv6Body    string
		wantIPv4    string
		wantIPv6    string
		wantPrimary string
	}{
		{"dual stack", ipv4, ipv6, ipv4, ipv6, ipv4},
		{"IPv4 only", ipv4, "", ipv4, "", ipv4},
		{"IPv6 with incorrect IPv4 response", ipv6, ipv6, "", ipv6, ipv6},
		{"both endpoints unavailable", "", "", "", "", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body := test.ipv4Body
				if r.URL.Path == "/v6" {
					body = test.ipv6Body
				}
				if body == "" {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				fmt.Fprintln(w, body)
			}))
			defer server.Close()
			v4, _ := endpoint(server.URL + "/v4")
			v6, _ := endpoint(server.URL + "/v6")
			result := checkBothIPFamilies(t.Context(), v4, v6)
			if result.Address != test.wantPrimary || (result.Error != "") != (test.wantPrimary == "") {
				t.Fatalf("unexpected primary result: %+v", result.ipProbe)
			}
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var decoded struct {
				Address string
				IPv4    *ipProbe
				IPv6    *ipProbe
			}
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatal(err)
			}
			if decoded.IPv4 == nil || decoded.IPv6 == nil || decoded.IPv4.Address != test.wantIPv4 || decoded.IPv6.Address != test.wantIPv6 || decoded.Address != test.wantPrimary {
				t.Fatalf("unexpected IP report JSON: %s", encoded)
			}
		})
	}
}
