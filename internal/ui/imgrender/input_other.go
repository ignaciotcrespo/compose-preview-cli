//go:build !windows

package imgrender

func prepareTerminalInput(fd uintptr) error { return nil }
