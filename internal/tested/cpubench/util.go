package cpubench

import (
	"math"
	"strconv"
)

func mathPow(x, y float64) float64 { return math.Pow(x, y) }
func itoa(i int) string            { return strconv.Itoa(i) }
func ftoa(f float64) string        { return strconv.FormatFloat(f, 'f', 1, 64) }
