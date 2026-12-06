package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFullNetworkResults(t *testing.T) {
	payload := make([]byte, networkTestBytes)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/base":
			_, _ = w.Write(payload)
		case "/mirror":
			if r.Header.Get("Range") != fmt.Sprintf("bytes=0-%d", networkTestBytes-1) {
				http.Error(w, "range required", http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(payload)
		case "/upload":
			count, err := io.Copy(io.Discard, r.Body)
			if r.Method != http.MethodPost || err != nil || count != networkTestBytes {
				http.Error(w, "invalid upload", http.StatusBadRequest)
			}
		default:
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	base, _ := endpoint(server.URL + "/base")
	mirror, _ := endpoint(server.URL + "/mirror")
	unavailable, _ := endpoint(server.URL + "/unavailable")
	upload, _ := endpoint(server.URL + "/upload")
	result := checkFullNetwork(t.Context(), base, []speedMirror{{"A", *mirror}, {"B", *unavailable}}, upload, nil)
	if result.Download == nil || result.Details == nil || result.Details.Upload.Transfer == nil || result.Error == "" {
		t.Fatalf("expected successful transfers and a partial network report: %+v", result)
	}
	if result.Details.Upload.Transfer.Bytes != networkTestBytes || len(result.Details.Locations) != 2 || result.Details.Locations[0].Download == nil || result.Details.Locations[1].Error == "" {
		t.Fatalf("unexpected result for individual network probes: %+v", result.Details)
	}
	encoded, err := json.Marshal(checkNetwork(t.Context(), base))
	if err != nil {
		t.Fatal(err)
	}
	var quick map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &quick); err != nil {
		t.Fatal(err)
	}
	if quick["target"] == nil || quick["download"] == nil || quick["full"] != nil {
		t.Fatalf("unexpected quick network format: %s", encoded)
	}
}
