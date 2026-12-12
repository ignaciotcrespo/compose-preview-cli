package imgrender

import (
	"bytes"
	"strings"
	"testing"
)

func TestHQGuidanceWaitsForAutomaticDetection(t *testing.T) {
	t.Setenv("COMPOSE_PREVIEW_ELECTRON", "")
	var out bytes.Buffer
	d := testDisplay(&out, GraphicsAuto)
	d.backend = GraphicsText
	if d.HQFallbackReason() != "" {
		t.Fatal("warned before detection began")
	}
	d.Probe()
	if d.HQFallbackReason() != "" {
		t.Fatal("warned while terminal responses were pending")
	}
	d.FinishProbe()
	if reason := d.HQFallbackReason(); !strings.Contains(reason, "not detected") || strings.Contains(reason, "not supported") {
		t.Fatalf("timeout was described as unsupported hardware: %q", reason)
	}
	for _, backend := range []GraphicsMode{GraphicsKitty, GraphicsITerm} {
		d.backend = backend
		if d.HQFallbackReason() != "" {
			t.Fatal("recommended a fallback despite native graphics")
		}
	}
}

func TestHQGuidanceRespectsExplicitModesAndOutput(t *testing.T) {
	t.Setenv("COMPOSE_PREVIEW_ELECTRON", "")
	for _, mode := range []GraphicsMode{GraphicsText, GraphicsNone, GraphicsKitty, GraphicsITerm} {
		d := testDisplay(&bytes.Buffer{}, mode)
		d.Probe()
		d.FinishProbe()
		if d.HQFallbackReason() != "" {
			t.Fatalf("ignored explicit graphics mode %s", mode)
		}
	}
	redirected := NewDisplay(&bytes.Buffer{}, GraphicsAuto)
	redirected.FinishProbe()
	if redirected.HQFallbackReason() != "" {
		t.Fatal("showed an interactive recommendation on redirected output")
	}
	d := testDisplay(&bytes.Buffer{}, GraphicsAuto)
	d.backend = GraphicsText
	d.mux = true
	d.Probe()
	d.FinishProbe()
	if !strings.Contains(d.HQFallbackReason(), "tmux/screen") {
		t.Fatal("did not distinguish a filtered terminal connection")
	}
	t.Setenv("COMPOSE_PREVIEW_ELECTRON", "1")
	if d.HQFallbackReason() != "" {
		t.Fatal("recommended opening a browser inside the existing web view")
	}
}
