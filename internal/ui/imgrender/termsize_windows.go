package imgrender

import "io"

func terminalSize(w io.Writer) (int, int)  { g := TerminalGeometry(w); return g.Columns, g.Rows }
func terminalPixels(fd uintptr) (int, int) { return 0, 0 } // ask the terminal, not the console's font approximation
