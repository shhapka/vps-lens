package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	testedip "github.com/shhapka/vps-lens/internal/tested/ipcheck"
	"github.com/shhapka/vps-lens/internal/tested/netbench"
)

const (
	defaultNetworkURL = "https://speed.cloudflare.com/__down?bytes=8388608"
	networkTestBytes  = 8 << 20
	networkTimeout    = 12 * time.Second
	ipTimeout         = 5 * time.Second
)

var (
	ipv4Endpoint = url.URL{Scheme: "https", Host: "api.ipify.org", Path: "/"}
	ipv6Endpoint = url.URL{Scheme: "https", Host: "api6.ipify.org", Path: "/"}
)

type downloadResult struct {
	Target     string   `json:"target"`
	ResponseMS *float64 `json:"time_to_headers_ms,omitempty"`
	Download   *sample  `json:"download,omitempty"`
	Error      string   `json:"error,omitempty"`
}

type networkResult struct {
	downloadResult
	Details       *networkDetails  `json:"full,omitempty"`
	Benchmark     *netbench.Result `json:"benchmarks,omitempty"`
	BaselineRTTMS *float64         `json:"tcp_rtt_ms,omitempty"`
}

type ipProbe struct {
	Target  string     `json:"target"`
	Address string     `json:"address,omitempty"`
	Family  string     `json:"family,omitempty"`
	Error   string     `json:"error,omitempty"`
	Details *ipDetails `json:"details,omitempty"`
}

type ipResult struct {
	ipProbe
	IPv4      *ipProbe          `json:"ipv4,omitempty"`
	IPv6      *ipProbe          `json:"ipv6,omitempty"`
	Benchmark *testedip.Result  `json:"benchmarks,omitempty"`
	Addresses []addressIPReport `json:"addresses,omitempty"`
}

func checkNetwork(ctx context.Context, target *url.URL) networkResult {
	return networkResult{downloadResult: measureDownload(ctx, target, false)}
}

func measureDownload(ctx context.Context, target *url.URL, ranged bool) downloadResult {
	result := downloadResult{Target: targetLabel(target)}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		result.Error = errorMessage(err)
		return result
	}
	if ranged {
		request.Header.Set("Range", fmt.Sprintf("bytes=0-%d", networkTestBytes-1))
	}
	started := time.Now()
	response, err := performRequest(request, networkTimeout)
	if err != nil {
		result.Error = errorMessage(err)
		return result
	}
	defer response.Body.Close()
	responseTime := milliseconds(time.Since(started))
	result.ResponseMS = &responseTime
	if err := checkResponse(response, ranged); err != nil {
		result.Error = errorMessage(err)
		return result
	}

	transferStart := time.Now()
	received, err := io.CopyN(io.Discard, response.Body, networkTestBytes)
	if err != nil {
		result.Error = fmt.Sprintf("получено %d из %d байт — %s", received, networkTestBytes, errorMessage(err))
		return result
	}
	transfer := newSample(received, time.Since(transferStart))
	result.Download = &transfer
	return result
}

func checkIP(ctx context.Context, target *url.URL) ipResult {
	if target != nil {
		return ipResult{ipProbe: checkIPFamily(ctx, target, "")}
	}
	return checkBothIPFamilies(ctx, &ipv4Endpoint, &ipv6Endpoint)
}

func checkBothIPFamilies(ctx context.Context, ipv4Target, ipv6Target *url.URL) ipResult {
	first := make(chan ipProbe, 1)
	go func() { first <- checkIPFamily(ctx, ipv4Target, "IPv4") }()
	ipv6 := checkIPFamily(ctx, ipv6Target, "IPv6")
	ipv4 := <-first
	primary := ipv4
	if ipv4.Address == "" {
		primary = ipv6
	}
	if primary.Address == "" {
		primary.Error = fmt.Sprintf("IPv4 — %s · IPv6 — %s", ipv4.Error, ipv6.Error)
	}
	return ipResult{ipProbe: primary, IPv4: &ipv4, IPv6: &ipv6}
}

func checkIPFamily(ctx context.Context, target *url.URL, expected string) ipProbe {
	result := ipProbe{Target: targetLabel(target)}
	address, err := fetchIP(ctx, target)
	if err != nil {
		result.Error = errorMessage(err)
		return result
	}
	family := "IPv6"
	if address.Is4() {
		family = "IPv4"
	}
	if expected != "" && expected != family {
		result.Error = fmt.Sprintf("сервис вернул %s вместо %s", family, expected)
		return result
	}
	result.Address, result.Family = address.String(), family
	return result
}

func fetchIP(ctx context.Context, target *url.URL) (netip.Addr, error) {
	response, err := get(ctx, target, ipTimeout)
	if err != nil {
		return netip.Addr{}, err
	}
	defer response.Body.Close()
	if err := checkResponse(response, false); err != nil {
		return netip.Addr{}, err
	}
	const limit = 128
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return netip.Addr{}, err
	}
	address, err := netip.ParseAddr(strings.TrimSpace(string(body)))
	if len(body) > limit || err != nil || address.Zone() != "" {
		return netip.Addr{}, errors.New("сервис вернул некорректный IP-адрес")
	}
	address = address.Unmap()
	if !address.IsGlobalUnicast() || address.IsPrivate() {
		return netip.Addr{}, errors.New("сервис не вернул публичный IP-адрес")
	}
	return address, nil
}

func get(ctx context.Context, target *url.URL, timeout time.Duration) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	return performRequest(request, timeout)
}

func performRequest(request *http.Request, timeout time.Duration) (*http.Response, error) {
	request.Header.Set("Accept-Encoding", "identity")
	request.Header.Set("User-Agent", "VPS-Lens/"+version)
	client := http.Client{
		Timeout: timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return client.Do(request)
}

func checkResponse(response *http.Response, ranged bool) error {
	if response.StatusCode != http.StatusOK && !(ranged && response.StatusCode == http.StatusPartialContent) {
		return fmt.Errorf("сервер ответил HTTP %d", response.StatusCode)
	}
	if encoding := response.Header.Get("Content-Encoding"); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return errors.New("сервер вернул сжатый ответ")
	}
	return nil
}

func targetLabel(target *url.URL) string {
	return target.Scheme + "://" + target.Host + target.EscapedPath()
}

func errorMessage(err error) string {
	if errors.Is(err, context.Canceled) {
		return "проверка прервана"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "истекло время ожидания"
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "поток данных завершился раньше ожидаемого"
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err.Error() // Keep request query parameters out of reports.
	}
	return err.Error()
}
