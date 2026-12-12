package imgrender

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"regexp"
	"strings"
	"testing"
)

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.NRGBA{R: 230, G: 50, B: 20, A: 128})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func testDisplay(out *bytes.Buffer, mode GraphicsMode) *Display {
	return &Display{out: out, mode: mode, backend: mode, tty: true, imageID: 1234, geometry: Geometry{Columns: 100, Rows: 40, CellWidth: 10, CellHeight: 20}}
}
func TestKittyPresenterRetainsOriginalPNGAndOwnsImageLifecycle(t *testing.T) {
	var out bytes.Buffer
	d := testDisplay(&out, GraphicsKitty)
	data := testPNG(t, 900, 700)
	v := NewViewport()
	g := Geometry{Columns: 80, Rows: 25, CellWidth: 10, CellHeight: 20}
	f := Frame{Active: true, PNG: data, Hash: FrameHash(data), Layout: v.Layout(image.Pt(900, 700), g)}
	d.SetFrame(f)
	d.Write([]byte(d.FrameMarker() + "text frame"))
	first := out.String()
	chunks := regexp.MustCompile("\\x1b_G([^;]+);([^\\x1b]*)\\x1b\\\\").FindAllStringSubmatch(first, -1)
	var encoded string
	for _, c := range chunks {
		if strings.Contains(c[1], "a=t") || strings.HasPrefix(c[1], "m=") {
			encoded += c[2]
		}
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || !bytes.Equal(decoded, data) {
		t.Fatal("presenter changed source PNG")
	}
	out.Reset()
	v.Zoom(2, image.Pt(900, 700), g)
	f.Layout = v.Layout(image.Pt(900, 700), g)
	d.SetFrame(f)
	d.Write([]byte(d.FrameMarker() + "zoom frame"))
	if strings.Contains(out.String(), "a=t") || !strings.Contains(out.String(), "a=p,i=1234,p=1") {
		t.Fatal("zoom reuploaded pixels or lost owned placement")
	}
	out.Reset()
	v = Viewport{Scale: 1}
	f.Layout = v.Layout(image.Pt(900, 700), g)
	d.SetFrame(f)
	d.Write([]byte(d.FrameMarker() + "1:1"))
	placement := regexp.MustCompile(`a=p[^;]+`).FindString(out.String())
	if strings.Contains(placement, ",c=") || strings.Contains(placement, ",r=") {
		t.Fatal("1:1 inspection scales the source pixels")
	}
	out.Reset()
	d.SetFrame(Frame{})
	d.Write([]byte(d.FrameMarker() + "normal TUI"))
	d.Close()
	if strings.Count(out.String(), "a=d,d=I,i=1234") != 1 || strings.Contains(out.String(), "d=A") {
		t.Fatal("cleanup did not target exactly the owned image")
	}
}
func TestPresenterClearsObsoleteFramesAndDoesNotRepaintAfterExit(t *testing.T) {
	var out bytes.Buffer
	d := testDisplay(&out, GraphicsKitty)
	data := testPNG(t, 20, 10)
	d.SetFrame(Frame{Active: true, PNG: data, Hash: FrameHash(data), Layout: NewViewport().Layout(image.Pt(20, 10), d.geometry)})
	d.Write([]byte(d.FrameMarker() + "fullscreen"))
	out.Reset()
	d.SetFrame(Frame{Active: true})
	d.Present()
	if !strings.Contains(out.String(), "a=d,d=I") {
		t.Fatal("stale source generation left graphics visible")
	}
	d.SetFrame(Frame{Active: true, PNG: data, Hash: FrameHash(data), Layout: NewViewport().Layout(image.Pt(20, 10), d.geometry)})
	d.Write([]byte(d.FrameMarker() + "latest"))
	out.Reset()
	d.Write([]byte(d.FrameMarker() + "\x1b[?1049l"))
	d.Present()
	if strings.Contains(out.String(), "a=p") || strings.Contains(out.String(), "a=t") {
		t.Fatal("image painted onto restored shell")
	}
}
func TestITermUsesDocumentedUnitsAndRetainsPNGWithoutCrop(t *testing.T) {
	var out bytes.Buffer
	d := testDisplay(&out, GraphicsITerm)
	data := testPNG(t, 20, 10)
	d.SetFrame(Frame{Active: true, PNG: data, Hash: FrameHash(data), Layout: NewViewport().Layout(image.Pt(20, 10), d.geometry)})
	d.Write([]byte(d.FrameMarker() + "frame"))
	if !strings.Contains(out.String(), "width=20px;height=10px") || !strings.Contains(out.String(), base64.StdEncoding.EncodeToString(data)) {
		t.Fatal("original PNG or physical pixel dimensions lost")
	}
	if strings.Contains(out.String(), "width=100c") {
		t.Fatal("undocumented cell unit emitted")
	}
	out.Reset()
	d.SetFrame(Frame{})
	d.Write([]byte(d.FrameMarker() + "back"))
	if !strings.Contains(out.String(), "X") {
		t.Fatal("old inline image area was not erased")
	}
}
func TestDetectionIsBoundedAndNonTTYOutputHasNoGraphics(t *testing.T) {
	var out bytes.Buffer
	d := testDisplay(&out, GraphicsAuto)
	d.backend = GraphicsText
	d.Probe()
	d.AcceptReply(TerminalReply{Sequence: "\x1b[6;24;12t"})
	d.AcceptReply(TerminalReply{Sequence: "\x1b_Gi=12345;OK\x1b\\"})
	if d.Backend() != GraphicsText {
		t.Fatal("accepted a different client's query ID")
	}
	d.AcceptReply(TerminalReply{Sequence: "\x1b_Gi=1234;OK\x1b\\"})
	if d.Backend() != GraphicsKitty || d.Geometry().CellWidth != 12 {
		t.Fatal("valid capability/geometry reply ignored")
	}
	d.FinishProbe()
	d.backend = GraphicsText
	d.AcceptReply(TerminalReply{Sequence: "\x1b_Gi=1234;OK\x1b\\"})
	if d.Backend() != GraphicsText {
		t.Fatal("late response changed settled backend")
	}
	var redirected bytes.Buffer
	plain := NewDisplay(&redirected, GraphicsKitty)
	plain.Probe()
	data := testPNG(t, 10, 10)
	plain.SetFrame(Frame{Active: true, PNG: data, Hash: FrameHash(data)})
	plain.Write([]byte("plain"))
	plain.Present()
	plain.Close()
	if redirected.String() != "plain" {
		t.Fatalf("escape sequences emitted to redirected output: %q", redirected.String())
	}
}
func TestLegacyNegotiationWaitsForKittyPreference(t *testing.T) {
	for _, kitty := range []bool{false, true} {
		var out bytes.Buffer
		d := testDisplay(&out, GraphicsAuto)
		d.backend = GraphicsText
		d.legacy = true
		d.started = true
		d.probing = true
		d.AcceptReply(TerminalReply{Sequence: "\x1b]1337;ReportCellSize=10;5;2\x07"})
		if d.Backend() != GraphicsText || d.Geometry().CellWidth != 10 {
			t.Fatal("legacy path selected before bounded negotiation completed")
		}
		if kitty {
			d.AcceptReply(TerminalReply{Sequence: "\x1b_Gi=1234;OK\x1b\\"})
		}
		d.FinishProbe()
		expected := GraphicsITerm
		if kitty {
			expected = GraphicsKitty
		}
		if d.Backend() != expected {
			t.Fatal("incorrect protocol preference")
		}
	}
}
func TestReplyParserPreservesKeysPasteAndFragmentedResponses(t *testing.T) {
	var p replyParser
	var keys []byte
	var replies []string
	for _, chunk := range []string{"f\x1b_", "Gi=1234;O", "K\x1b", "\\+\x1b[6;2", "0;10t\x1b[", "C"} {
		k, r := p.Feed([]byte(chunk))
		keys = append(keys, k...)
		replies = append(replies, r...)
	}
	if string(keys) != "f+\x1b[C" || len(replies) != 2 {
		t.Fatalf("lost keys or replies: %q %v", keys, replies)
	}
	k, r := p.Feed([]byte("\x1b[200~literal \x1b_Gi=1;OK\x1b\\\x1b[201~"))
	if len(r) != 0 || !bytes.Contains(k, []byte("literal")) {
		t.Fatal("paste interpreted as terminal capabilities")
	}
	p.Feed([]byte("\x1b"))
	if string(p.Flush()) != "\x1b" {
		t.Fatal("lone Escape lost")
	}
}
func TestViewportFitNativeZoomPanAndResize(t *testing.T) {
	size := image.Pt(2000, 1000)
	g := Geometry{Columns: 100, Rows: 30, CellWidth: 10, CellHeight: 20}
	v := NewViewport()
	l := v.Layout(size, g)
	if l.Source != image.Rect(0, 0, 2000, 1000) || l.PixelWidth != 1000 || l.PixelHeight != 500 || l.Scale != .5 {
		t.Fatalf("fit crops or distorts: %+v", l)
	}
	v = Viewport{Scale: 1}
	l = v.Layout(size, g)
	if l.Source.Dx() != 1000 || l.Source.Dy() != 600 {
		t.Fatal("1:1 does not clip to viewport")
	}
	v.Pan(99999, 99999, size, g)
	l = v.Layout(size, g)
	if l.Source.Max != size {
		t.Fatalf("pan escaped image bounds: %+v", l)
	}
	v.Zoom(2, size, g)
	l = v.Layout(size, g)
	if l.Scale != 2 || l.Source.Dx() != 500 {
		t.Fatal("zoom not relative to source")
	}
	g.Columns = 50
	v.Clamp(size, g)
	l = v.Layout(size, g)
	if l.Source.Dx() != 250 || l.Columns > 50 {
		t.Fatal("resize failed to recompute clipping")
	}
	small := NewViewport().Layout(image.Pt(10, 10), g)
	if small.Scale != 1 {
		t.Fatal("fit unnecessarily enlarged small image")
	}
	unknown := NewViewport().Layout(size, Geometry{Columns: 80, Rows: 20})
	if unknown.PixelWidth != 0 || unknown.Source.Max != size {
		t.Fatal("missing pixel geometry was invented")
	}
}

func TestPresenterPaneRectanglesAndFullscreenReuse(t *testing.T) {
	var out bytes.Buffer
	d := testDisplay(&out, GraphicsKitty)
	data := testPNG(t, 900, 700)
	g := d.geometry
	pane := image.Rect(65, 3, 98, 30)
	v := NewViewport()
	frame := Frame{Active: true, PNG: data, Hash: FrameHash(data), Layout: v.LayoutIn(image.Pt(900, 700), g, pane)}
	dest := image.Rect(frame.Layout.Column, frame.Layout.Row, frame.Layout.Column+frame.Layout.Columns, frame.Layout.Row+frame.Layout.Rows)
	if !dest.In(pane) {
		t.Fatalf("image escapes pane: %v", dest)
	}
	d.SetFrame(frame)
	d.Write([]byte(d.FrameMarker() + "pane"))
	out.Reset()
	frame.Layout = v.LayoutIn(image.Pt(900, 700), g, image.Rect(0, 1, 100, 38))
	d.SetFrame(frame)
	d.Write([]byte(d.FrameMarker() + "fullscreen"))
	frame.Layout = v.LayoutIn(image.Pt(900, 700), g, pane)
	d.SetFrame(frame)
	d.Write([]byte(d.FrameMarker() + "pane again"))
	if strings.Contains(out.String(), "a=t") || strings.Count(out.String(), "a=p,") != 2 {
		t.Fatal("moving between views reuploaded the image")
	}
}
func TestInlineCleanupRespectsColumnsAndPrecedesNewText(t *testing.T) {
	var out bytes.Buffer
	d := testDisplay(&out, GraphicsITerm)
	data := testPNG(t, 900, 700)
	pane := image.Rect(65, 3, 98, 30)
	v := NewViewport()
	old := v.LayoutIn(image.Pt(900, 700), d.geometry, pane)
	frame := Frame{Active: true, PNG: data, Hash: FrameHash(data), Layout: old}
	d.SetFrame(frame)
	d.Write([]byte(d.FrameMarker() + "old pane"))
	out.Reset()
	frame.Layout = v.LayoutIn(image.Pt(900, 700), d.geometry, image.Rect(0, 1, 100, 38))
	d.SetFrame(frame)
	d.Write([]byte(d.FrameMarker() + "new fullscreen text"))
	output := out.String()
	marker := strings.Index(output, "new fullscreen text")
	erase := regexp.MustCompile(`\x1b\[([0-9]+);([0-9]+)H\x1b\[([0-9]+)X`).FindAllStringSubmatchIndex(output, -1)
	if len(erase) == 0 || strings.Contains(output, "\x1b[2K") {
		t.Fatal("inline cleanup erased entire neighboring lines")
	}
	for _, match := range erase {
		if match[0] >= marker {
			t.Fatal("old image erased after repainting the new text")
		}
	}
	out.Reset()
	d.SetFrame(Frame{})
	d.Write([]byte(d.FrameMarker() + "normal panes"))
	if strings.Contains(out.String(), "\x1b[2K") {
		t.Fatal("inline image cleanup could erase sidebar text")
	}
}

func TestPresenterWaitsForMatchingTextFrame(t *testing.T) {
	var out bytes.Buffer
	d := testDisplay(&out, GraphicsKitty)
	data := testPNG(t, 900, 700)
	f := Frame{Active: true, PNG: data, Hash: FrameHash(data), Layout: NewViewport().Layout(image.Pt(900, 700), d.geometry)}
	d.SetFrame(f)
	d.Write([]byte(d.FrameMarker() + "fullscreen"))
	oldMarker := d.FrameMarker()
	f.Layout = NewViewport().LayoutIn(image.Pt(900, 700), d.geometry, image.Rect(65, 3, 98, 30))
	d.SetFrame(f)
	out.Reset()
	// Bubble Tea can still flush an older frame after Update has selected a
	// new pane rectangle. A screen clear also invalidates retained GPU data.
	stale := oldMarker + "\x1b[2Jold fullscreen text"
	if n, err := d.Write([]byte(stale)); err != nil || n != len(stale) {
		t.Fatalf("writer lost input bytes: %d %v", n, err)
	}
	d.Present()
	if strings.Contains(out.String(), "a=p,") || strings.Contains(out.String(), "a=t,") {
		t.Fatal("new placement was drawn over an older text layout")
	}
	d.Write([]byte(d.FrameMarker() + "new pane text"))
	if !strings.Contains(out.String(), "a=p,") || !strings.Contains(out.String(), "a=t,") {
		t.Fatal("matching text frame failed to restore cleared image data")
	}
	if strings.Contains(out.String(), "compose-preview-frame=") {
		t.Fatal("internal frame marker escaped to the terminal")
	}
}
