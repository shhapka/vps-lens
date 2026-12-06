package netbench

// Mirrors are public speed-test endpoints verified live on 2026-11-28 from Linux VPSes
// in Warsaw (AS of 81.90.20.19) and Frankfurt: HTTP GET of a large file / Ookla
// "legacy HTTP" /download?size=N, and POST /upload where the server accepts it.
//
// Sources: the server lists of yabs.sh, bench.sh, bench.tlab.pw / speed.tlab.pw, the
// speedtest.net server directory and provider looking-glass pages. Dropped after the
// test: Leaseweb (IPv6-only now), most RU ISP Ookla nodes (refuse foreign clients),
// Hivelocity FRA (HTTP 500), MTS Moscow (HTTP 400 on the HTTP API).
//
// Loc groups alternatives in the same city: --full tests every reachable mirror;
// quick picks the nearest one plus one in the other macro-region.
var Mirrors = []Target{
	// Russia
	ookla("msk-procloud", "MSK", "Moscow", "RU", "RU", "speedtest.procloud.ru"),
	ookla("msk-fdc", "MSK", "Moscow", "RU", "RU", "speedtest.dme.fdcservers.net"),
	{ID: "msk-hostkey", Loc: "MSK", City: "Moscow", CC: "RU", Region: "RU", Host: "spd-rudp.hostkey.ru", Port: 80,
		DL: "http://spd-rudp.hostkey.ru/files/1000mb.bin"},
	{ID: "spb-selectel", Loc: "SPB", City: "St Petersburg", CC: "RU", Region: "RU", Host: "speedtest.selectel.ru", Port: 443,
		DL: "https://speedtest.selectel.ru/1GB"},

	// Europe
	ookla("fra-fdc", "FRA", "Frankfurt", "DE", "EU", "speedtest.fr8.fdcservers.net"),
	{ID: "fsn-hetzner", Loc: "FRA", City: "Falkenstein", CC: "DE", Region: "EU", Host: "fsn1-speed.hetzner.com", Port: 443,
		DL: "https://fsn1-speed.hetzner.com/1GB.bin"},
	ookla("ams-retn", "AMS", "Amsterdam", "NL", "EU", "speedtest-ams.retn.net.prod.hosts.ooklaserver.net"),
	ookla("ams-novoserve", "AMS", "Amsterdam", "NL", "EU", "speedtest.nl.novoserve.com"),
	{ID: "hel-hetzner", Loc: "HEL", City: "Helsinki", CC: "FI", Region: "EU", Host: "hel1-speed.hetzner.com", Port: 443,
		DL: "https://hel1-speed.hetzner.com/1GB.bin"},
	ookla("hel-telia", "HEL", "Helsinki", "FI", "EU", "speedtest.extra.telia.fi"),
	ookla("waw-orange", "WAW", "Warsaw", "PL", "EU", "war-o1.speedtest.orange.pl.prod.hosts.ooklaserver.net"),
	ookla("waw-fdc", "WAW", "Warsaw", "PL", "EU", "speedtest.war.fdcservers.net"),
	{ID: "lon-clouvider", Loc: "LON", City: "London", CC: "GB", Region: "EU", Host: "lon.speedtest.clouvider.net", Port: 443,
		DL: "https://lon.speedtest.clouvider.net/1g.bin"},
	ookla("lon-ukservers", "LON", "London", "GB", "EU", "speed-test.ukservers.com.prod.hosts.ooklaserver.net"),

	// USA / Asia
	{ID: "nyc-clouvider", Loc: "NYC", City: "New York", CC: "US", Region: "US", Host: "nyc.speedtest.clouvider.net", Port: 443,
		DL: "https://nyc.speedtest.clouvider.net/1g.bin"},
	{ID: "ash-hetzner", Loc: "ASH", City: "Ashburn", CC: "US", Region: "US", Host: "ash-speed.hetzner.com", Port: 443,
		DL: "https://ash-speed.hetzner.com/1GB.bin"},
	{ID: "sin-hetzner", Loc: "SIN", City: "Singapore", CC: "SG", Region: "AS", Host: "sin-speed.hetzner.com", Port: 443,
		DL: "https://sin-speed.hetzner.com/1GB.bin"},
	ookla("sin-simba", "SIN", "Singapore", "SG", "AS", "speedtest-sg1.simba.sg"),

	// Anycast (nearest Cloudflare PoP); __down is capped at ~25 MB per request.
	{ID: "cf-anycast", Loc: "CF", City: "Cloudflare (anycast)", CC: "--", Region: "ANY", Host: "speed.cloudflare.com", Port: 443,
		DL: "https://speed.cloudflare.com/__down?bytes=25000000", UL: "https://speed.cloudflare.com/__up", Anycast: true},
}

// ookla builds a target for an Ookla server's legacy HTTP API on :8080.
func ookla(id, loc, city, cc, region, host string) Target {
	base := "http://" + host + ":8080"
	return Target{ID: id, Loc: loc, City: city, CC: cc, Region: region, Host: host, Port: 8080,
		DL: base + "/download?size=100000000", UL: base + "/upload"}
}
