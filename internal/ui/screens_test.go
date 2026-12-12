package ui

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/renderer"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/ui/imgrender"
)

func TestITermScreenWindowSendsAllThreeInOneNativePayload(t *testing.T) {
	for _, backend := range []imgrender.GraphicsMode{imgrender.GraphicsITerm, imgrender.GraphicsKitty} {
		t.Run(backend.String(), func(t *testing.T) {
			t.Setenv("TERM_PROGRAM", "iTerm.app")
			m, out := paneFixture(t, backend)
			geometry := imgrender.Geometry{Columns: 120, Rows: 40, CellWidth: 8, CellHeight: 16}
			m.display.ObserveGeometry(geometry)
			m.openScreens()
			options := m.screens.options()
			colors := []color.NRGBA{{R: 255, A: 255}, {G: 255, A: 255}, {B: 255, A: 255}}
			var images []renderer.Image
			for i, size := range renderer.ScreenSizes {
				img := image.NewNRGBA(image.Rect(0, 0, 120, 240))
				draw.Draw(img, img.Bounds(), image.NewUniform(colors[i]), image.Point{}, draw.Src)
				var data bytes.Buffer
				if err := png.Encode(&data, img); err != nil {
					t.Fatal(err)
				}
				images = append(images, renderer.Image{MethodFQN: options.FQN, ScreenID: size.ID, PNG: data.Bytes()})
			}
			updated, _ := m.Update(hostRenderMsg{id: m.hostRequest, preview: m.screens.preview, result: renderer.Result{Request: renderer.Request{Screens: &options}, Output: renderer.Output{Fingerprint: m.sourceFingerprint, Images: images}}})
			*m = updated.(Model)
			check := func() {
				t.Helper()
				out.Reset()
				m.display.Write([]byte(m.View()))
				if !m.screens.canvasActive {
					t.Fatal("iTerm2 did not select a single canvas")
				}
				var encoded string
				if backend == imgrender.GraphicsITerm {
					parts := regexp.MustCompile(`\x1b\]1337;File=[^:]+:([^\x07]+)\x07`).FindAllStringSubmatch(out.String(), -1)
					if len(parts) != 1 {
						t.Fatal("multiple independent inline images were emitted")
					}
					encoded = parts[0][1]
				} else {
					if strings.Count(out.String(), "a=t,f=100") != 1 {
						t.Fatal("multiple independent Kitty images were uploaded in iTerm2")
					}
					for _, part := range regexp.MustCompile(`\x1b_G([^;]+);([^\x1b]*)\x1b\\`).FindAllStringSubmatch(out.String(), -1) {
						if strings.Contains(part[1], "a=t,") || strings.HasPrefix(part[1], "m=") {
							encoded += part[2]
						}
					}
				}
				data, err := base64.StdEncoding.DecodeString(encoded)
				if err != nil {
					t.Fatal(err)
				}
				img, err := png.Decode(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				bounds := m.screenBounds()
				origin := bounds[0].Min
				for i, bound := range bounds {
					bound.Min.Y++
					layout := imgrender.NewViewport().LayoutIn(image.Pt(120, 240), geometry, bound)
					x, y := (layout.Column-origin.X)*geometry.CellWidth+layout.PixelWidth/2, (layout.Row-origin.Y)*geometry.CellHeight+layout.PixelHeight/2
					if got := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA); got != colors[i] {
						t.Fatalf("preview %s missing from the displayed PNG: %v", renderer.ScreenSizes[i].ID, got)
					}
				}
			}
			check()
			updated, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
			*m = updated.(Model)
			check()
		})
	}
}

func screenKeyMsg(key string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)} }
func completeScreens(t *testing.T, m *Model) {
	t.Helper()
	options := m.screens.options()
	var images []renderer.Image
	for i, size := range renderer.ScreenSizes {
		data := fullscreenPNG(t, color.NRGBA{R: uint8(60 + i*50), G: uint8(options.FontScale * 40), A: 255})
		images = append(images, renderer.Image{MethodFQN: options.FQN, ScreenID: size.ID, PNG: data})
	}
	updated, _ := m.Update(hostRenderMsg{id: m.hostRequest, preview: m.screens.preview, result: renderer.Result{Request: renderer.Request{Screens: &options}, Output: renderer.Output{Fingerprint: m.sourceFingerprint, Images: images}}})
	*m = updated.(Model)
	if m.errorMsg != "" {
		t.Fatal(m.errorMsg)
	}
}
func TestScreenWindowSingleKeyFontsCacheAndReturn(t *testing.T) {
	m := hostFixture(t)
	m.width = 140
	m.height = 40
	original, _ := m.selectedPreview()
	updated, cmd := m.Update(screenKeyMsg("s"))
	*m = updated.(Model)
	if cmd == nil || m.screens == nil || !m.capturing {
		t.Fatal("s did not open and render sizes")
	}
	completeScreens(t, m)
	if len(m.scanResult.AllPreviews) != 2 {
		t.Fatal("screen sizes leaked into preview catalog")
	}
	for _, label := range []string{"Compact", "360×800", "412×915", "840×1180", "b toggles big fonts"} {
		if !strings.Contains(m.View(), label) {
			t.Fatalf("missing %q", label)
		}
	}
	normal := append([]byte(nil), m.screens.cells[0].data...)
	updated, cmd = m.Update(screenKeyMsg("b"))
	*m = updated.(Model)
	if cmd == nil || !m.screens.bigFonts || len(m.screens.cells[0].data) != 0 {
		t.Fatal("font toggle reused normal-size pixels")
	}
	completeScreens(t, m)
	if bytes.Equal(normal, m.screens.cells[0].data) {
		t.Fatal("big fonts did not receive distinct pixels")
	}
	updated, cmd = m.Update(screenKeyMsg("b"))
	*m = updated.(Model)
	if cmd != nil || !bytes.Equal(normal, m.screens.cells[0].data) || m.capturing {
		t.Fatal("fresh font switch started a build or lost cached pixels")
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	*m = updated.(Model)
	selected, _ := m.selectedPreview()
	if m.screens != nil || selected.CacheKey() != original.CacheKey() {
		t.Fatal("closing changed selection")
	}
	updated, cmd = m.Update(screenKeyMsg("s"))
	*m = updated.(Model)
	if cmd != nil || m.screens == nil {
		t.Fatal("cached reopening started a render")
	}
}
func TestScreenWindowKeepsDirtyImagesAndRejectsStaleFontResults(t *testing.T) {
	m := hostFixture(t)
	m.width = 80
	m.height = 40
	m.openScreens()
	completeScreens(t, m)
	data := append([]byte(nil), m.screens.cells[0].data...)
	updated, cmd := m.Update(inputSnapshotMsg{fingerprint: "edited"})
	*m = updated.(Model)
	if cmd == nil || !m.capturing || !m.screens.cells[0].dirty || !bytes.Equal(data, m.screens.cells[0].data) {
		t.Fatal("edit lost old pixels, dirty status, or live render")
	}
	updated, _ = m.Update(hostRenderMsg{id: m.hostRequest, preview: m.screens.preview, result: renderer.Result{Err: errors.New("compile failed")}})
	*m = updated.(Model)
	if !strings.Contains(m.View(), "compile failed") || !strings.Contains(m.View(), "dirty") {
		t.Fatal("build failure lost diagnostics or stale image")
	}
	var web map[string]any
	state, _ := os.ReadFile(filepath.Join(m.screenshotCache.SharedDir(), "state.json"))
	if json.Unmarshal(state, &web) != nil || web["hasScreenshot"] != true || !strings.Contains(web["fqn"].(string), "screen sizes") || web["dirty"] != true {
		t.Fatal("error publication replaced the size sheet with the ordinary preview", string(state))
	}
	id := m.hostRequest
	updated, _ = m.Update(screenKeyMsg("b"))
	*m = updated.(Model)
	updated, _ = m.Update(hostRenderMsg{id: id, preview: m.screens.preview, result: renderer.Result{Err: errors.New("obsolete")}})
	*m = updated.(Model)
	if !m.capturing || m.errorMsg != "" {
		t.Fatal("stale completion changed current font request")
	}
	completeScreens(t, m)
	bounds := m.screenBounds()
	for i, area := range bounds {
		if area.Min.X != 0 || area.Dy() < 2 || (i > 0 && area.Min.Y < bounds[i-1].Max.Y) {
			t.Fatal("narrow terminal hides/overlaps a size")
		}
	}
	updated, _ = m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	*m = updated.(Model)
	if m.screenBounds()[1].Min.X == 0 || len(strings.Split(m.View(), "\n")) != 40 {
		t.Fatal("resize did not reflow sizes")
	}
}

func TestScreenWindowRestoresAcrossLaunchesAndStillWatches(t *testing.T) {
	m := hostFixture(t)
	m.width = 120
	m.height = 40
	m.openScreens()
	completeScreens(t, m)
	next := NewModel(m.scanResult, m.projectRoot, Options{Target: m.target})
	defer next.Close()
	if cmd := next.openScreens(); cmd != nil {
		t.Fatal("new session failed to restore persisted screen sizes")
	}
	if !next.hostRendered {
		t.Fatal("cached window disabled live refresh")
	}
	if cmd := func() tea.Cmd { _, cmd := next.updateHost(inputSnapshotMsg{fingerprint: "new edit"}); return cmd }(); cmd == nil || !next.capturing {
		t.Fatal("restored window did not render after source change")
	}
}

func TestEmbeddedWebSizesDoNotRenderTerminalThumbnails(t *testing.T) {
	m := hostFixture(t)
	m.width = 120
	m.height = 40
	m.electronMode = true
	m.openScreens()
	completeScreens(t, m)
	if strings.Contains(m.View(), "▀") || !strings.Contains(m.View(), "HQ previews are in the browser image area") {
		t.Fatal("embedded terminal still draws low-resolution duplicates")
	}
	for _, cell := range m.screens.cells {
		if cell.thumbnail != "" {
			t.Fatal("web mode computed a terminal thumbnail")
		}
	}
	var state struct {
		View      string
		FontScale float64 `json:"fontScale"`
		Previews  []struct {
			ID, Src       string
			HasScreenshot bool `json:"hasScreenshot"`
		}
	}
	data, err := os.ReadFile(filepath.Join(m.screenshotCache.SharedDir(), "state.json"))
	if err != nil || json.Unmarshal(data, &state) != nil {
		t.Fatal("collection state missing", err)
	}
	if state.View != "screens" || state.FontScale != 1 || len(state.Previews) != 3 {
		t.Fatal("browser did not receive individual screen configurations")
	}
	for _, item := range state.Previews {
		if !item.HasScreenshot || !strings.HasPrefix(item.Src, "/images/") {
			t.Fatal("original screen image URL missing")
		}
		pngData, err := os.ReadFile(filepath.Join(m.screenshotCache.SharedDir(), strings.TrimPrefix(item.Src, "/")))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(pngData, m.screenshotCache.Get(screenKey(m.screens.options(), item.ID)).PNGData) {
			t.Fatal("browser did not receive the original cached PNG")
		}
	}
}
