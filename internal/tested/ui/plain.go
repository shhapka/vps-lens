package ui

import (
	"strings"

	"github.com/rivo/uniseg"
)

// The reference tables supply text. VPS Lens applies its own terminal styles.
func plain(s string) string { return s }

var Bold, Dim, Green, Red, Yellow, GradeColor = plain, plain, plain, plain, plain, plain

func VisibleLen(s string) int        { return uniseg.StringWidth(s) }
func Pad(s string, n int) string     { return s + strings.Repeat(" ", max(0, n-VisibleLen(s))) }
func PadLeft(s string, n int) string { return strings.Repeat(" ", max(0, n-VisibleLen(s))) + s }
