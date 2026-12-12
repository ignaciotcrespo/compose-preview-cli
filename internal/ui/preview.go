package ui

import (
	"bytes"
	"image"
	"image/png"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/ui/imgrender"
)

// previewImage is shared by the pane and fullscreen viewer. Its PNG is immutable;
// changing placement or opening fullscreen does not decode or render it again.
type previewImage struct {
	imageKey   string
	data       []byte
	size       image.Point
	hash       [32]byte
	updated    time.Time
	imageError string
	dirty      bool
}

func (i *previewImage) load(m *Model, force bool) {
	p, ok := m.selectedPreview()
	if !ok {
		*i = previewImage{}
		return
	}
	i.loadKey(m, p.CacheKey(), force)
}
func (i *previewImage) loadKey(m *Model, cacheKey string, force bool) {
	key := cacheKey + ":" + m.sourceFingerprint
	if !force && key == i.imageKey {
		return
	}
	*i = previewImage{imageKey: key}
	if entry := m.screenshotCache.Get(cacheKey); entry != nil {
		config, err := png.DecodeConfig(bytes.NewReader(entry.PNGData))
		if err != nil {
			i.imageError = "Invalid preview: " + err.Error()
			return
		}
		i.data = entry.PNGData
		i.size = image.Pt(config.Width, config.Height)
		i.hash = imgrender.FrameHash(i.data)
		i.updated = entry.CapturedAt
		i.dirty = entry.Dirty
	}
}

type mainLayout struct {
	left, middle, right, content, details int
	preview                               image.Rectangle
	valid                                 bool
}

func (m Model) mainLayout() mainLayout {
	l := mainLayout{details: 3, valid: m.width >= 60 && m.height >= 14}
	l.content = m.height - l.details - 8
	if m.electronMode {
		l.left = m.width / 4
		l.middle = m.width - l.left - 4
		return l
	}
	l.left = m.width / 5
	l.middle = (m.width - l.left - 6) / 2
	l.right = m.width - l.left - l.middle - 6
	// Two header rows, the panel border, then image rows. The last content
	// row belongs to the keyboard hint and is never covered by graphics.
	x := l.left + l.middle + 5
	l.preview = image.Rect(x, 3, x+l.right, 3+max(0, l.content-1))
	return l
}
func (m Model) nativePane() bool {
	if m.display == nil || m.electronMode || m.showDevicePicker || m.showInstallPicker || m.showKillPicker || m.prompt.Active() {
		return false
	}
	backend := m.display.Backend()
	return (backend == imgrender.GraphicsKitty || backend == imgrender.GraphicsITerm) && m.mainLayout().valid
}
func (m Model) paneVisible() bool {
	_, ok := m.selectedPreview()
	return ok && len(m.paneImage.data) > 0
}
func (m Model) selectedError() string {
	p, ok := m.selectedPreview()
	if !ok {
		return ""
	}
	return m.previewErrors[p.FQN]
}
func (m *Model) syncPresentation(force bool) {
	if m.screens != nil {
		m.syncScreens(force)
		return
	}
	if m.fullscreen != nil {
		m.syncFullscreen(force)
		return
	}
	if force {
		m.paneImage.imageKey = ""
	}
	if !m.nativePane() {
		if m.display != nil {
			m.display.SetFrame(imgrender.Frame{})
		}
		return
	}
	m.paneImage.load(m, force)
	data := m.paneImage.data
	if !m.paneVisible() {
		data = nil
	}
	layout := imgrender.NewViewport().LayoutIn(m.paneImage.size, m.display.Geometry(), m.mainLayout().preview)
	m.display.SetFrame(imgrender.Frame{Active: true, PNG: data, Hash: m.paneImage.hash, Layout: layout})
}

type displayTickMsg struct{}
type displayProbeDoneMsg struct{}

func displayTick() tea.Cmd {
	return tea.Tick(33*time.Millisecond, func(time.Time) tea.Msg { return displayTickMsg{} })
}
func (m Model) startDisplay() tea.Cmd {
	if m.display == nil {
		return nil
	}
	return tea.Batch(func() tea.Msg { m.display.Probe(); return nil }, tea.Tick(250*time.Millisecond, func(time.Time) tea.Msg { return displayProbeDoneMsg{} }), displayTick())
}
func (m *Model) updateDisplay(msg tea.Msg) (bool, tea.Cmd) {
	switch msg := msg.(type) {
	case imgrender.TerminalReply:
		if m.display != nil {
			m.display.AcceptReply(msg)
		}
		return true, nil
	case displayProbeDoneMsg:
		if m.display != nil {
			m.display.FinishProbe()
		}
		return true, nil
	case displayTickMsg:
		if m.display == nil {
			return true, nil
		}
		m.displayPoll++
		g := imgrender.TerminalGeometry(m.display)
		if g.Columns != m.width || g.Rows != m.height {
			m.width = g.Columns
			m.height = g.Rows
			m.display.ObserveGeometry(g)
			m.display.QueryGeometry()
		}
		if m.displayPoll%30 == 0 {
			m.display.QueryGeometry()
		}
		m.display.Present()
		return true, displayTick()
	}
	return false, nil
}
