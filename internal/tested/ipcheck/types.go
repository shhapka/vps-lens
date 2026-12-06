// Package ipcheck evaluates the public IP: ASN/org, geolocation agreement between databases,
// hosting/proxy flags, DNSBL listings, which region popular services detect, and DPI symptoms.
package ipcheck

// Geo is one geolocation database answer.
type Geo struct {
	Source  string `json:"source"`
	IP      string `json:"ip,omitempty"`
	Country string `json:"country,omitempty"` // ISO 3166-1 alpha-2
	Region  string `json:"region,omitempty"`
	City    string `json:"city,omitempty"`
	ASN     int    `json:"asn,omitempty"`
	Org     string `json:"org,omitempty"`
	Type    string `json:"type,omitempty"` // hosting, isp, business, ...
	Hosting *bool  `json:"hosting,omitempty"`
	Proxy   *bool  `json:"proxy,omitempty"`
	VPN     *bool  `json:"vpn,omitempty"`
	Tor     *bool  `json:"tor,omitempty"`
	Abuser  *bool  `json:"abuser,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Service is the outcome of probing one popular service.
type Service struct {
	Name   string  `json:"name"`
	Status string  `json:"status"` // ok, blocked, unsupported, captcha, error
	Region string  `json:"region,omitempty"`
	Detail string  `json:"detail,omitempty"`
	Ms     float64 `json:"ms,omitempty"`
}

// DNSBLHit is a positive listing.
type DNSBLHit struct {
	Zone   string `json:"zone"`
	Answer string `json:"answer"`
	Major  bool   `json:"major"`
}

// DNSBL summarizes blacklist lookups.
type DNSBL struct {
	Checked int        `json:"checked"`
	Listed  []DNSBLHit `json:"listed"`
	Refused []string   `json:"refused,omitempty"` // zones that refused our resolver (e.g. Spamhaus via public DNS)
	Errors  int        `json:"errors"`
}

// DTIH summarizes Kinetio DTIH (dtih.kinetio.cc) reputation for the IP, its /24, and its ASN.
type DTIH struct {
	TotalEntries  int            `json:"total_entries,omitempty"`
	Listed        bool           `json:"listed"`
	MatchNetwork  string         `json:"match_network,omitempty"`
	MatchRung     string         `json:"match_rung,omitempty"`
	AttackTypes   []string       `json:"attack_types,omitempty"`
	Subnet24      string         `json:"subnet24,omitempty"`
	Subnet24Hits  int            `json:"subnet24_hits,omitempty"`
	Subnet24Types map[string]int `json:"subnet24_types,omitempty"`
	ASN           int            `json:"asn,omitempty"`
	ASNPrefixes   int            `json:"asn_prefixes,omitempty"`
	ASNHits       int            `json:"asn_hits,omitempty"`
	ASNTypes      map[string]int `json:"asn_types,omitempty"`
	ASNSample     []string       `json:"asn_sample,omitempty"`
	Error         string         `json:"error,omitempty"`
}

// DPIProbe is a single DPI/censorship probe.
type DPIProbe struct {
	Name   string  `json:"name"`
	Target string  `json:"target"`
	Kind   string  `json:"kind"`   // tcp16, sni, http
	Status string  `json:"status"` // ok, blocked, throttled, error
	Bytes  int64   `json:"bytes,omitempty"`
	Detail string  `json:"detail,omitempty"`
	Ms     float64 `json:"ms,omitempty"`
}

// DPI is the censorship / DPI section.
type DPI struct {
	Reason  string     `json:"reason"` // why it ran: ru-ip, flag
	Probes  []DPIProbe `json:"probes"`
	Verdict string     `json:"verdict"` // none, tcp16-freeze, sni-filter, mixed
	Blocked int        `json:"blocked"`
	Total   int        `json:"total"`
}

// Result is the IP section.
type Result struct {
	IPv4      string         `json:"ipv4,omitempty"`
	IPv6      string         `json:"ipv6,omitempty"`
	ASN       int            `json:"asn,omitempty"`
	Org       string         `json:"org,omitempty"`
	RDNS      string         `json:"rdns,omitempty"`
	Country   string         `json:"country,omitempty"` // consensus of geo databases
	Countries map[string]int `json:"countries,omitempty"`
	Mismatch  bool           `json:"geo_mismatch"`
	Hosting   bool           `json:"hosting"`
	Flags     []string       `json:"flags,omitempty"` // proxy, vpn, tor, abuser
	Geo       []Geo          `json:"geo"`
	Services  []Service      `json:"services"`
	DNSBL     *DNSBL         `json:"dnsbl,omitempty"`
	DTIH      *DTIH          `json:"dtih,omitempty"`
	DPI       *DPI           `json:"dpi,omitempty"`
	Score     int            `json:"score"`
	Notes     []string       `json:"notes,omitempty"`
}
