package ipcheck

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// BrowserUA is used for service probes: several services serve different pages to bots.
const BrowserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

type resp struct {
	Status int
	Body   string
	URL    string // final URL after redirects
	Header http.Header
	Ms     float64
}

func newClient(network string, follow bool) *http.Client {
	return dialClient(network, follow, &net.Dialer{Timeout: 6 * time.Second})
}

func dialClient(network string, follow bool, d *net.Dialer) *http.Client {
	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			return d.DialContext(ctx, network, addr)
		},
		TLSHandshakeTimeout:   6 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		ForceAttemptHTTP2:     true,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		MaxIdleConnsPerHost:   4,
	}
	c := &http.Client{Transport: tr, Timeout: 15 * time.Second}
	if !follow {
		c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	return c
}

var (
	client4        = newClient("tcp4", true)
	client4NoRedir = newClient("tcp4", false)
	client6        = newClient("tcp6", true)
	client6NoRedir = newClient("tcp6", false)
)

type ipv6RequestKey struct{}

type sourceRequestKey struct{}

type sourceConnection struct {
	network            string
	address            *net.TCPAddr
	follow, noRedirect *http.Client
}

// WithSource confines outbound TCP probes in the returned context to this address.
func WithSource(ctx context.Context, address netip.Addr) (context.Context, func()) {
	address = address.Unmap()
	network := "tcp4"
	if address.Is6() {
		network = "tcp6"
	}
	local := net.TCPAddrFromAddrPort(netip.AddrPortFrom(address, 0))
	dialer := &net.Dialer{Timeout: 6 * time.Second, LocalAddr: local}
	source := &sourceConnection{network, local, dialClient(network, true, dialer), dialClient(network, false, dialer)}
	return context.WithValue(ctx, sourceRequestKey{}, source), func() {
		source.follow.CloseIdleConnections()
		source.noRedirect.CloseIdleConnections()
	}
}

func DialFromSource(ctx context.Context, defaultNetwork, address string, timeout time.Duration) (net.Conn, error) {
	dialer := net.Dialer{Timeout: timeout}
	if source, ok := ctx.Value(sourceRequestKey{}).(*sourceConnection); ok {
		dialer.LocalAddr = source.address
		defaultNetwork = source.network
	}
	return dialer.DialContext(ctx, defaultNetwork, address)
}

func withIPv6(ctx context.Context, enabled bool) context.Context {
	return context.WithValue(ctx, ipv6RequestKey{}, enabled)
}

type reqOpt struct {
	method  string
	body    string
	headers map[string]string
	browser bool
	noRedir bool
	limit   int64
	v6      bool
}

func fetch(ctx context.Context, url string, o reqOpt) (*resp, error) {
	m := o.method
	if m == "" {
		m = http.MethodGet
	}
	var body io.Reader
	if o.body != "" {
		body = strings.NewReader(o.body)
	}
	req, err := http.NewRequestWithContext(ctx, m, url, body)
	if err != nil {
		return nil, err
	}
	if o.browser {
		req.Header.Set("User-Agent", BrowserUA)
		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	} else {
		req.Header.Set("User-Agent", "curl/8.5.0")
		req.Header.Set("Accept", "*/*")
	}
	for k, v := range o.headers {
		req.Header.Set(k, v)
	}
	c := requestClient(ctx, o)
	t := time.Now()
	r, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	lim := o.limit
	if lim == 0 {
		lim = 2 << 20
	}
	b, _ := io.ReadAll(io.LimitReader(r.Body, lim))
	return &resp{Status: r.StatusCode, Body: string(b), URL: r.Request.URL.String(), Header: r.Header, Ms: float64(time.Since(t).Microseconds()) / 1000}, nil
}

func requestClient(ctx context.Context, o reqOpt) *http.Client {
	if source, ok := ctx.Value(sourceRequestKey{}).(*sourceConnection); ok {
		if o.noRedir {
			return source.noRedirect
		}
		return source.follow
	}
	c := client4
	if o.noRedir {
		c = client4NoRedir
	}
	ipv6, _ := ctx.Value(ipv6RequestKey{}).(bool)
	if o.v6 || ipv6 {
		c = client6
		if o.noRedir {
			c = client6NoRedir
		}
	}
	return c
}

// ParseTrace parses Cloudflare /cdn-cgi/trace key=value output.
func ParseTrace(s string) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(s, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			m[k] = v
		}
	}
	return m
}
