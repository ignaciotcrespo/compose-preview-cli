package ui

import (
	"runtime"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

func recommendedHQTerminals(platform string) string {
	switch platform {
	case "darwin":
		return "iTerm2 / Kitty / Ghostty"
	case "windows":
		return "WezTerm"
	case "linux":
		return "Kitty / Ghostty / WezTerm"
	default:
		return "Kitty / WezTerm"
	}
}

// The warning is part of the existing view, never a modal or browser side effect.
// It disappears when HQ is available or the user is already using the web view.
func (m Model) hqGuidance(width, maxRows int) []string {
	if m.display == nil || m.electronMode || m.webServer != nil || width < 1 || maxRows < 1 {
		return nil
	}
	reason := m.display.HQFallbackReason()
	if reason == "" {
		return nil
	}
	var lines []string
	for _, text := range []string{"WARNING: " + reason, "Use --web for HQ previews.", "Try: " + recommendedHQTerminals(runtime.GOOS)} {
		line := ""
		for _, word := range strings.Fields(text) {
			if line != "" && ansi.StringWidth(line)+1+ansi.StringWidth(word) > width {
				lines = append(lines, ansi.Truncate(line, width, ""))
				line = ""
			}
			if line != "" {
				line += " "
			}
			line += word
		}
		if line != "" {
			lines = append(lines, ansi.Truncate(line, width, ""))
		}
	}
	if len(lines) > maxRows && maxRows < 3 {
		compact := []string{"WARNING: use --web"}
		if maxRows == 2 {
			compact = []string{"WARNING: HQ unknown", "Use --web for HQ"}
		}
		for i := range compact {
			compact[i] = ansi.Truncate(compact[i], width, "")
		}
		return compact
	}
	return lines[:min(len(lines), maxRows)]
}
