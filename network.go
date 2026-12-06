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
)

const (
	defaultNetworkURL = "https://speed.cloudflare.com/__down?bytes=8388608"
	defaultIPURL      = "https://api64.ipify.org/"
	networkTestBytes  = 8 << 20
	networkTimeout    = 12 * time.Second
	ipTimeout         = 5 * time.Second
)

type networkResult struct {
	Target     string   `json:"target"`
	ResponseMS *float64 `json:"time_to_headers_ms,omitempty"`
	Download   *sample  `json:"download,omitempty"`
	Error      string   `json:"error,omitempty"`
}

type ipResult struct {
	Target  string `json:"target"`
	Address string `json:"address,omitempty"`
	Family  string `json:"family,omitempty"`
	Error   string `json:"error,omitempty"`
}

func checkNetwork(ctx context.Context, target *url.URL) networkResult {
	result := networkResult{Target: targetLabel(target)}
	started := time.Now()
	response, err := get(ctx, target, networkTimeout)
	if err != nil {
		result.Error = errorMessage(err)
		return result
	}
	defer response.Body.Close()
	responseTime := milliseconds(time.Since(started))
	result.ResponseMS = &responseTime
	if err := checkResponse(response); err != nil {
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
	result := ipResult{Target: targetLabel(target)}
	address, err := fetchIP(ctx, target)
	if err != nil {
		result.Error = errorMessage(err)
		return result
	}
	result.Address = address.String()
	result.Family = "IPv6"
	if address.Is4() {
		result.Family = "IPv4"
	}
	return result
}

func fetchIP(ctx context.Context, target *url.URL) (netip.Addr, error) {
	response, err := get(ctx, target, ipTimeout)
	if err != nil {
		return netip.Addr{}, err
	}
	defer response.Body.Close()
	if err := checkResponse(response); err != nil {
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

func checkResponse(response *http.Response) error {
	if response.StatusCode != http.StatusOK {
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
