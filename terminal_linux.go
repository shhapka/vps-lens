package main

import (
	"io"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

func reportDisplay(out io.Writer) textDisplay {
	display := textDisplay{width: 80}
	file, ok := out.(*os.File)
	if !ok {
		return display
	}
	var size struct{ rows, columns, xpixels, ypixels uint16 }
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, file.Fd(), syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&size)))
	if errno != 0 {
		return display
	}
	display.terminal = true
	if size.columns > 0 {
		// Leave the last cell empty so the terminal does not wrap the right border.
		display.width = max(1, min(int(size.columns)-1, 110))
	}
	display.panels = display.width >= 32 && os.Getenv("TERM") != "dumb"
	display.color = display.panels && os.Getenv("NO_COLOR") == ""
	colorTerm := strings.ToLower(os.Getenv("COLORTERM"))
	display.trueColor = display.color && (colorTerm == "truecolor" || colorTerm == "24bit")
	display.color256 = display.color && strings.Contains(os.Getenv("TERM"), "256color")
	return display
}
