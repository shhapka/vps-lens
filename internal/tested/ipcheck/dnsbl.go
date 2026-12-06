package ipcheck

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

// Zone is a DNS blacklist.
type Zone struct {
	Name  string
	Major bool // listing materially hurts mail/reputation
	Full  bool // only in --full
}

// Zones checked. Spamhaus refuses big public resolvers (answers 127.255.255.x) — those are reported as refused.
var Zones = []Zone{
	{"zen.spamhaus.org", true, false},
	{"bl.spamcop.net", true, false},
	{"b.barracudacentral.org", true, false},
	{"dnsbl-1.uceprotect.net", false, false},
	{"psbl.surriel.com", false, false},
	{"bl.mailspike.net", false, false},
	{"ix.dnsbl.manitu.net", false, false},
	{"dnsbl.dronebl.org", true, false},
	{"bl.blocklist.de", false, false},
	{"all.s5h.net", false, false},
	{"dnsbl.spfbl.net", false, false},
	{"rbl.interserver.net", false, false},
	{"spam.dnsbl.anonmails.de", false, true},
	{"dnsbl-2.uceprotect.net", false, true},
	{"dnsbl-3.uceprotect.net", false, true},
	{"db.wpbl.info", false, true},
	{"bl.nordspam.com", false, true},
	{"spam.spamrats.com", false, true},
	{"noptr.spamrats.com", false, true},
	{"truncate.gbudb.net", false, true},
	{"bl.0spam.org", false, true},
	{"dnsbl.zapbl.net", false, true},
	{"z.mailspike.net", false, true},
	{"tor.dan.me.uk", false, true},
}

// ReverseIPv4 turns 1.2.3.4 into 4.3.2.1.
func ReverseIPv4(ip string) (string, bool) {
	p := net.ParseIP(ip).To4()
	if p == nil {
		return "", false
	}
	return fmt.Sprintf("%d.%d.%d.%d", p[3], p[2], p[1], p[0]), true
}

// ClassifyAnswer decides if a DNSBL A-record means "listed", "refused" (resolver blocked / quota) or "ignore".
func ClassifyAnswer(zone string, addrs []string) string {
	listed := false
	for _, a := range addrs {
		switch {
		case strings.HasPrefix(a, "127.255.255."):
			return "refused" // Spamhaus: public resolver / quota exceeded / typo
		case strings.HasPrefix(a, "127."):
			listed = true
		}
	}
	if listed {
		return "listed"
	}
	return "ignore"
}

// CheckDNSBL looks the IPv4 up in all zones concurrently.
func CheckDNSBL(ctx context.Context, ip string, full bool) *DNSBL {
	rev, ok := ReverseIPv4(ip)
	if !ok {
		return nil
	}
	out := &DNSBL{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	r := &net.Resolver{}
	for _, z := range Zones {
		if z.Full && !full {
			continue
		}
		wg.Add(1)
		go func(z Zone) {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			addrs, err := r.LookupHost(c, rev+"."+z.Name)
			mu.Lock()
			defer mu.Unlock()
			out.Checked++
			if err != nil {
				var de *net.DNSError
				if e, ok := err.(*net.DNSError); ok {
					de = e
				}
				if de != nil && de.IsNotFound {
					return
				}
				out.Errors++
				return
			}
			switch ClassifyAnswer(z.Name, addrs) {
			case "listed":
				out.Listed = append(out.Listed, DNSBLHit{Zone: z.Name, Answer: strings.Join(addrs, ","), Major: z.Major})
			case "refused":
				out.Refused = append(out.Refused, z.Name)
				out.Checked--
			}
		}(z)
	}
	wg.Wait()
	return out
}
