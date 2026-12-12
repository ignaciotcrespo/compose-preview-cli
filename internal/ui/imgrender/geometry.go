package imgrender

import (
	"github.com/charmbracelet/x/term"
	"io"
)

// TerminalGeometry reports actual cell counts on every supported OS and pixel
// dimensions where the OS provides them. The viewer can query missing pixels.
func TerminalGeometry(w io.Writer) Geometry {
	f, ok := w.(interface{ Fd() uintptr })
	if !ok {
		return Geometry{Columns: 80, Rows: 24}
	}
	cols, rows, err := term.GetSize(f.Fd())
	if err != nil || cols < 1 || rows < 1 {
		cols, rows = 80, 24
	}
	pw, ph := terminalPixels(f.Fd())
	g := Geometry{Columns: cols, Rows: rows}
	if pw >= cols && ph >= rows {
		g.CellWidth = pw / cols
		g.CellHeight = ph / rows
	}
	return g
}
func TerminalOutput(w io.Writer) bool {
	f, ok := w.(interface{ Fd() uintptr })
	return ok && term.IsTerminal(f.Fd())
}
