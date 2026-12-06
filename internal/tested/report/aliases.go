package report

import (
	"github.com/shhapka/vps-lens/internal/tested/cpubench"
	"github.com/shhapka/vps-lens/internal/tested/disk"
	"github.com/shhapka/vps-lens/internal/tested/netbench"
)

type diskPhase = disk.Phase
type netResult = netbench.Result

func rates(ss []cpubench.Sample) []float64 {
	out := make([]float64, len(ss))
	for i, s := range ss {
		out[i] = s.Rate
	}
	return out
}

type pingT = netbench.Ping
