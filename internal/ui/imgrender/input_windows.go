package imgrender

import "golang.org/x/sys/windows"

func prepareTerminalInput(fd uintptr) error {
	var mode uint32
	handle := windows.Handle(fd)
	if err := windows.GetConsoleMode(handle, &mode); err != nil {
		return err
	}
	mode |= windows.ENABLE_VIRTUAL_TERMINAL_INPUT | windows.ENABLE_EXTENDED_FLAGS | windows.ENABLE_MOUSE_INPUT
	mode &^= windows.ENABLE_QUICK_EDIT_MODE
	return windows.SetConsoleMode(handle, mode)
}
