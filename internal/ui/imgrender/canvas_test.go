package imgrender

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"regexp"
	"strings"
	"testing"
)

func canvasPNG(t *testing.T, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 120, 240))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func TestCanvasPayloadIncludesEveryPreviewAtItsFittedPosition(t *testing.T) {
	colors := []color.NRGBA{{R: 255, A: 255}, {G: 255, A: 255}, {B: 255, A: 255}}
	geometry := Geometry{Columns: 120, Rows: 40, CellWidth: 8, CellHeight: 16}
	var canvas Canvas
	for _, stacked := range []bool{false, true} {
		var tiles []CanvasTile
		for i, c := range colors {
			bounds := image.Rect(i*40, 2, (i+1)*40, 38)
			if stacked {
				bounds = image.Rect(0, 2+i*12, 120, 2+(i+1)*12)
			}
			data := canvasPNG(t, c)
			tiles = append(tiles, CanvasTile{Bounds: bounds, PNG: data, Hash: FrameHash(data), Label: []string{"Compact", "Phone", "Tablet"}[i]})
		}
		frame, err := canvas.Compose(tiles, geometry)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		d := testDisplay(&out, GraphicsITerm)
		d.SetFrame(frame)
		d.Write([]byte(d.FrameMarker() + "grid"))
		matches := regexp.MustCompile(`\x1b\]1337;File=([^:]+):([^\x07]+)\x07`).FindAllStringSubmatch(out.String(), -1)
		if len(matches) != 1 {
			t.Fatal("grid was sent as independently replaceable images")
		}
		if strings.Contains(matches[0][1], "px") {
			t.Fatal("canvas dimensions depend on Retina pixel interpretation")
		}
		data, err := base64.StdEncoding.DecodeString(matches[0][2])
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		for i, tile := range tiles {
			area := tile.Bounds
			area.Min.Y++
			layout := NewViewport().LayoutIn(image.Pt(120, 240), geometry, area)
			point := image.Pt((layout.Column-frame.Layout.Column)*geometry.CellWidth+layout.PixelWidth/2, (layout.Row-frame.Layout.Row)*geometry.CellHeight+layout.PixelHeight/2)
			if got := color.NRGBAModel.Convert(decoded.At(point.X, point.Y)).(color.NRGBA); got != colors[i] {
				t.Fatalf("preview %d missing from the actual inline PNG at %v: %v", i, point, got)
			}
		}
		same, err := canvas.Compose(tiles, geometry)
		if err != nil || &same.PNG[0] != &frame.PNG[0] {
			t.Fatal("idle update re-encoded the canvas")
		}
		tiles[1].Label += " · dirty"
		dirty, err := canvas.Compose(tiles, geometry)
		if err != nil || dirty.Hash == frame.Hash {
			t.Fatal("dirty labels were not included in the native canvas")
		}
	}
}

func TestCanvasSelectionCoversBothITermTransports(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "iTerm.app")
	d := NewDisplay(&bytes.Buffer{}, GraphicsAuto)
	for _, backend := range []GraphicsMode{GraphicsITerm, GraphicsKitty} {
		d.backend = backend
		if !d.NeedsCanvas() {
			t.Fatalf("iTerm2 grid bypassed the canvas with %s", backend)
		}
	}
	d.iterm = false
	d.backend = GraphicsKitty
	if d.NeedsCanvas() {
		t.Fatal("changed independent Kitty placements on other terminals")
	}
}
