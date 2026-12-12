package imgrender

import (
	"image"
	"math"
)

// Geometry is measured in terminal cells and physical pixels. Zero cell pixel
// dimensions mean that 1:1 inspection is unavailable, rather than guessed.
type Geometry struct{ Columns, Rows, CellWidth, CellHeight int }

func (g Geometry) PixelsKnown() bool { return g.CellWidth > 0 && g.CellHeight > 0 }

type Viewport struct {
	Fit   bool
	Scale float64
	X, Y  float64
}

func NewViewport() Viewport { return Viewport{Fit: true, Scale: 1} }

type Layout struct {
	Source                     image.Rectangle
	Column, Row, Columns, Rows int
	PixelWidth, PixelHeight    int
	Scale                      float64
}

// LayoutIn fits a viewport inside an absolute terminal-cell rectangle. Image
// placement and cleanup use the same bounds as the text pane around it.
func (v Viewport) LayoutIn(source image.Point, g Geometry, bounds image.Rectangle) Layout {
	if bounds.Empty() {
		return Layout{}
	}
	g.Columns, g.Rows = bounds.Dx(), bounds.Dy()
	l := v.Layout(source, g)
	l.Column += bounds.Min.X
	l.Row += bounds.Min.Y - 1
	return l
}

func (v Viewport) Layout(source image.Point, g Geometry) Layout {
	if source.X < 1 || source.Y < 1 || g.Columns < 1 || g.Rows < 1 {
		return Layout{}
	}
	cw, ch := g.CellWidth, g.CellHeight
	if cw < 1 || ch < 1 {
		cw, ch = 1, 2
	} // text thumbnails only; never claim pixel geometry
	if v.Fit && !g.PixelsKnown() {
		return Layout{Source: image.Rect(0, 0, source.X, source.Y), Row: 1, Columns: g.Columns, Rows: g.Rows}
	}
	width, height := g.Columns*cw, g.Rows*ch
	scale := v.Scale
	if v.Fit {
		scale = math.Min(1, math.Min(float64(width)/float64(source.X), float64(height)/float64(source.Y)))
	}
	if !v.Fit {
		scale = math.Max(.05, math.Min(16, scale))
	}
	sw := min(source.X, max(1, int(math.Floor(float64(width)/scale))))
	sh := min(source.Y, max(1, int(math.Floor(float64(height)/scale))))
	if v.Fit {
		sw, sh = source.X, source.Y
	}
	x := min(source.X-sw, max(0, int(v.X)))
	y := min(source.Y-sh, max(0, int(v.Y)))
	if v.Fit {
		x, y = 0, 0
	}
	pw, ph := min(width, max(1, int(math.Round(float64(sw)*scale)))), min(height, max(1, int(math.Round(float64(sh)*scale))))
	cols, rows := (pw+cw-1)/cw, (ph+ch-1)/ch
	return Layout{Source: image.Rect(x, y, x+sw, y+sh), Column: (g.Columns - cols) / 2, Row: 1 + (g.Rows-rows)/2, Columns: cols, Rows: rows, PixelWidth: pw, PixelHeight: ph, Scale: scale}
}
func (v *Viewport) Zoom(factor float64, source image.Point, g Geometry) {
	old := v.Layout(source, g)
	v.Fit = false
	v.Scale = math.Max(.05, math.Min(16, old.Scale*factor))
	next := v.Layout(source, g)
	v.X = float64(old.Source.Min.X) + float64(old.Source.Dx()-next.Source.Dx())/2
	v.Y = float64(old.Source.Min.Y) + float64(old.Source.Dy()-next.Source.Dy())/2
	v.Clamp(source, g)
}
func (v *Viewport) Pan(dx, dy float64, source image.Point, g Geometry) {
	v.Fit = false
	v.X += dx
	v.Y += dy
	v.Clamp(source, g)
}
func (v *Viewport) Clamp(source image.Point, g Geometry) {
	l := v.Layout(source, g)
	v.X = float64(l.Source.Min.X)
	v.Y = float64(l.Source.Min.Y)
}
