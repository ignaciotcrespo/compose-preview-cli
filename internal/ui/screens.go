package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/renderer"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/scanner"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/ui/imgrender"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/ui/screenshot"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

type screenCell struct {
	previewImage
	thumbnail       string
	thumbnailHash   [32]byte
	thumbnailBounds image.Rectangle
}
type screensState struct {
	preview      scanner.PreviewFunc
	bigFonts     bool
	cells        []screenCell
	canvas       imgrender.Canvas
	canvasActive bool
}

func (s *screensState) options() renderer.ScreenOptions {
	scale := 1.
	if s.bigFonts {
		scale = 2
	}
	return renderer.ScreenOptions{FQN: s.preview.FQN, FontScale: scale}
}
func screenKey(options renderer.ScreenOptions, size string) string {
	return fmt.Sprintf("screens-v1:%s:%.0f:%s", options.FQN, options.FontScale, size)
}
func (s *screensState) boardKey() string { return screenKey(s.options(), "board") }

func (m *Model) openScreens() tea.Cmd {
	p, ok := m.selectedPreview()
	if !ok {
		m.errorMsg = "No preview selected"
		return nil
	}
	m.fullscreen = nil
	m.screens = &screensState{preview: p, cells: make([]screenCell, len(renderer.ScreenSizes))}
	m.hostRendered = true
	m.errorMsg = ""
	return m.ensureScreens()
}
func (m *Model) ensureScreens() tea.Cmd {
	for _, size := range renderer.ScreenSizes {
		entry := m.screenshotCache.Get(screenKey(m.screens.options(), size.ID))
		if entry == nil || entry.Dirty {
			return m.startScreenRender()
		}
	}
	// Obsolete in-flight work must not publish over a cached font switch.
	m.hostRequest++
	m.renderQueue.Invalidate()
	m.capturing = false
	m.publishScreens()
	return nil
}
func (m *Model) startScreenRender() tea.Cmd {
	if m.discovering {
		m.statusMsg = "Discovering previews…"
		return nil
	}
	p, options := m.screens.preview, m.screens.options()
	m.hostRequest++
	id := m.hostRequest
	m.capturing, m.hostRendered, m.previewFQN = true, true, p.FQN
	m.errorMsg = ""
	delete(m.previewErrors, p.FQN)
	m.statusMsg = "Rendering screen sizes…"
	m.publishScreens()
	result := m.renderQueue.Submit(renderer.Request{FQNs: []string{p.FQN}, Generation: m.session + m.sourceFingerprint, Screens: &options})
	return func() tea.Msg { return hostRenderMsg{id: id, preview: p, result: <-result} }
}
func (m Model) publishScreens() {
	s := m.screens
	label := fmt.Sprintf("%s · screen sizes · fonts %.0f%%", s.preview.FunctionName, s.options().FontScale*100)
	var images []screenshot.ViewerImage
	for _, size := range renderer.ScreenSizes {
		images = append(images, screenshot.ViewerImage{CacheKey: screenKey(s.options(), size.ID), ID: size.ID, Label: strings.ToUpper(size.ID[:1]) + size.ID[1:], WidthDp: size.Width, HeightDp: size.Height})
	}
	m.screenshotCache.SignalCollection(s.boardKey(), label, s.options().FontScale, images, m.capturing, m.errorMsg)
}

// All three images remain outside the normal preview catalog and have stable
// keys for both font modes. Opening the window again needs no build when fresh.
func (m *Model) applyScreenOutput(output renderer.Output, options renderer.ScreenOptions) error {
	byID := map[string][]byte{}
	for _, img := range output.Images {
		byID[img.ScreenID] = img.PNG
	}
	var images []image.Image
	for _, size := range renderer.ScreenSizes {
		data := byID[size.ID]
		decoded, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("invalid %s screen image: %w", size.ID, err)
		}
		images = append(images, decoded)
		if err := m.screenshotCache.Put(screenKey(options, size.ID), data); err != nil {
			return err
		}
	}
	// The existing web viewer receives a lossless contact sheet at source
	// resolution. Native terminal viewports continue using the original PNGs.
	width, height := 0, 0
	for _, img := range images {
		width += img.Bounds().Dx() + 16
		height = max(height, img.Bounds().Dy()+40)
	}
	board := image.NewNRGBA(image.Rect(0, 0, width, height))
	draw.Draw(board, board.Bounds(), image.NewUniform(color.NRGBA{R: 235, G: 235, B: 235, A: 255}), image.Point{}, draw.Src)
	x := 8
	for i, img := range images {
		size := renderer.ScreenSizes[i]
		drawer := font.Drawer{Dst: board, Src: image.Black, Face: basicfont.Face7x13, Dot: fixed.P(x, 18)}
		drawer.DrawString(fmt.Sprintf("%s %dx%d dp | fonts %.0f%%", size.ID, size.Width, size.Height, options.FontScale*100))
		draw.Draw(board, image.Rect(x, 32, x+img.Bounds().Dx(), 32+img.Bounds().Dy()), img, img.Bounds().Min, draw.Src)
		x += img.Bounds().Dx() + 16
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, board); err != nil {
		return err
	}
	return m.screenshotCache.Put(screenKey(options, "board"), encoded.Bytes())
}

// Use columns on wide terminals and rows on narrow ones, keeping every size
// visible. Label rows and status/help rows are outside graphics rectangles.
func (m Model) screenBounds() []image.Rectangle {
	width := max(1, m.width-1)
	guidance := m.hqGuidance(width, max(0, m.height-10))
	top := 2 + len(guidance)
	height := max(1, m.height-2-top)
	columns := 3
	if width < 100 && height >= 18 {
		columns = 1
	}
	rows := (len(renderer.ScreenSizes) + columns - 1) / columns
	var bounds []image.Rectangle
	for i := range renderer.ScreenSizes {
		x, y := (i%columns)*width/columns, top+(i/columns)*height/rows
		bounds = append(bounds, image.Rect(x, y, (i%columns+1)*width/columns-1, top+(i/columns+1)*height/rows))
	}
	return bounds
}
func (m *Model) syncScreens(force bool) {
	s := m.screens
	s.canvasActive = false
	bounds := m.screenBounds()
	g := imgrender.Geometry{}
	if m.display != nil {
		g = m.display.Geometry()
	}
	var frames []imgrender.Frame
	var tiles []imgrender.CanvasTile
	for i, size := range renderer.ScreenSizes {
		cell := &s.cells[i]
		cell.loadKey(m, screenKey(s.options(), size.ID), force)
		if m.electronMode {
			continue
		} // the browser presents the original PNGs
		area := bounds[i]
		area.Min.Y++
		layout := imgrender.NewViewport().LayoutIn(cell.size, g, area)
		visible := m.width >= 24 && m.height >= 12 && !area.Empty()
		if visible {
			notice := "Rendering…"
			if !m.capturing {
				notice = "No image · r retry"
			}
			tiles = append(tiles, imgrender.CanvasTile{Bounds: bounds[i], PNG: cell.data, Hash: cell.hash, Label: screenLabel(i, cell.dirty), Notice: notice})
		}
		frames = append(frames, imgrender.Frame{Active: visible, PNG: cell.data, Hash: cell.hash, Layout: layout})
		if m.fullscreenBackend() == imgrender.GraphicsText && len(cell.data) > 0 && visible {
			if cell.thumbnail == "" || cell.thumbnailHash != cell.hash || cell.thumbnailBounds != area {
				cell.thumbnail = imgrender.Thumbnail(cell.data, layout, area.Dx(), area.Dy())
				cell.thumbnailHash, cell.thumbnailBounds = cell.hash, area
			}
		}
	}
	if m.display != nil {
		if m.electronMode {
			m.display.SetFrame(imgrender.Frame{})
			return
		}
		if m.display.NeedsCanvas() {
			frame, err := s.canvas.Compose(tiles, g)
			if err != nil {
				m.errorMsg = "Preview canvas: " + err.Error()
				m.display.SetFrame(imgrender.Frame{})
				return
			}
			s.canvasActive = frame.Active
			m.display.SetFrame(frame)
			return
		}
		m.display.SetFrames(frames)
	}
}

func screenLabel(index int, dirty bool) string {
	size := renderer.ScreenSizes[index]
	label := fmt.Sprintf("%s · %d×%d dp", strings.ToUpper(size.ID[:1])+size.ID[1:], size.Width, size.Height)
	if dirty {
		label += " · dirty"
	}
	return label
}
func (m *Model) updateScreens(msg tea.Msg) (bool, tea.Cmd) {
	if m.screens == nil {
		return false, nil
	}
	switch msg := msg.(type) {
	case tea.MouseMsg:
		return true, nil
	case tea.KeyMsg:
		switch msg.String() {
		case "esc", "q", "s":
			m.screens = nil
			m.errorMsg = ""
			m.publishSelection()
			return true, nil
		case "ctrl+c":
			return true, tea.Quit
		case "b":
			m.screens.bigFonts = !m.screens.bigFonts
			m.errorMsg = ""
			return true, m.ensureScreens()
		case "r", "enter":
			return true, m.startScreenRender()
		case "w":
			return false, nil // existing managed web viewer
		}
		return true, nil
	}
	return false, nil
}
func (m Model) screensView() string {
	if m.electronMode {
		return m.screensWebView()
	}
	width := max(1, m.width-1)
	if m.width < 24 || m.height < 12 {
		return ansi.Truncate("Enlarge terminal · b big fonts · esc back", width, "")
	}
	s := m.screens
	lines := make([]string, m.height)
	for i := range lines {
		lines[i] = strings.Repeat(" ", width)
	}
	put := func(x, y, w int, text string) {
		if y < 0 || y >= len(lines) || w <= 0 {
			return
		}
		text = ansi.Truncate(text, w, "")
		text += strings.Repeat(" ", max(0, w-ansi.StringWidth(text)))
		lines[y] = ansi.Cut(lines[y], 0, x) + text + ansi.Cut(lines[y], x+w, width)
	}
	put(0, 0, width, " Screen sizes · "+s.preview.FunctionName)
	put(0, 1, width, fmt.Sprintf(" Fonts: %.0f%% · b toggles big fonts (200%%)", s.options().FontScale*100))
	for i, line := range m.hqGuidance(width, max(0, m.height-10)) {
		put(0, 2+i, width, warningStyle.Render(line))
	}
	for i, area := range m.screenBounds() {
		if s.canvasActive {
			continue
		} // labels are part of the single native canvas
		cell := s.cells[i]
		put(area.Min.X, area.Min.Y, area.Dx(), screenLabel(i, cell.dirty))
		if len(cell.data) == 0 {
			message := "Rendering…"
			if !m.capturing {
				message = "No image · r retry"
			}
			put(area.Min.X, area.Min.Y+1, area.Dx(), message)
		} else if m.fullscreenBackend() == imgrender.GraphicsNone {
			put(area.Min.X, area.Min.Y+1, area.Dx(), "Graphics disabled · use --web")
		} else if m.fullscreenBackend() == imgrender.GraphicsText {
			for row, line := range strings.Split(strings.TrimSuffix(cell.thumbnail, "\n"), "\n") {
				if row >= area.Dy()-1 {
					break
				}
				put(area.Min.X, area.Min.Y+1+row, area.Dx(), line)
			}
		}
	}
	status := m.statusMsg
	if m.capturing {
		status = "Rendering all sizes…"
	}
	if m.errorMsg != "" {
		status = m.errorMsg
	}
	put(0, m.height-2, width, " "+strings.ReplaceAll(status, "\n", " "))
	put(0, m.height-1, width, " b big fonts · r render · w web · esc back")
	return strings.Join(lines, "\n")
}

func (m Model) screensWebView() string {
	s := m.screens
	rows := []string{"Screen sizes · " + s.preview.FunctionName, fmt.Sprintf("Fonts: %.0f%%", s.options().FontScale*100), "", "HQ previews are in the browser image area.", ""}
	for i := range renderer.ScreenSizes {
		state := "cached"
		if len(s.cells[i].data) == 0 {
			state = "not rendered"
		} else if s.cells[i].dirty {
			state = "dirty"
		}
		if m.capturing {
			state += " · rendering"
		}
		rows = append(rows, fmt.Sprintf("%s · %s", screenLabel(i, false), state))
	}
	rows = append(rows, "", m.statusMsg, m.errorMsg, "b big fonts · r render · esc back")
	for i := range rows {
		rows[i] = ansi.Truncate(rows[i], max(1, m.width-1), "")
	}
	return strings.Join(rows[:min(len(rows), max(1, m.height))], "\n")
}
