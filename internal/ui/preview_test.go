package ui

import (
	"bytes"
	"image"
	"image/color"
	"os"
	"runtime"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/creack/pty"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/renderer"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/ui/imgrender"
)

type recordedTerminal struct {
	file *os.File
	bytes.Buffer
}

func (r *recordedTerminal) Fd() uintptr                    { return r.file.Fd() }
func (r *recordedTerminal) Write(data []byte) (int, error) { return r.Buffer.Write(data) }
func paneFixture(t *testing.T, mode imgrender.GraphicsMode) (*Model, *recordedTerminal) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("PTY fixture; Windows compilation checked separately")
	}
	t.Setenv("COMPOSE_PREVIEW_ELECTRON", "")
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { master.Close(); slave.Close() })
	if err := pty.Setsize(slave, &pty.Winsize{Rows: 40, Cols: 120}); err != nil {
		t.Fatal(err)
	}
	terminal := &recordedTerminal{file: slave}
	m := hostFixture(t)
	m.display = imgrender.NewDisplay(terminal, mode)
	m.width = 120
	m.height = 40
	t.Cleanup(func() { m.display.Close() })
	p, _ := m.selectedPreview()
	if err := m.screenshotCache.Put(p.CacheKey(), fullscreenPNG(t, color.NRGBA{R: 200, A: 255})); err != nil {
		t.Fatal(err)
	}
	m.syncPresentation(true)
	return m, terminal
}
func TestNativePaneSharesPNGAndPlacementWithFullscreen(t *testing.T) {
	m, out := paneFixture(t, imgrender.GraphicsKitty)
	if !m.nativePane() || !m.paneVisible() {
		t.Fatal("native pane was not selected")
	}
	view := m.View()
	if strings.Contains(view, "\x1b_G") || strings.Contains(view, "▀") {
		t.Fatal("native graphics entered the text layout or retained its thumbnail")
	}
	rows := strings.Split(view, "\n")
	if len(rows) != 40 {
		t.Fatalf("incorrect text rows: %d", len(rows))
	}
	for row := 2; row < m.mainLayout().content+4; row++ {
		if lipgloss.Width(rows[row]) != 120 {
			t.Fatalf("panel row %d wraps to width %d", row, lipgloss.Width(rows[row]))
		}
	}
	m.display.Write([]byte(view))
	if strings.Count(out.String(), "a=t,f=100") != 1 {
		t.Fatal("pane did not upload original PNG")
	}
	source := m.paneImage.data
	out.Reset()
	m.fullscreenPreview()
	m.syncPresentation(false)
	m.display.Write([]byte(m.View()))
	if m.fullscreen == nil || &m.fullscreen.data[0] != &source[0] || strings.Contains(out.String(), "a=t") {
		t.Fatal("fullscreen failed to reuse pane image and GPU upload")
	}
	out.Reset()
	m.closeFullscreen()
	m.syncPresentation(false)
	m.display.Write([]byte(m.View()))
	if !m.paneVisible() || &m.paneImage.data[0] != &source[0] || strings.Contains(out.String(), "a=t") {
		t.Fatal("returning to pane reloaded or reuploaded the PNG")
	}
}
func TestPaneGeometryMatchesBoxAcrossResizeAndLongLabels(t *testing.T) {
	m, _ := paneFixture(t, imgrender.GraphicsKitty)
	m.scanResult.ProjectName = strings.Repeat("project", 60)
	for _, width := range []int{60, 75, 90, 120, 200} {
		m.width = width
		m.height = 35
		m.syncPresentation(false)
		l := m.mainLayout()
		placement := imgrender.NewViewport().LayoutIn(m.paneImage.size, imgrender.Geometry{CellWidth: 8, CellHeight: 16}, l.preview)
		destination := image.Rect(placement.Column, placement.Row, placement.Column+placement.Columns, placement.Row+placement.Rows)
		if !destination.In(l.preview) {
			t.Fatalf("placement escapes preview at width %d: %v outside %v", width, destination, l.preview)
		}
		rows := strings.Split(m.View(), "\n")
		if len(rows) != 35 {
			t.Fatalf("layout wraps vertically at width %d: %d", width, len(rows))
		}
		for i, row := range rows {
			if lipgloss.Width(row) > width {
				t.Fatalf("row %d exceeds width %d", i, width)
			}
		}
	}
	m.width = 35
	m.height = 8
	m.syncPresentation(false)
	if m.nativePane() || !strings.Contains(m.View(), "Enlarge terminal") {
		t.Fatal("small terminal retained unsafe graphics")
	}
}
func TestPaneSuppressesStaleFramesErrorsAndOverlays(t *testing.T) {
	m, out := paneFixture(t, imgrender.GraphicsKitty)
	p, _ := m.selectedPreview()
	m.display.Write([]byte(m.View()))
	out.Reset()
	m.showDevicePicker = true
	m.syncPresentation(false)
	m.display.Write([]byte(m.View()))
	if !strings.Contains(out.String(), "a=d,d=I") || strings.Contains(out.String(), "a=p,") {
		t.Fatal("native image could cover a modal")
	}
	m.showDevicePicker = false
	m.syncPresentation(false)
	m.hostRendered = true
	updated, _ := m.Update(inputSnapshotMsg{fingerprint: "edited"})
	*m = updated.(Model)
	if !m.paneVisible() || !m.paneImage.dirty || !strings.Contains(m.View(), "dirty") {
		t.Fatal("source edit lost last-good pane image or dirty badge")
	}
	fresh := fullscreenPNG(t, color.NRGBA{B: 255, A: 255})
	updated, _ = m.Update(hostRenderMsg{id: m.hostRequest, preview: p, result: renderer.Result{Output: renderer.Output{Fingerprint: "edited", Images: []renderer.Image{{MethodFQN: p.FQN, PreviewID: p.FQN + "_Dark", Case: "Preview_0.png", PNG: fresh}}}}})
	*m = updated.(Model)
	if !m.paneVisible() || !bytes.Equal(m.paneImage.data, fresh) {
		t.Fatal("pane did not receive fresh render")
	}
	selected, _ := m.selectedPreview()
	m.previewErrors[selected.FQN] = "Preview failed"
	m.syncPresentation(false)
	if !m.paneVisible() || !strings.Contains(m.View(), "dirty") {
		t.Fatal("render failure lost the retained image or dirty badge")
	}
}
func TestPaneKeepsTextWebAndDisabledFallbacks(t *testing.T) {
	for _, mode := range []imgrender.GraphicsMode{imgrender.GraphicsText, imgrender.GraphicsNone} {
		m, out := paneFixture(t, mode)
		if m.nativePane() {
			t.Fatal("fallback selected native graphics")
		}
		view := m.View()
		m.display.Write([]byte(view))
		if strings.Contains(out.String(), "\x1b_G") {
			t.Fatal("fallback emitted native graphics")
		}
		if mode == imgrender.GraphicsText && !strings.Contains(view, "▀") {
			t.Fatal("text thumbnail missing")
		}
		if mode == imgrender.GraphicsNone && !strings.Contains(view, "Image display disabled") {
			t.Fatal("disabled image ignored")
		}
	}
	m, out := paneFixture(t, imgrender.GraphicsKitty)
	m.electronMode = true
	m.syncPresentation(false)
	m.display.Write([]byte(m.View()))
	if m.nativePane() || strings.Contains(out.String(), "a=p,") {
		t.Fatal("web terminal acquired a native pane")
	}
	// Resize messages retain the same fullscreen/pane-independent display loop.
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 90, Height: 30})
	*m = updated.(Model)
	if m.width != 90 || m.height != 30 {
		t.Fatal("fallback stopped handling resize")
	}
}
