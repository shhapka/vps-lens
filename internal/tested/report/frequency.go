package report

import "fmt"

func freqDropLabel(drop float64) string {
	if drop >= 3 {
		return fmt.Sprintf("−%.1f%% drop", drop)
	}
	return "stable"
}
