package ipcheck

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// serviceProbe asks one popular service which country it thinks we are in and whether it
// serves us. Endpoints and markers follow vernette/ipregion, xykt/IPQuality and
// lmc999/RegionRestrictionCheck (via bench.openode checker), re-verified live.
type serviceProbe struct {
	name string
	full bool
	fn   func(ctx context.Context) Service
}

// ServiceProbes run in quick (full=false) and --full.
var ServiceProbes = []serviceProbe{
	{"Google", false, svcGoogle},
	{"Google Search", false, svcGoogleSearch},
	{"YouTube", false, svcYouTube},
	{"YouTube CDN", false, svcYouTubeCDN},
	{"ChatGPT", false, svcChatGPT},
	{"OpenAI API", false, svcOpenAIAPI},
	{"Claude", false, svcClaude},
	{"Gemini", false, svcGemini},
	{"Netflix", false, svcNetflix},
	{"Spotify", false, svcSpotify},
	{"Instagram", false, svcInstagram},
	{"Cloudflare", false, svcCloudflare},
	{"Reddit", false, svcReddit},
	{"TikTok", true, svcTikTok},
	{"Twitch", true, svcTwitch},
	{"Apple", true, svcApple},
	{"Microsoft", true, svcMicrosoft},
	{"Steam", true, svcSteam},
	{"Ookla", true, svcOokla},
	{"JetBrains", true, svcJetBrains},
	{"Anthropic API", true, svcAnthropicAPI},
	{"Grok API", true, svcGrokAPI},
}

func errSvc(name string, err error) Service {
	return Service{Name: name, Status: "error", Detail: shortErr(err)}
}

func shortErr(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(s, "deadline exceeded"), strings.Contains(s, "timeout"):
		return "timeout"
	case strings.Contains(s, "connection reset"):
		return "connection reset"
	case strings.Contains(s, "connection refused"):
		return "connection refused"
	case strings.Contains(s, "no such host"):
		return "DNS: no such host"
	case strings.Contains(s, "EOF"):
		return "connection closed"
	}
	if i := strings.LastIndex(s, ": "); i >= 0 && len(s)-i < 60 {
		return s[i+2:]
	}
	if len(s) > 60 {
		s = s[:60]
	}
	return s
}

// regionFrom returns the first capture group of re in s, upper-cased.
func regionFrom(re *regexp.Regexp, s string) string {
	m := re.FindStringSubmatch(s)
	if len(m) < 2 {
		return ""
	}
	return strings.ToUpper(m[1])
}

func okRegion(name, region string, r *resp) Service {
	sv := Service{Name: name, Status: "ok", Region: region, Ms: round1(r.Ms)}
	if region == "" {
		sv.Detail = fmt.Sprintf("HTTP %d, region not reported", r.Status)
	}
	return sv
}

var reGoogleRegion = regexp.MustCompile(`name="region" value="([^"]*)"`)

func svcGoogle(ctx context.Context) Service {
	r, err := fetch(ctx, "https://accounts.google.com/v3/signin/identifier?flowName=GlifSetupAndroid", reqOpt{browser: true})
	if err != nil {
		return errSvc("Google", err)
	}
	return okRegion("Google", regionFrom(reGoogleRegion, r.Body), r)
}

func svcGoogleSearch(ctx context.Context) Service {
	r, err := fetch(ctx, "https://www.google.com/search?q=cats", reqOpt{browser: true, limit: 256 << 10})
	if err != nil {
		return errSvc("Google Search", err)
	}
	sv := Service{Name: "Google Search", Status: "ok", Ms: round1(r.Ms)}
	if strings.Contains(r.URL, "/sorry/") || r.Status == 429 {
		sv.Status, sv.Detail = "captcha", "redirected to /sorry/ (unusual traffic)"
	} else if r.Status >= 400 {
		sv.Status, sv.Detail = "blocked", fmt.Sprintf("HTTP %d", r.Status)
	}
	return sv
}

func svcYouTube(ctx context.Context) Service {
	r, err := fetch(ctx, "https://www.youtube.com/sw.js_data", reqOpt{})
	if err != nil {
		return errSvc("YouTube", err)
	}
	var v []any
	body := strings.TrimPrefix(strings.TrimSpace(r.Body), ")]}'")
	region := ""
	if json.Unmarshal([]byte(body), &v) == nil {
		// .[0][2][0][0][1]
		region, _ = dig(v, 0, 2, 0, 0, 1).(string)
	}
	sv := okRegion("YouTube", strings.ToUpper(region), r)
	if region == "" && r.Status >= 400 {
		sv.Status, sv.Detail = "blocked", fmt.Sprintf("HTTP %d", r.Status)
	}
	return sv
}

// dig walks nested []any by indices.
func dig(v any, idx ...int) any {
	for _, i := range idx {
		a, ok := v.([]any)
		if !ok || i >= len(a) {
			return nil
		}
		v = a[i]
	}
	return v
}

var (
	reYTNode     = regexp.MustCompile(`=> ([a-z0-9-]+)`)
	reGoogleNode = regexp.MustCompile(`^[a-z]{3}[0-9]`)
)

func svcYouTubeCDN(ctx context.Context) Service {
	r, err := fetch(ctx, "https://redirector.googlevideo.com/report_mapping?di=no", reqOpt{})
	if err != nil {
		return errSvc("YouTube CDN", err)
	}
	m := reYTNode.FindStringSubmatch(r.Body)
	sv := Service{Name: "YouTube CDN", Status: "ok", Ms: round1(r.Ms)}
	if len(m) < 2 {
		sv.Detail = "no node"
		return sv
	}
	sv.Detail = "edge " + m[1]
	if reGoogleNode.MatchString(m[1]) {
		sv.Detail += " (" + strings.ToUpper(m[1][:3]) + ")"
	} else {
		sv.Detail += " (ISP cache)"
	}
	return sv
}

func svcChatGPT(ctx context.Context) Service {
	r, err := fetch(ctx, "https://ios.chat.openai.com/", reqOpt{browser: true, limit: 64 << 10})
	if err != nil {
		return errSvc("ChatGPT", err)
	}
	sv := okRegion("ChatGPT", "", r)
	low := strings.ToLower(r.Body)
	switch {
	case strings.Contains(low, "unsupported_country"):
		sv.Status, sv.Detail = "unsupported", "unsupported country"
	case r.Status == 403 && strings.Contains(low, "vpn"):
		sv.Status, sv.Detail = "blocked", "VPN/proxy detected"
	}
	return sv
}

func svcOpenAIAPI(ctx context.Context) Service {
	r, err := fetch(ctx, "https://api.openai.com/v1/models", reqOpt{})
	if err != nil {
		return errSvc("OpenAI API", err)
	}
	sv := Service{Name: "OpenAI API", Status: "ok", Ms: round1(r.Ms)}
	if strings.Contains(r.Body, "unsupported_country_region_territory") {
		sv.Status, sv.Detail = "unsupported", "unsupported_country_region_territory"
	} else if r.Status == 401 {
		sv.Detail = "reachable (401 without key)"
	} else if r.Status == 403 {
		sv.Status, sv.Detail = "blocked", "HTTP 403"
	}
	return sv
}

func svcClaude(ctx context.Context) Service {
	r, err := fetch(ctx, "https://claude.ai/api/bootstrap", reqOpt{headers: map[string]string{
		"User-Agent":                "Claude com.anthropic.claude/1.261023.20 (Android 30) Claude/1.261023.20",
		"Anthropic-Client-Platform": "android"}})
	if err != nil {
		return errSvc("Claude", err)
	}
	var v struct {
		Statsig struct {
			User struct {
				Country string `json:"country"`
			} `json:"user"`
		} `json:"statsig"`
	}
	_ = json.Unmarshal([]byte(r.Body), &v)
	sv := okRegion("Claude", strings.ToUpper(v.Statsig.User.Country), r)
	if r.Status == 403 || strings.Contains(r.Body, "unavailable_region") || strings.Contains(r.Body, "app-unavailable-in-region") {
		sv.Status, sv.Detail = "unsupported", "not available in region"
	}
	return sv
}

func svcGemini(ctx context.Context) Service {
	r, err := fetch(ctx, "https://gemini.google.com/app", reqOpt{browser: true, limit: 512 << 10})
	if err != nil {
		return errSvc("Gemini", err)
	}
	sv := Service{Name: "Gemini", Status: "ok", Ms: round1(r.Ms)}
	switch {
	case strings.Contains(r.URL, "/faq") || strings.Contains(r.URL, "unsupported"):
		sv.Status, sv.Detail = "unsupported", "redirected to "+r.URL
	case r.Status >= 400:
		sv.Status, sv.Detail = "blocked", fmt.Sprintf("HTTP %d", r.Status)
	}
	return sv
}

func svcNetflix(ctx context.Context) Service {
	r, err := fetch(ctx, "https://api.fast.com/netflix/speedtest/v2?https=true&token=YXNkZmFzZGxmbnNkYWZoYXNkZmhrYWxm&urlCount=1", reqOpt{})
	if err != nil {
		return errSvc("Netflix", err)
	}
	var v struct {
		Client struct {
			Location struct {
				Country string `json:"country"`
			} `json:"location"`
		} `json:"client"`
		Targets []struct {
			URL string `json:"url"`
		} `json:"targets"`
	}
	_ = json.Unmarshal([]byte(r.Body), &v)
	sv := okRegion("Netflix", strings.ToUpper(v.Client.Location.Country), r)
	if r.Status == 403 {
		sv.Status, sv.Detail = "blocked", "fast.com API 403 (proxy/VPN?)"
	}
	if len(v.Targets) > 0 {
		if h := hostOf(v.Targets[0].URL); h != "" {
			sv.Detail = "OCA " + h
		}
	}
	// Non-original title: 404 means the catalogue is "originals only" (proxy-flagged or unsupported).
	if r2, err := fetch(ctx, "https://www.netflix.com/title/81280792", reqOpt{browser: true, limit: 64 << 10}); err == nil && sv.Status == "ok" {
		if r2.Status == 404 {
			sv.Status, sv.Detail = "unsupported", "originals only (licensed title 404)"
		} else if r2.Status == 403 {
			sv.Status, sv.Detail = "blocked", "www.netflix.com 403"
		}
	}
	return sv
}

func hostOf(u string) string {
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	h, _, _ := strings.Cut(u, "/")
	return h
}

func svcSpotify(ctx context.Context) Service {
	r, err := fetch(ctx, "https://www.spotify.com/signup", reqOpt{browser: true, limit: 512 << 10})
	if err != nil {
		return errSvc("Spotify", err)
	}
	return okRegion("Spotify", "", r)
}

func svcInstagram(ctx context.Context) Service {
	r, err := fetch(ctx, "https://www.instagram.com/", reqOpt{browser: true, limit: 512 << 10})
	if err != nil {
		return errSvc("Instagram", err)
	}
	sv := Service{Name: "Instagram", Status: "ok", Ms: round1(r.Ms)}
	switch {
	case r.Status == 429:
		sv.Status, sv.Detail = "captcha", "HTTP 429 (rate limited)"
	case strings.Contains(r.URL, "/challenge") || strings.Contains(r.URL, "/accounts/suspended"):
		sv.Status, sv.Detail = "captcha", "challenge"
	case r.Status >= 400:
		sv.Status, sv.Detail = "blocked", fmt.Sprintf("HTTP %d", r.Status)
	}
	return sv
}

func svcCloudflare(ctx context.Context) Service {
	r, err := fetch(ctx, "https://speed.cloudflare.com/meta", reqOpt{headers: map[string]string{"Referer": "https://speed.cloudflare.com"}})
	if err != nil {
		return errSvc("Cloudflare", err)
	}
	var v struct {
		Country string `json:"country"`
		Colo    struct {
			IATA string `json:"iata"`
			CC   string `json:"cca2"`
		} `json:"colo"`
	}
	_ = json.Unmarshal([]byte(r.Body), &v)
	sv := okRegion("Cloudflare", strings.ToUpper(v.Country), r)
	if v.Colo.IATA != "" {
		sv.Detail = "PoP " + v.Colo.IATA
		if v.Colo.CC != "" {
			sv.Detail += " (" + v.Colo.CC + ")"
		}
	}
	if r.Status == 403 {
		sv.Status, sv.Detail = "captcha", "HTTP 403 (challenge)"
	}
	return sv
}

var reReddit = regexp.MustCompile(`country code: ([A-Z]{2})`)

func svcReddit(ctx context.Context) Service {
	r, err := fetch(ctx, "https://www.reddit.com/api/v1/not-found", reqOpt{browser: true})
	if err != nil {
		return errSvc("Reddit", err)
	}
	sv := okRegion("Reddit", regionFrom(reReddit, r.Body), r)
	if r.Status == 403 {
		sv.Status, sv.Detail = "blocked", "HTTP 403 (network blocked)"
	}
	if sv.Region == "" && sv.Status == "ok" {
		sv.Detail = "reachable"
	}
	return sv
}

func svcTikTok(ctx context.Context) Service {
	r, err := fetch(ctx, "https://www.tiktok.com/api/v1/web-cookie-privacy/config?appId=1988", reqOpt{browser: true})
	if err != nil {
		return errSvc("TikTok", err)
	}
	var v struct {
		Body struct {
			AppProps struct {
				Region string `json:"region"`
			} `json:"appProps"`
		} `json:"body"`
	}
	_ = json.Unmarshal([]byte(r.Body), &v)
	return okRegion("TikTok", strings.ToUpper(v.Body.AppProps.Region), r)
}

func svcTwitch(ctx context.Context) Service {
	r, err := fetch(ctx, "https://www.twitch.tv/", reqOpt{browser: true, limit: 512 << 10})
	if err != nil {
		return errSvc("Twitch", err)
	}
	return okRegion("Twitch", "", r)
}

func svcApple(ctx context.Context) Service {
	r, err := fetch(ctx, "https://gspe1-ssl.ls.apple.com/pep/gcc", reqOpt{})
	if err != nil {
		return errSvc("Apple", err)
	}
	cc := strings.TrimSpace(r.Body)
	if len(cc) != 2 {
		cc = ""
	}
	return okRegion("Apple", strings.ToUpper(cc), r)
}

var reMS = regexp.MustCompile(`"sRequestCountry":"([^"]*)"`)

func svcMicrosoft(ctx context.Context) Service {
	r, err := fetch(ctx, "https://login.live.com", reqOpt{})
	if err != nil {
		return errSvc("Microsoft", err)
	}
	return okRegion("Microsoft", regionFrom(reMS, r.Body), r)
}

var reSteam = regexp.MustCompile(`steamCountry=([A-Za-z]{2})`)

func svcSteam(ctx context.Context) Service {
	r, err := fetch(ctx, "https://store.steampowered.com", reqOpt{limit: 64 << 10})
	if err != nil {
		return errSvc("Steam", err)
	}
	return okRegion("Steam", regionFrom(reSteam, strings.Join(r.Header.Values("Set-Cookie"), ";")), r)
}

func svcOokla(ctx context.Context) Service {
	r, err := fetch(ctx, "https://www.speedtest.net/api/js/config-sdk", reqOpt{})
	if err != nil {
		return errSvc("Ookla", err)
	}
	var v struct {
		Location struct {
			CountryCode string `json:"countryCode"`
		} `json:"location"`
	}
	_ = json.Unmarshal([]byte(r.Body), &v)
	return okRegion("Ookla", strings.ToUpper(v.Location.CountryCode), r)
}

func svcJetBrains(ctx context.Context) Service {
	r, err := fetch(ctx, "https://data.services.jetbrains.com/geo", reqOpt{})
	if err != nil {
		return errSvc("JetBrains", err)
	}
	var v struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal([]byte(r.Body), &v)
	return okRegion("JetBrains", strings.ToUpper(v.Code), r)
}

func apiMarker(ctx context.Context, name, url, marker string) Service {
	r, err := fetch(ctx, url, reqOpt{})
	if err != nil {
		return errSvc(name, err)
	}
	sv := Service{Name: name, Status: "ok", Ms: round1(r.Ms), Detail: fmt.Sprintf("reachable (HTTP %d)", r.Status)}
	if strings.Contains(r.Body, marker) {
		sv.Status, sv.Detail = "unsupported", marker
	}
	return sv
}

func svcAnthropicAPI(ctx context.Context) Service {
	return apiMarker(ctx, "Anthropic API", "https://api.anthropic.com/v1/models", "Request not allowed")
}

func svcGrokAPI(ctx context.Context) Service {
	return apiMarker(ctx, "Grok API", "https://api.x.ai/v1/models", "not available in your region")
}

func round1(x float64) float64 { return float64(int64(x*10+0.5)) / 10 }
