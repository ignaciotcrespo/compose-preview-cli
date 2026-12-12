//go:build !windows

package imgrender

import (
	"io"
	"syscall"
	"unsafe"
)

func terminalSize(w io.Writer) (int, int) { g := TerminalGeometry(w); return g.Columns, g.Rows }
func terminalPixels(fd uintptr) (int, int) {
	var ws struct{ Row, Col, Xpixel, Ypixel uint16 }
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(syscall.TIOCGWINSZ), uintptr(unsafe.Pointer(&ws)))
	if errno != 0 {
		return 0, 0
	}
	return int(ws.Xpixel), int(ws.Ypixel)
}
