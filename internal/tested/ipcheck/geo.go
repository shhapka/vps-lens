package ipcheck

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// geoSource queries one geolocation database for ip ("" = the caller's own address).
type geoSource struct {
	name string
	full bool // only in --full
	fn   func(ctx context.Context, ip string) Geo
}

// GeoSources are free, keyless geolocation endpoints that answered from Linux VPSes on
// 2026-11-28. They use different upstream databases (ipinfo, ip-api,
// ipwho.is, ipquery, MaxMind GeoLite via ifconfig.co, IP2Location, GeoJS, Cloudflare),
// which is the point: hosting IPs are often re-assigned and the databases disagree.
var GeoSources = []geoSource{
	{"ipinfo.io", false, geoIPInfo},
	{"ip-api.com", false, geoIPAPI},
	{"ipwho.is", false, geoIPWho},
	{"ipquery.io", false, geoIPQuery},
	{"maxmind (ifconfig.co)", false, geoIfconfig},
	{"ip2location.io", false, geoIP2Location},
	{"geojs.io", false, geoGeoJS},
	{"country.is", true, geoCountryIs},
}

func getJSON(ctx context.Context, url string, v any) error {
	r, err := fetch(ctx, url, reqOpt{headers: map[string]string{"Accept": "application/json"}})
	if err != nil {
		return err
	}
	if r.Status == 429 {
		return fmt.Errorf("rate limited")
	}
	if r.Status >= 400 {
		return fmt.Errorf("HTTP %d", r.Status)
	}
	if err := json.Unmarshal([]byte(r.Body), v); err != nil {
		return fmt.Errorf("bad json")
	}
	return nil
}

// ParseASN extracts 200954 from "AS200954 Some Org" / "AS200954" / "200954".
func ParseASN(s string) (int, string) {
	s = strings.TrimSpace(s)
	num, rest, _ := strings.Cut(s, " ")
	num = strings.TrimPrefix(strings.ToUpper(num), "AS")
	n, err := strconv.Atoi(num)
	if err != nil {
		return 0, s
	}
	return n, strings.TrimSpace(rest)
}

func bp(b bool) *bool { return &b }

func q(ip string) string {
	if ip == "" {
		return ""
	}
	return ip
}

func geoIPInfo(ctx context.Context, ip string) Geo {
	g := Geo{Source: "ipinfo.io"}
	var v struct {
		IP, City, Region, Country, Org, Hostname string
		Bogon                                    bool
	}
	u := "https://ipinfo.io/json"
	if ip != "" {
		u = "https://ipinfo.io/" + ip + "/json"
	}
	if err := getJSON(ctx, u, &v); err != nil {
		g.Error = err.Error()
		return g
	}
	g.IP, g.Country, g.Region, g.City = v.IP, v.Country, v.Region, v.City
	g.ASN, g.Org = ParseASN(v.Org)
	return g
}

func geoIPAPI(ctx context.Context, ip string) Geo {
	g := Geo{Source: "ip-api.com"}
	var v struct {
		Status, Message, CountryCode, RegionName, City, As, Org, Isp, Query string
		Hosting, Proxy, Mobile                                              bool
	}
	if err := getJSON(ctx, "http://ip-api.com/json/"+q(ip)+"?fields=status,message,countryCode,regionName,city,as,org,isp,hosting,proxy,mobile,query", &v); err != nil {
		g.Error = err.Error()
		return g
	}
	if v.Status != "success" {
		g.Error = nz(v.Message, "fail")
		return g
	}
	g.IP, g.Country, g.Region, g.City = v.Query, v.CountryCode, v.RegionName, v.City
	g.ASN, _ = ParseASN(v.As)
	g.Org = nz(v.Org, v.Isp)
	g.Hosting, g.Proxy = bp(v.Hosting), bp(v.Proxy)
	if v.Mobile {
		g.Type = "mobile"
	}
	return g
}

func geoIPWho(ctx context.Context, ip string) Geo {
	g := Geo{Source: "ipwho.is"}
	var v struct {
		IP          string `json:"ip"`
		Success     bool   `json:"success"`
		Message     string `json:"message"`
		CountryCode string `json:"country_code"`
		Region      string `json:"region"`
		City        string `json:"city"`
		Connection  struct {
			ASN int    `json:"asn"`
			Org string `json:"org"`
			ISP string `json:"isp"`
		} `json:"connection"`
	}
	if err := getJSON(ctx, "https://ipwho.is/"+q(ip), &v); err != nil {
		g.Error = err.Error()
		return g
	}
	if !v.Success {
		g.Error = nz(v.Message, "fail")
		return g
	}
	g.IP, g.Country, g.Region, g.City = v.IP, v.CountryCode, v.Region, v.City
	g.ASN, g.Org = v.Connection.ASN, nz(v.Connection.Org, v.Connection.ISP)
	return g
}

func geoIPQuery(ctx context.Context, ip string) Geo {
	g := Geo{Source: "ipquery.io"}
	var v struct {
		IP  string `json:"ip"`
		ISP struct {
			ASN string `json:"asn"`
			Org string `json:"org"`
		} `json:"isp"`
		Location struct {
			CountryCode string `json:"country_code"`
			State       string `json:"state"`
			City        string `json:"city"`
		} `json:"location"`
		Risk struct {
			Mobile     bool `json:"is_mobile"`
			VPN        bool `json:"is_vpn"`
			Tor        bool `json:"is_tor"`
			Proxy      bool `json:"is_proxy"`
			Datacenter bool `json:"is_datacenter"`
		} `json:"risk"`
	}
	u := "https://api.ipquery.io/?format=json"
	if ip != "" {
		u = "https://api.ipquery.io/" + ip + "?format=json"
	}
	if err := getJSON(ctx, u, &v); err != nil {
		g.Error = err.Error()
		return g
	}
	g.IP, g.Country, g.Region, g.City = v.IP, v.Location.CountryCode, v.Location.State, v.Location.City
	g.ASN, _ = ParseASN(v.ISP.ASN)
	g.Org = v.ISP.Org
	g.Hosting, g.VPN, g.Tor, g.Proxy = bp(v.Risk.Datacenter), bp(v.Risk.VPN), bp(v.Risk.Tor), bp(v.Risk.Proxy)
	if v.Risk.Mobile {
		g.Type = "mobile"
	}
	return g
}

func geoIfconfig(ctx context.Context, ip string) Geo {
	g := Geo{Source: "maxmind (ifconfig.co)"}
	var v struct {
		IP         string `json:"ip"`
		CountryISO string `json:"country_iso"`
		RegionName string `json:"region_name"`
		City       string `json:"city"`
		ASN        string `json:"asn"`
		ASNOrg     string `json:"asn_org"`
	}
	u := "https://ifconfig.co/json"
	if ip != "" {
		u += "?ip=" + ip
	}
	if err := getJSON(ctx, u, &v); err != nil {
		g.Error = err.Error()
		return g
	}
	g.IP, g.Country, g.Region, g.City = v.IP, v.CountryISO, v.RegionName, v.City
	g.ASN, _ = ParseASN(v.ASN)
	g.Org = v.ASNOrg
	return g
}

func geoIP2Location(ctx context.Context, ip string) Geo {
	g := Geo{Source: "ip2location.io"}
	var v struct {
		IP          string `json:"ip"`
		CountryCode string `json:"country_code"`
		RegionName  string `json:"region_name"`
		CityName    string `json:"city_name"`
		ASN         string `json:"asn"`
		AS          string `json:"as"`
		IsProxy     *bool  `json:"is_proxy"`
	}
	u := "https://api.ip2location.io/"
	if ip != "" {
		u += "?ip=" + ip
	}
	if err := getJSON(ctx, u, &v); err != nil {
		g.Error = err.Error()
		return g
	}
	g.IP, g.Country, g.Region, g.City = v.IP, v.CountryCode, v.RegionName, v.CityName
	g.ASN, _ = strconv.Atoi(v.ASN)
	g.Org, g.Proxy = v.AS, v.IsProxy
	return g
}

func geoGeoJS(ctx context.Context, ip string) Geo {
	g := Geo{Source: "geojs.io"}
	var v struct {
		IP          string `json:"ip"`
		CountryCode string `json:"country_code"`
		Region      string `json:"region"`
		City        string `json:"city"`
		ASN         int    `json:"asn"`
		OrgName     string `json:"organization_name"`
	}
	u := "https://get.geojs.io/v1/ip/geo.json"
	if ip != "" {
		u = "https://get.geojs.io/v1/ip/geo/" + ip + ".json"
	}
	if err := getJSON(ctx, u, &v); err != nil {
		g.Error = err.Error()
		return g
	}
	g.IP, g.Country, g.Region, g.City, g.ASN, g.Org = v.IP, v.CountryCode, v.Region, v.City, v.ASN, v.OrgName
	return g
}

func geoCountryIs(ctx context.Context, ip string) Geo {
	g := Geo{Source: "country.is"}
	var v struct {
		IP      string `json:"ip"`
		Country string `json:"country"`
	}
	if err := getJSON(ctx, "https://api.country.is/"+q(ip), &v); err != nil {
		g.Error = err.Error()
		return g
	}
	g.IP, g.Country = v.IP, v.Country
	return g
}

func nz(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Quick is a fast single-source lookup of the public IP, used for the host card
// at the top of the report (the full multi-database check runs later).
func Quick(ctx context.Context) Geo {
	c, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if g := geoIPInfo(c, ""); g.Error == "" && g.IP != "" {
		return g
	}
	return geoIPWho(c, "")
}
