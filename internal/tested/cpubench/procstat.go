package cpubench

import (
	"os"
	"strconv"
	"strings"
)

// CPUTimes is the aggregate "cpu" line of /proc/stat (jiffies).
type CPUTimes struct {
	User, Nice, System, Idle, IOWait, IRQ, SoftIRQ, Steal uint64
	OK                                                    bool
}

// Total jiffies (guest time is already folded into user/nice).
func (c CPUTimes) Total() uint64 {
	return c.User + c.Nice + c.System + c.Idle + c.IOWait + c.IRQ + c.SoftIRQ + c.Steal
}

// ParseProcStat parses the first "cpu " line of /proc/stat content.
func ParseProcStat(s string) CPUTimes {
	for _, l := range strings.Split(s, "\n") {
		if !strings.HasPrefix(l, "cpu ") {
			continue
		}
		f := strings.Fields(l)[1:]
		v := make([]uint64, 8)
		for i := 0; i < len(f) && i < 8; i++ {
			v[i], _ = strconv.ParseUint(f[i], 10, 64)
		}
		return CPUTimes{v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7], true}
	}
	return CPUTimes{}
}

// ReadTimes reads /proc/stat (zero/!OK on non-Linux).
func ReadTimes() CPUTimes {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return CPUTimes{}
	}
	return ParseProcStat(string(b))
}

// Usage is the delta between two samples in percent of total CPU time.
type Usage struct {
	Steal, Busy, IOWait float64
	OK                  bool
}

// Delta computes steal/busy/iowait percentages between a and b.
func Delta(a, b CPUTimes) Usage {
	if !a.OK || !b.OK || b.Total() <= a.Total() {
		return Usage{}
	}
	dt := float64(b.Total() - a.Total())
	idle := float64((b.Idle - a.Idle) + (b.IOWait - a.IOWait))
	return Usage{
		Steal:  float64(b.Steal-a.Steal) / dt * 100,
		Busy:   (dt - idle - float64(b.Steal-a.Steal)) / dt * 100,
		IOWait: float64(b.IOWait-a.IOWait) / dt * 100,
		OK:     true,
	}
}
