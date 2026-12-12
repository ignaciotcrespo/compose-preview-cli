package ui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/ui/imgrender"
)

type fullscreenState struct {
	previewImage
	viewport                        imgrender.Viewport
	notice                          string
	thumbnail                       string
	thumbnailHash                   [32]byte
	thumbnailLayout                 imgrender.Layout
	thumbnailWidth, thumbnailHeight int
}

func (m *Model) fullscreenPreview() tea.Cmd {
	if _, ok := m.selectedPreview(); !ok {
		m.errorMsg = "No preview selected"
		return nil
	}
	m.fullscreen = &fullscreenState{previewImage: m.paneImage, viewport: imgrender.NewViewport()}
	var render tea.Cmd
	if p, ok := m.selectedPreview(); ok && !m.screenshotCache.Has(p.CacheKey()) && !m.capturing {
		render = m.startFullscreenRender()
	}
	return render
}
func (m *Model) startFullscreenRender() tea.Cmd {
	if m.host {
		return m.startHostRender()
	}
	if m.capturing {
		return nil
	}
	cmd := m.launchPreview()
	if cmd != nil {
		m.capturing = true
		if p, ok := m.selectedPreview(); ok {
			m.previewFQN = p.FQN
		}
	}
	return cmd
}
func (m *Model) closeFullscreen() tea.Cmd {
	if m.fullscreen != nil {
		m.paneImage = m.fullscreen.previewImage
	}
	m.fullscreen = nil
	return nil
}

func (m *Model) fullscreenGeometry() imgrender.Geometry {
	guidance := m.hqGuidance(max(1, m.width-1), max(0, m.height-4))
	g := imgrender.Geometry{Columns: max(1, m.width-1), Rows: max(1, m.height-3-len(guidance))}
	if m.display != nil {
		measured := m.display.Geometry()
		g.CellWidth = measured.CellWidth
		g.CellHeight = measured.CellHeight
	}
	return g
}
func (m *Model) fullscreenBackend() imgrender.GraphicsMode {
	if m.display != nil {
		return m.display.Backend()
	}
	return imgrender.GraphicsText
}
func (m *Model) syncFullscreen(force bool) {
	if m.fullscreen == nil {
		return
	}
	f := m.fullscreen
	f.previewImage.load(m, force)
	if f.imageError != "" {
		f.notice = f.imageError
	}
	_, ok := m.selectedPreview()

	g := m.fullscreenGeometry()
	if f.size.X > 0 {
		f.viewport.Clamp(f.size, g)
	}
	visible := ok && len(f.data) > 0
	visible = visible && m.width >= 20 && m.height >= 4
	data := f.data
	if !visible {
		data = nil
	}
	layout := f.viewport.Layout(f.size, g)
	if visible && m.fullscreenBackend() == imgrender.GraphicsText {
		if f.thumbnail == "" || f.thumbnailHash != f.hash || f.thumbnailLayout != layout || f.thumbnailWidth != g.Columns || f.thumbnailHeight != g.Rows {
			f.thumbnail = imgrender.Thumbnail(f.data, layout, g.Columns, g.Rows)
			f.thumbnailHash = f.hash
			f.thumbnailLayout = layout
			f.thumbnailWidth = g.Columns
			f.thumbnailHeight = g.Rows
		}
	}
	if m.display != nil {
		m.display.SetFrame(imgrender.Frame{Active: true, PNG: data, Hash: f.hash, Layout: f.viewport.Layout(f.size, g)})
	}
}
func (m *Model) updateFullscreen(msg tea.Msg) (bool, tea.Cmd) {
	if m.fullscreen == nil {
		return false, nil
	}
	f := m.fullscreen
	switch msg := msg.(type) {
	case tea.MouseMsg:
		return true, nil // keep the normal panel hit boxes inactive
	case tea.KeyMsg:
		key := msg.String()
		f.notice = ""
		switch key {
		case "esc", "q", "f":
			return true, m.closeFullscreen()
		case "ctrl+c":
			m.closeFullscreen()
			return true, tea.Quit
		case "w", "o", "R":
			return false, nil // existing web/export/catalog actions
		case "s":
			if m.host {
				m.closeFullscreen()
				return true, m.openScreens()
			}
			return true, m.startFullscreenRender()
		case "enter", "r":
			return true, m.startFullscreenRender()
		case "n", "pgdown", "tab", "p", "pgup", "shift+tab":
			if !m.host && m.capturing {
				f.notice = "Wait for device capture before switching previews"
				return true, nil
			}
			step := 1
			if key == "p" || key == "pgup" || key == "shift+tab" {
				step = -1
			}
			previews := m.filteredPreviews()
			next := m.state.PreviewSel + step
			if next >= 0 && next < len(previews) {
				m.state.PreviewSel = next
				f.viewport = imgrender.NewViewport()
				f.imageKey = ""
				m.errorMsg = ""
				if !m.screenshotCache.Has(previews[next].CacheKey()) {
					return true, m.startFullscreenRender()
				}
			}
			return true, nil
		case "0":
			f.viewport = imgrender.NewViewport()
			return true, nil
		case "1", "+", "=", "-", "_", "up", "down", "left", "right", "h", "j", "k", "l":
			g := m.fullscreenGeometry()
			backend := m.fullscreenBackend()
			if !g.PixelsKnown() || backend == imgrender.GraphicsText || backend == imgrender.GraphicsNone {
				f.notice = "Pixel inspection needs native graphics and measured cell size; 0 fits, use --web for HQ"
				return true, nil
			}
			if f.size.X == 0 {
				return true, nil
			}
			switch key {
			case "1":
				f.viewport = imgrender.Viewport{Scale: 1}
			case "+", "=":
				f.viewport.Zoom(1.25, f.size, g)
			case "-", "_":
				f.viewport.Zoom(.8, f.size, g)
			default:
				layout := f.viewport.Layout(f.size, g)
				f.viewport.Scale = layout.Scale
				dx, dy := 0., 0.
				xstep := max(1., float64(g.CellWidth)*3/layout.Scale)
				ystep := max(1., float64(g.CellHeight)*2/layout.Scale)
				if key == "left" || key == "h" {
					dx = -xstep
				}
				if key == "right" || key == "l" {
					dx = xstep
				}
				if key == "up" || key == "k" {
					dy = -ystep
				}
				if key == "down" || key == "j" {
					dy = ystep
				}
				f.viewport.Pan(dx, dy, f.size, g)
			}
			return true, nil
		}
		return true, nil
	}
	return false, nil
}
func (m Model) fullscreenView() string {
	if m.width < 20 || m.height < 4 {
		return ansi.Truncate("Enlarge terminal · Esc returns", max(1, m.width-1), "")
	}
	f := m.fullscreen
	g := m.fullscreenGeometry()
	width := max(1, m.width-1)
	height := max(4, m.height)
	name := "No preview selected"
	if p, ok := m.selectedPreview(); ok {
		name = p.FunctionName
		if p.PreviewName != "" {
			name += " · " + p.PreviewName
		}
	}
	layout := f.viewport.Layout(f.size, g)
	mode := "fit"
	if !f.viewport.Fit {
		mode = fmt.Sprintf("%.0f%%", layout.Scale*100)
	}
	backend := m.fullscreenBackend().String()
	if backend == "text" {
		backend = "text thumbnail"
	}
	if backend == "none" {
		backend = "image display disabled"
	}
	name = ansi.Truncate(name, max(10, width-50), "…")
	header := fmt.Sprintf(" %s · %s · %s", name, backend, mode)
	if f.size.X > 0 {
		header += fmt.Sprintf(" · %d×%d", f.size.X, f.size.Y)
	}
	if !f.viewport.Fit {
		header += fmt.Sprintf(" · x=%d y=%d", layout.Source.Min.X, layout.Source.Min.Y)
	}
	rows := make([]string, height)
	for i := range rows {
		rows[i] = strings.Repeat(" ", width)
	}
	if f.dirty || (m.selectedError() != "" && len(f.data) > 0) {
		header = " dirty · " + strings.TrimSpace(header)
	}
	rows[0] = header
	visible := len(f.data) > 0
	if visible && m.fullscreenBackend() == imgrender.GraphicsText {
		text := f.thumbnail
		for i, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
			if i >= g.Rows {
				break
			}
			rows[i+1] = line
		}
	}
	for i, line := range m.hqGuidance(width, max(0, m.height-4)) {
		rows[1+g.Rows+i] = " " + warningStyle.Render(line)
	}
	status := m.statusMsg
	if m.capturing {
		status = "Rendering latest preview…"
	} else if m.errorMsg != "" {
		status = m.errorMsg
	} else if f.notice != "" {
		status = f.notice
	} else if status == "" && len(f.data) > 0 {
		status = "Updated " + f.updated.Format("15:04:05.000")
	}
	if m.display != nil && m.display.Err() != nil {
		status = "Terminal graphics error: " + m.display.Err().Error() + " · use --web"
	}
	rows[height-2] = " " + strings.ReplaceAll(status, "\n", " ")
	rows[height-1] = " 0 fit · 1 1:1 · +/- zoom · arrows pan · n/p preview · s sizes · r render · w web · esc back"
	for i := range rows {
		rows[i] = ansi.Truncate(rows[i], width, "")
	}
	return strings.Join(rows, "\n")
}
