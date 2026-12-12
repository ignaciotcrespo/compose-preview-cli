package ui

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/adb"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/renderer"
)

func fullscreenPNG(t *testing.T, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 30, 20))
	img.Set(1, 1, c)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func TestFullscreenDeviceLaunchesBeforeCaptureAndGuardsNavigation(t *testing.T) {
	m := hostFixture(t)
	m.host = false
	m.width = 90
	m.height = 30
	m.devices = []adb.Device{{Serial: "test-device"}}
	m.appId = "com.example"
	if cmd := m.fullscreenPreview(); cmd == nil || !m.capturing {
		t.Fatal("uncached device preview did not start launch/capture")
	}
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("n")})
	*m = updated.(Model)
	if m.state.PreviewSel != 0 {
		t.Fatal("navigation could misattribute a device capture")
	}
	updated, _ = m.Update(adbLaunchMsg{err: errors.New("device launch failed")})
	*m = updated.(Model)
	if m.capturing || !strings.Contains(m.View(), "device launch failed") {
		t.Fatal("failed device launch did not release capture state")
	}
}
func TestFullscreenStaysLiveAndRejectsObsoleteGenerations(t *testing.T) {
	m := hostFixture(t)
	m.width = 100
	m.height = 35
	p, _ := m.selectedPreview()
	first := fullscreenPNG(t, color.NRGBA{R: 255, A: 255})
	if err := m.screenshotCache.Put(p.CacheKey(), first); err != nil {
		t.Fatal(err)
	}
	m.hostRendered = true
	m.fullscreenPreview()
	m.syncFullscreen(true)
	if m.fullscreen == nil || !bytes.Equal(m.fullscreen.data, first) {
		t.Fatal("cached image missing in fullscreen")
	}
	m.fullscreen.viewport.Fit = false
	m.fullscreen.viewport.Scale = 1.25
	updated, _ := m.Update(inputSnapshotMsg{fingerprint: "new source"})
	*m = updated.(Model)
	if m.fullscreen == nil || !m.capturing || !bytes.Equal(m.fullscreen.data, first) || !m.fullscreen.dirty {
		t.Fatal("fullscreen lost live watching, last-good pixels, or dirty status")
	}
	id := m.hostRequest
	updated, _ = m.Update(hostRenderMsg{id: id - 1, preview: p, result: renderer.Result{Output: renderer.Output{Fingerprint: "old source", Images: []renderer.Image{{MethodFQN: p.FQN, PNG: first}}}}})
	*m = updated.(Model)
	if !bytes.Equal(m.fullscreen.data, first) || !m.fullscreen.dirty {
		t.Fatal("obsolete completion replaced last-good fullscreen image")
	}
	updated, _ = m.Update(hostRenderMsg{id: id, preview: p, result: renderer.Result{Err: errors.New("Kotlin compilation failed")}})
	*m = updated.(Model)
	if !strings.Contains(m.View(), "Kotlin compilation failed") || !bytes.Equal(m.fullscreen.data, first) || !strings.Contains(m.View(), "dirty") {
		t.Fatal("compile error lost last-good pixels or diagnostics")
	}
	latest := fullscreenPNG(t, color.NRGBA{B: 255, A: 255})
	updated, _ = m.Update(hostRenderMsg{id: id, preview: p, result: renderer.Result{Output: renderer.Output{Fingerprint: "new source", Images: []renderer.Image{{MethodFQN: p.FQN, PreviewID: p.FQN + "_Light", Case: "Preview_0.png", PNG: latest}}}}})
	*m = updated.(Model)
	if !bytes.Equal(m.fullscreen.data, latest) || m.fullscreen.viewport.Scale != 1.25 {
		t.Fatal("fresh completion missing or zoom reset")
	}
	updated, _ = m.Update(tea.WindowSizeMsg{Width: 75, Height: 25})
	*m = updated.(Model)
	if m.fullscreen == nil || len(strings.Split(m.View(), "\n")) != 25 {
		t.Fatal("resize broke fullscreen layout")
	}
	updated, _ = m.Update(tea.WindowSizeMsg{Width: 10, Height: 2})
	*m = updated.(Model)
	if len(strings.Split(m.View(), "\n")) > 2 {
		t.Fatal("tiny terminal overflows its screen")
	}
	updated, _ = m.Update(tea.WindowSizeMsg{Width: 75, Height: 25})
	*m = updated.(Model)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	*m = updated.(Model)
	if m.fullscreen != nil || !strings.Contains(m.View(), "Compose Preview Browser") {
		t.Fatal("Escape did not restore normal TUI")
	}
}
func TestFullscreenTextFallbackAndInputDoNotExitSilently(t *testing.T) {
	m := hostFixture(t)
	m.width = 90
	m.height = 30
	p, _ := m.selectedPreview()
	m.screenshotCache.Put(p.CacheKey(), fullscreenPNG(t, color.NRGBA{G: 255, A: 255}))
	m.fullscreenPreview()
	m.syncFullscreen(true)
	if !strings.Contains(m.View(), "text thumbnail") {
		t.Fatal("missing explicit graphics fallback")
	}
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("1")})
	*m = updated.(Model)
	if m.fullscreen == nil || !strings.Contains(m.View(), "Pixel inspection needs") {
		t.Fatal("unsupported 1:1 mode silently exited")
	}
	m.closeFullscreen()
	updated, cmd := m.Update(displayTickMsg{})
	*m = updated.(Model)
	if cmd != nil || m.fullscreen != nil {
		t.Fatal("closed viewer kept ticking")
	}
}
