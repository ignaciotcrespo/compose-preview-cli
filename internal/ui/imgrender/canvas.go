package imgrender

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"sync"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// CanvasTile owns a label row and an image viewport inside Bounds (terminal
// cells). The original PNG remains immutable and is never replaced in cache.
type CanvasTile struct {
	Bounds        image.Rectangle
	PNG           []byte
	Hash          [32]byte
	Label, Notice string
}

// Canvas memoizes a fitted, pixel-resolution presentation of a whole grid.
// iTerm2 receives one native image, including labels in stacked layouts, so
// later image placements cannot replace earlier columns or wipe their text.
type Canvas struct {
	key   [32]byte
	frame Frame
}

var canvasFont = sync.OnceValues(func() (*opentype.Font, error) { return opentype.Parse(gomono.TTF) })

func (c *Canvas) Compose(tiles []CanvasTile, geometry Geometry) (Frame, error) {
	var bounds image.Rectangle
	hasImage := false
	for _, tile := range tiles {
		bounds = bounds.Union(tile.Bounds)
		hasImage = hasImage || len(tile.PNG) > 0
	}
	if !hasImage || bounds.Empty() {
		return Frame{}, nil
	}
	// A raster size for fit presentation only. This does not report guessed
	// geometry to the presenter or enable 1:1 inspection without measurement.
	cw, ch := geometry.CellWidth, geometry.CellHeight
	if cw < 1 || ch < 1 {
		cw, ch = 8, 16
	}
	var descriptors []struct {
		Bounds        image.Rectangle
		Hash          [32]byte
		Present       bool
		Label, Notice string
	}
	for _, tile := range tiles {
		descriptors = append(descriptors, struct {
			Bounds        image.Rectangle
			Hash          [32]byte
			Present       bool
			Label, Notice string
		}{tile.Bounds, tile.Hash, len(tile.PNG) > 0, tile.Label, tile.Notice})
	}
	encoded, _ := json.Marshal([]any{bounds, cw, ch, descriptors})
	key := sha256.Sum256(encoded)
	if c.key == key && len(c.frame.PNG) > 0 {
		return c.frame, nil
	}
	canvas := image.NewNRGBA(image.Rect(0, 0, bounds.Dx()*cw, bounds.Dy()*ch))
	ttf, err := canvasFont()
	if err != nil {
		return Frame{}, err
	}
	face, err := opentype.NewFace(ttf, &opentype.FaceOptions{Size: min(float64(cw)/.6, float64(ch)*.85), DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return Frame{}, err
	}
	defer face.Close()
	pixels := func(rect image.Rectangle) image.Rectangle {
		return image.Rect((rect.Min.X-bounds.Min.X)*cw, (rect.Min.Y-bounds.Min.Y)*ch, (rect.Max.X-bounds.Min.X)*cw, (rect.Max.Y-bounds.Min.Y)*ch)
	}
	drawText := func(rect image.Rectangle, text string) {
		rect = pixels(rect).Intersect(canvas.Bounds())
		if rect.Empty() {
			return
		}
		metrics := face.Metrics()
		baseline := rect.Min.Y + (ch-(metrics.Ascent+metrics.Descent).Ceil())/2 + metrics.Ascent.Ceil()
		drawer := font.Drawer{Dst: canvas.SubImage(rect).(*image.NRGBA), Src: image.NewUniform(color.NRGBA{R: 205, G: 208, B: 212, A: 255}), Face: face, Dot: fixed.P(rect.Min.X, baseline)}
		drawer.DrawString(text)
	}
	g := Geometry{CellWidth: cw, CellHeight: ch}
	for _, tile := range tiles {
		label := tile.Bounds
		label.Max.Y = min(label.Max.Y, label.Min.Y+1)
		drawText(label, tile.Label)
		area := tile.Bounds
		area.Min.Y++
		if area.Empty() {
			continue
		}
		if len(tile.PNG) == 0 {
			drawText(area, tile.Notice)
			continue
		}
		img, err := png.Decode(bytes.NewReader(tile.PNG))
		if err != nil {
			return Frame{}, fmt.Errorf("decode grid image: %w", err)
		}
		layout := NewViewport().LayoutIn(img.Bounds().Size(), g, area)
		destination := image.Rect((layout.Column-bounds.Min.X)*cw, (layout.Row-bounds.Min.Y)*ch, (layout.Column-bounds.Min.X)*cw+layout.PixelWidth, (layout.Row-bounds.Min.Y)*ch+layout.PixelHeight)
		draw.CatmullRom.Scale(canvas, destination, img, img.Bounds(), draw.Over, nil)
	}
	var pngData bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&pngData, canvas); err != nil {
		return Frame{}, err
	}
	data := pngData.Bytes()
	// Use cell units on the wire so Retina preferences cannot enlarge this
	// canvas past its reserved terminal rectangle and scroll other previews away.
	frame := Frame{Active: true, PNG: data, Hash: FrameHash(data), Layout: Layout{Source: canvas.Bounds(), Column: bounds.Min.X, Row: bounds.Min.Y, Columns: bounds.Dx(), Rows: bounds.Dy()}}
	c.key, c.frame = key, frame
	return frame, nil
}
