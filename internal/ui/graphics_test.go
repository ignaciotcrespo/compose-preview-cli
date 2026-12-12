package ui

import (
	"regexp"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/types"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/ui/imgrender"
)

func TestHQFallbackGuidesWithoutOpeningOrBlocking(t *testing.T) {
	t.Setenv("TMUX", "")
	t.Setenv("TERM", "xterm-256color")
	m, _ := paneFixture(t, imgrender.GraphicsAuto)
	if len(m.hqGuidance(80, 8)) != 0 {
		t.Fatal("showed a warning before the probe settled")
	}
	m.display.Probe()
	updated, cmd := m.Update(displayProbeDoneMsg{})
	*m = updated.(Model)
	if cmd != nil || m.webServer != nil || m.prompt.Active() || m.capturing {
		t.Fatal("detection opened a browser, interrupted input, or started a render")
	}
	for _, text := range []string{"WARNING:", "HQ images not detected", "Use --web for HQ previews.", "Try:"} {
		if !strings.Contains(m.View(), text) {
			t.Fatalf("normal pane omitted guidance %q", text)
		}
	}
	if compact := m.hqGuidance(20, 1); len(compact) != 1 || !strings.Contains(compact[0], "WARNING:") || !strings.Contains(compact[0], "--web") {
		t.Fatal("compact warning hid the recommended flag")
	}
	if text := strings.Join(m.hqGuidance(80, 8), "\n"); strings.Contains(text, "w:") || strings.Contains(text, "w web") {
		t.Fatal("warning recommended the w shortcut instead of --web")
	}
	m.state.Focus = types.PanelPreviews
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	*m = updated.(Model)
	if m.state.PreviewSel != 1 {
		t.Fatal("guidance blocked preview navigation")
	}
	m.state.PreviewSel = 0
	m.fullscreenPreview()
	m.syncPresentation(false)
	if !strings.Contains(m.View(), "Use --web for HQ previews.") || !strings.Contains(m.View(), "WARNING:") || !strings.Contains(m.View(), "Try:") {
		t.Fatal("fullscreen omitted web/terminal recommendations")
	}
	checkRows := func() {
		t.Helper()
		lines := strings.Split(m.View(), "\n")
		if len(lines) != m.height {
			t.Fatalf("guidance changed the view height: %d", len(lines))
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > m.width {
				t.Fatal("guidance wrapped past the terminal width")
			}
		}
	}
	checkRows()
	m.closeFullscreen()
	m.openScreens()
	m.syncPresentation(false)
	if !strings.Contains(m.View(), "Use --web for HQ previews.") || !strings.Contains(m.View(), "WARNING:") || !strings.Contains(m.View(), "Compact") || !strings.Contains(m.View(), "Tablet") {
		t.Fatal("size window hid guidance or a preview")
	}
	checkRows()
	updated, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	*m = updated.(Model)
	checkRows()
	guidance := m.hqGuidance(79, 20)
	if m.screenBounds()[0].Min.Y < 2+len(guidance) {
		t.Fatal("thumbnail grid overlaps its recommendation")
	}
	m.errorMsg = "Kotlin compilation failed"
	if !strings.Contains(m.View(), m.errorMsg) {
		t.Fatal("guidance hid the actual rendering error")
	}
}

func TestHQFallbackDisappearsWhenGraphicsAreConfirmed(t *testing.T) {
	t.Setenv("TMUX", "")
	t.Setenv("TERM", "xterm-256color")
	m, out := paneFixture(t, imgrender.GraphicsAuto)
	m.display.Probe()
	query := regexp.MustCompile(`a=q,i=([0-9]+)`).FindStringSubmatch(out.String())
	if len(query) != 2 {
		t.Fatal("native graphics probe was not sent")
	}
	m.display.AcceptReply(imgrender.TerminalReply{Sequence: "\x1b_Gi=" + query[1] + ";OK\x1b\\"})
	m.display.FinishProbe()
	m.syncPresentation(true)
	if m.display.Backend() != imgrender.GraphicsKitty || len(m.hqGuidance(80, 10)) != 0 || strings.Contains(m.View(), "HQ images not detected") {
		t.Fatal("confirmed native graphics still showed fallback recommendations")
	}
	for _, mode := range []imgrender.GraphicsMode{imgrender.GraphicsText, imgrender.GraphicsNone} {
		m, _ := paneFixture(t, mode)
		m.display.FinishProbe()
		if len(m.hqGuidance(80, 10)) != 0 {
			t.Fatal("warned about an intentional text/disabled mode")
		}
	}
}

func TestHQTerminalRecommendationsMatchThePlatform(t *testing.T) {
	for platform, want := range map[string]string{"darwin": "iTerm2", "linux": "Kitty", "windows": "WezTerm"} {
		if !strings.Contains(recommendedHQTerminals(platform), want) {
			t.Fatalf("wrong recommendation for %s", platform)
		}
	}
}
