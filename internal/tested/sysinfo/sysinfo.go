// Package sysinfo collects host facts: CPU, memory, virtualization, kernel, network stack.
package sysinfo

import (
	"bufio"
	"context"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Info is the System section of the report.
type Info struct {
	Hostname     string   `json:"hostname,omitempty"`
	OS           string   `json:"os"`
	Kernel       string   `json:"kernel,omitempty"`
	Arch         string   `json:"arch"`
	CPUModel     string   `json:"cpu_model"`
	Cores        int      `json:"cores"`
	Threads      int      `json:"threads"`
	Sockets      int      `json:"sockets,omitempty"`
	BaseMHz      float64  `json:"base_mhz,omitempty"`
	MaxMHz       float64  `json:"max_mhz,omitempty"`
	CurMHz       float64  `json:"cur_mhz,omitempty"`
	CPUFlags     []string `json:"cpu_flags,omitempty"` // only the interesting ones (aes, avx2, ...)
	RAMBytes     uint64   `json:"ram_bytes"`
	RAMAvailable uint64   `json:"ram_available_bytes,omitempty"`
	SwapBytes    uint64   `json:"swap_bytes"`
	DiskBytes    uint64   `json:"root_disk_bytes,omitempty"` // filesystem holding "/"
	DiskFree     uint64   `json:"root_disk_free_bytes,omitempty"`
	Virt         string   `json:"virtualization"`
	VirtDetail   string   `json:"virtualization_detail,omitempty"`
	TCPCC        string   `json:"tcp_congestion_control,omitempty"`
	Qdisc        string   `json:"default_qdisc,omitempty"`
	IPv4         bool     `json:"ipv4"`
	IPv6         bool     `json:"ipv6"`
	UptimeSec    float64  `json:"uptime_sec,omitempty"`
	LoadAvg      string   `json:"loadavg,omitempty"`
}

// Collect gathers host info; it never fails, missing facts stay empty.
func Collect(ctx context.Context) *Info {
	in := &Info{Arch: runtime.GOARCH, Threads: runtime.NumCPU(), OS: runtime.GOOS}
	in.Hostname, _ = os.Hostname()
	collectOS(in)
	if in.Cores == 0 {
		in.Cores = in.Threads
	}
	if in.Virt == "" {
		in.Virt = "unknown"
	}
	in.DiskBytes, in.DiskFree = DiskUsage("/")
	in.IPv4, in.IPv6 = probeIP(ctx)
	return in
}

// probeIP checks real TCP reachability over v4 and v6 (connect to anycast DNS on 443/53).
func probeIP(ctx context.Context) (v4, v6 bool) {
	try := func(network string, addrs ...string) bool {
		for _, a := range addrs {
			d := net.Dialer{Timeout: 2500 * time.Millisecond}
			c, err := d.DialContext(ctx, network, a)
			if err == nil {
				c.Close()
				return true
			}
		}
		return false
	}
	ch4 := make(chan bool, 1)
	ch6 := make(chan bool, 1)
	go func() { ch4 <- try("tcp4", "1.1.1.1:443", "8.8.8.8:443", "77.88.8.8:53") }()
	go func() { ch6 <- try("tcp6", "[2606:4700:4700::1111]:443", "[2001:4860:4860::8888]:443") }()
	return <-ch4, <-ch6
}

// ---- parsers (OS independent so they can be unit-tested) ----

// ParseCPUInfo extracts model, logical/physical counts, MHz and interesting flags from /proc/cpuinfo.
func ParseCPUInfo(s string) (model string, cores, sockets int, mhz float64, flags []string) {
	type key struct{ phys, core string }
	physCores := map[key]bool{}
	socks := map[string]bool{}
	var phys string
	var mhzs []float64
	var flagLine string
	sc := bufio.NewScanner(strings.NewReader(s))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch k {
		case "model name", "Model Name", "cpu model":
			if model == "" {
				model = v
			}
		case "Hardware", "Model":
			if model == "" && v != "" {
				model = v
			}
		case "physical id":
			phys = v
			socks[v] = true
		case "core id":
			physCores[key{phys, v}] = true
		case "cpu MHz":
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				mhzs = append(mhzs, f)
			}
		case "flags", "Features":
			if flagLine == "" {
				flagLine = v
			}
		}
	}
	cores = len(physCores)
	sockets = len(socks)
	if len(mhzs) > 0 {
		var t float64
		for _, f := range mhzs {
			t += f
		}
		mhz = t / float64(len(mhzs))
	}
	want := map[string]bool{"aes": true, "avx": true, "avx2": true, "avx512f": true, "sha_ni": true, "sha2": true, "hypervisor": true, "vmx": true, "svm": true, "pmull": true, "asimd": true}
	for _, f := range strings.Fields(flagLine) {
		if want[f] {
			flags = append(flags, f)
		}
	}
	return
}

// ParseCPUInfoMHzPerCore extracts per-logical-CPU MHz values from /proc/cpuinfo.
func ParseCPUInfoMHzPerCore(s string) []float64 {
	var out []float64
	proc := -1
	sc := bufio.NewScanner(strings.NewReader(s))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch k {
		case "processor":
			if n, err := strconv.Atoi(v); err == nil && n >= 0 && n < 4096 {
				proc = n
			}
		case "cpu MHz":
			if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
				idx := proc
				if idx < 0 {
					idx = len(out)
				}
				if idx >= len(out) {
					grown := make([]float64, idx+1)
					copy(grown, out)
					out = grown
				}
				out[idx] = f
			}
		}
	}
	return out
}

// ParseMeminfo returns MemTotal, MemAvailable and SwapTotal in bytes.
func ParseMeminfo(s string) (total, avail, swap uint64) {
	sc := bufio.NewScanner(strings.NewReader(s))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		n, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			continue
		}
		n *= 1024
		switch f[0] {
		case "MemTotal:":
			total = n
		case "MemAvailable:":
			avail = n
		case "SwapTotal:":
			swap = n
		}
	}
	return
}

// ParseOSRelease returns PRETTY_NAME (or NAME VERSION) from /etc/os-release.
func ParseOSRelease(s string) string {
	vals := map[string]string{}
	for _, l := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if !ok {
			continue
		}
		vals[k] = strings.Trim(v, `"'`)
	}
	if p := vals["PRETTY_NAME"]; p != "" {
		return p
	}
	return strings.TrimSpace(vals["NAME"] + " " + vals["VERSION"])
}

// VirtInput is the evidence used by DetectVirt (gathered from /proc, /sys, files).
type VirtInput struct {
	SysVendor, ProductName, BoardVendor, BiosVendor string
	HypervisorFlag                                  bool
	HypervisorType                                  string // /sys/hypervisor/type
	Container                                       string // systemd container= / env
	HasVZ, HasBC, HasDockerEnv, HasXenCaps, WSL     bool
	CgroupHint                                      string
}

// DetectVirt classifies the platform. Returns short kind and a detail string.
func DetectVirt(v VirtInput) (string, string) {
	c := strings.ToLower(v.Container)
	switch {
	case v.HasVZ && !v.HasBC:
		return "OpenVZ", "container (/proc/vz)"
	case c == "lxc" || c == "lxc-libvirt" || strings.Contains(v.CgroupHint, "lxc"):
		return "LXC", "container"
	case c == "docker" || c == "podman" || v.HasDockerEnv || strings.Contains(v.CgroupHint, "docker"):
		return "Docker", "container"
	case c == "systemd-nspawn":
		return "nspawn", "container"
	case c != "" && c != "none":
		return "container", c
	case v.WSL:
		return "WSL", "Hyper-V"
	}
	dmi := strings.ToLower(strings.Join([]string{v.SysVendor, v.ProductName, v.BoardVendor, v.BiosVendor}, " "))
	detail := strings.TrimSpace(strings.Join(nonEmpty(v.SysVendor, v.ProductName), " "))
	switch {
	case strings.Contains(dmi, "kvm"), strings.Contains(dmi, "qemu"), strings.Contains(dmi, "bochs"), strings.Contains(dmi, "openstack"), strings.Contains(dmi, "nutanix"), strings.Contains(dmi, "red hat"), strings.Contains(dmi, "proxmox"), strings.Contains(dmi, "digitalocean"), strings.Contains(dmi, "hetzner"), strings.Contains(dmi, "vultr"), strings.Contains(dmi, "linode"), strings.Contains(dmi, "akamai"), strings.Contains(dmi, "google compute"), strings.Contains(dmi, "ovh"), strings.Contains(dmi, "scaleway"), strings.Contains(dmi, "oracle"):
		return "KVM", detail
	case strings.Contains(dmi, "amazon ec2"):
		return "KVM", "AWS Nitro " + detail
	case strings.Contains(dmi, "vmware"):
		return "VMware", detail
	case strings.Contains(dmi, "virtualbox"), strings.Contains(dmi, "innotek"):
		return "VirtualBox", detail
	case strings.Contains(dmi, "microsoft"):
		return "Hyper-V", detail
	case strings.Contains(dmi, "xen"), v.HypervisorType == "xen", v.HasXenCaps:
		return "Xen", detail
	case strings.Contains(dmi, "parallels"):
		return "Parallels", detail
	case strings.Contains(dmi, "apple virtualization"):
		return "Apple VZ", detail
	}
	if v.HypervisorFlag {
		return "VM", strings.TrimSpace("hypervisor flag " + detail)
	}
	if detail == "" {
		return "unknown", ""
	}
	return "bare metal", detail
}

func nonEmpty(xs ...string) []string {
	var out []string
	for _, x := range xs {
		x = strings.TrimSpace(x)
		if x != "" && !strings.EqualFold(x, "to be filled by o.e.m.") && !strings.EqualFold(x, "default string") {
			out = append(out, x)
		}
	}
	return out
}

func readTrim(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func khzFile(p string) float64 {
	if v, err := strconv.ParseFloat(readTrim(p), 64); err == nil && v > 0 {
		return v / 1000
	}
	return 0
}
