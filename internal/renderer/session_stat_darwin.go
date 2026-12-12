//go:build darwin

package renderer

import (
	"os"
	"syscall"
)

func sessionChangeTime(info os.FileInfo) int64 {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return stat.Ctimespec.Sec*1e9 + stat.Ctimespec.Nsec
	}
	return 0
}
