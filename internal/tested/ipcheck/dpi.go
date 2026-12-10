package ipcheck

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

// DPI probes, modelled on vernette/censorcheck and the "16 KB freeze" checks used for
// Russian TSPU: (1) TLS to sites known to be filtered by SNI, (2) bulk download from
// popular foreign hosting networks — TSPU lets ~14-20 KB through and then silently stalls
// the flow, (3) a real MTProto req_pq_multi handshake with Telegram DCs.

// SNITargets are domains commonly filtered by SNI in Russia (from censorcheck), plus controls.
var SNITargets = []string{
	"youtube.com", "discord.com", "instagram.com", "x.com", "facebook.com", "linkedin.com",
	"rutracker.org", "getoutline.org", "amnezia.org", "api.telegram.org", "github.com", "ya.ru",
}

// Tcp16Targets are large files on foreign hosting / CDN networks.
var Tcp16Targets = []struct{ Name, URL string }{
	{"Hetzner HEL", "https://hel1-speed.hetzner.com/1GB.bin"},
	{"Hetzner FSN", "https://fsn1-speed.hetzner.com/1GB.bin"},
	{"OVH", "https://proof.ovh.net/files/100Mb.dat"},
	{"Vultr FRA", "https://fra-de-ping.vultr.com/vultr.com.100MB.bin"},
	{"Scaleway", "https://scaleway.testdebit.info/100M.iso"},
	{"Cloudflare", "https://speed.cloudflare.com/__down?bytes=1000000"},
	{"Clouvider LON", "https://lon.speedtest.clouvider.net/1g.bin"},
	{"Hetzner ASH", "https://ash-speed.hetzner.com/1GB.bin"},
}

// TelegramDCs are production DC addresses.
var TelegramDCs = []struct {
	DC int
	IP string
}{{1, "149.154.175.50"}, {2, "149.154.167.51"}, {3, "149.154.175.100"}, {4, "149.154.167.91"}, {5, "91.108.56.130"}}

const tcp16Want = 64 << 10

// probeSNI: TCP connect then TLS handshake with the real SNI.
func probeSNI(ctx context.Context, host string) DPIProbe {
	p := DPIProbe{Name: host, Target: host + ":443", Kind: "sni"}
	t := time.Now()
	c, err := DialFromSource(ctx, "tcp4", host+":443", 5*time.Second)
	if err != nil {
		p.Status, p.Detail = "blocked", "TCP: "+shortErr(err)
		var de *net.DNSError
		if errors.As(err, &de) {
			p.Status, p.Detail = "error", "DNS: "+shortErr(err)
		}
		return p
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(6 * time.Second))
	tc := tls.Client(c, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}})
	if err := tc.HandshakeContext(ctx); err != nil {
		p.Status, p.Detail = "blocked", "TLS handshake "+shortErr(err)+" (SNI filter?)"
		p.Ms = round1(float64(time.Since(t).Microseconds()) / 1000)
		return p
	}
	p.Status = "ok"
	p.Ms = round1(float64(time.Since(t).Microseconds()) / 1000)
	return p
}

// probeTCP16 reads up to 64 KB; a flow that stalls after a handful of KB is the TSPU signature.
func probeTCP16(ctx context.Context, name, url string) DPIProbe {
	p := DPIProbe{Name: name, Target: hostOf(url), Kind: "tcp16"}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("User-Agent", "curl/8.5.0")
	req.Header.Set("Accept-Encoding", "identity")
	t := time.Now()
	r, err := requestClient(ctx, reqOpt{}).Do(req)
	if err != nil {
		p.Status, p.Detail = "error", shortErr(err)
		return p
	}
	defer r.Body.Close()
	if r.StatusCode >= 400 {
		p.Status, p.Detail = "error", fmt.Sprintf("HTTP %d", r.StatusCode)
		return p
	}
	buf := make([]byte, 16<<10)
	var n int64
	var rerr error
	for n < tcp16Want {
		k, err := r.Body.Read(buf)
		n += int64(k)
		if err != nil {
			rerr = err
			break
		}
	}
	p.Bytes = n
	p.Ms = round1(float64(time.Since(t).Microseconds()) / 1000)
	switch {
	case n >= tcp16Want || rerr == io.EOF:
		p.Status, p.Detail = "ok", fmt.Sprintf("%d KB in %.0f ms", n>>10, p.Ms)
	case n > 0:
		p.Status, p.Detail = "throttled", fmt.Sprintf("stalled after %d KB (%s)", n>>10, shortErr(rerr))
	default:
		p.Status, p.Detail = "blocked", "no data: "+shortErr(rerr)
	}
	return p
}

// probeMTProto performs an obfuscated2 + intermediate req_pq_multi exchange.
func probeMTProto(ctx context.Context, dc int, ip string) DPIProbe {
	p := DPIProbe{Name: fmt.Sprintf("Telegram DC%d", dc), Target: ip + ":443", Kind: "mtproto"}
	t := time.Now()
	ok, err := mtprotoPing(ctx, dc, ip+":443")
	p.Ms = round1(float64(time.Since(t).Microseconds()) / 1000)
	switch {
	case ok:
		p.Status = "ok"
	case err != nil:
		p.Status, p.Detail = "blocked", shortErr(err)
	default:
		p.Status, p.Detail = "blocked", "bad reply"
	}
	return p
}

// MTProtoHeader builds a random obfuscated2 init header for dc (exported for tests).
func MTProtoHeader(dc int) []byte {
	h := make([]byte, 64)
	for {
		_, _ = rand.Read(h)
		first := binary.LittleEndian.Uint32(h[0:4])
		if h[0] == 0xef || binary.LittleEndian.Uint32(h[4:8]) == 0 {
			continue
		}
		switch first {
		case 0x44414548, 0x54534f50, 0x20544547, 0x4954504f, 0xdddddddd, 0xeeeeeeee, 0x02010316:
			continue
		}
		break
	}
	copy(h[56:60], []byte{0xee, 0xee, 0xee, 0xee})
	binary.LittleEndian.PutUint16(h[60:62], uint16(dc))
	return h
}

func reverse(b []byte) []byte {
	out := make([]byte, len(b))
	for i := range b {
		out[i] = b[len(b)-1-i]
	}
	return out
}

func mtprotoPing(ctx context.Context, dc int, addr string) (bool, error) {
	h := MTProtoHeader(dc)
	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce)
	req := make([]byte, 0, 44)
	req = binary.LittleEndian.AppendUint32(req, 40) // intermediate frame length
	req = append(req, make([]byte, 8)...)           // auth_key_id = 0
	req = binary.LittleEndian.AppendUint64(req, uint64(time.Now().Unix())<<32)
	req = binary.LittleEndian.AppendUint32(req, 20)
	req = append(req, 0xf1, 0x8e, 0x7e, 0xbe) // req_pq_multi
	req = append(req, nonce...)

	encBlock, _ := aes.NewCipher(h[8:40])
	enc := cipher.NewCTR(encBlock, h[40:56])
	rev := reverse(h[8:56])
	decBlock, _ := aes.NewCipher(rev[0:32])
	dec := cipher.NewCTR(decBlock, rev[32:48])

	plain := append(append([]byte{}, h...), req...)
	sealed := make([]byte, len(plain))
	enc.XORKeyStream(sealed, plain)
	out := append(append([]byte{}, h[:56]...), sealed[56:]...)

	c, err := DialFromSource(ctx, "tcp4", addr, 5*time.Second)
	if err != nil {
		return false, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(6 * time.Second))
	if _, err := c.Write(out); err != nil {
		return false, err
	}
	reply := make([]byte, 44)
	if _, err := io.ReadFull(c, reply); err != nil {
		return false, err
	}
	pt := make([]byte, 44)
	dec.XORKeyStream(pt, reply)
	return binary.LittleEndian.Uint32(pt[24:28]) == 0x05162463 && string(pt[28:44]) == string(nonce), nil
}

// RunDPI runs all probes concurrently.
func RunDPI(ctx context.Context, reason string, full bool) *DPI {
	d := &DPI{Reason: reason}
	var mu sync.Mutex
	var wg sync.WaitGroup
	add := func(f func() DPIProbe) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := f()
			mu.Lock()
			d.Probes = append(d.Probes, p)
			mu.Unlock()
		}()
	}
	for _, h := range SNITargets {
		h := h
		add(func() DPIProbe { return probeSNI(ctx, h) })
	}
	for i, t := range Tcp16Targets {
		if !full && i >= 5 {
			break
		}
		t := t
		add(func() DPIProbe { return probeTCP16(ctx, t.Name, t.URL) })
	}
	if source, ok := ctx.Value(sourceRequestKey{}).(*sourceConnection); !ok || source.network == "tcp4" {
		for _, dc := range TelegramDCs {
			add(func() DPIProbe { return probeMTProto(ctx, dc.DC, dc.IP) })
		}
	}
	wg.Wait()
	order := map[string]int{"sni": 0, "tcp16": 1, "mtproto": 2}
	sortProbes(d.Probes, order)
	d.Verdict, d.Blocked, d.Total = DPIVerdict(d.Probes)
	return d
}

func sortProbes(ps []DPIProbe, order map[string]int) {
	for i := 1; i < len(ps); i++ {
		for j := i; j > 0; j-- {
			a, b := ps[j-1], ps[j]
			if order[a.Kind] > order[b.Kind] || (order[a.Kind] == order[b.Kind] && a.Name > b.Name) {
				ps[j-1], ps[j] = b, a
			}
		}
	}
}

// DPIVerdict summarizes probes: none, sni-filter, tcp16-freeze, telegram-blocked or mixed.
func DPIVerdict(ps []DPIProbe) (string, int, int) {
	kinds := map[string]bool{}
	blocked, total := 0, 0
	for _, p := range ps {
		if p.Status == "error" {
			continue
		}
		total++
		if p.Status == "blocked" || p.Status == "throttled" {
			blocked++
			switch {
			case p.Kind == "tcp16" && p.Status == "throttled":
				kinds["tcp16-freeze"] = true
			case p.Kind == "sni":
				kinds["sni-filter"] = true
			case p.Kind == "mtproto":
				kinds["telegram-blocked"] = true
			default:
				kinds["blocked"] = true
			}
		}
	}
	switch len(kinds) {
	case 0:
		return "none", blocked, total
	case 1:
		for k := range kinds {
			return k, blocked, total
		}
	}
	return "mixed", blocked, total
}
