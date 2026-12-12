package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ignaciotcrespo/compose-preview-cli/internal/renderer"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/scanner"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/ui/screenshot"
)

func hostFixture(t *testing.T) *Model {
	t.Helper()
	t.Setenv("COMPOSE_PREVIEW_SHARED_DIR", t.TempDir())
	t.Setenv("COMPOSE_PREVIEW_CACHE_DIR", t.TempDir())
	first := scanner.PreviewFunc{FQN: "example.HomeKt.First", FunctionName: "First", Module: ":app"}
	second := scanner.PreviewFunc{FQN: "example.HomeKt.Second", FunctionName: "Second", Module: ":app"}
	result := scanner.ScanResult{Modules: []scanner.Module{{Name: ":app", Previews: []scanner.PreviewFunc{first, second}}}, AllPreviews: []scanner.PreviewFunc{first, second}}
	m := NewModel(result, t.TempDir(), Options{Target: ":app@debug"})
	m.renderQueue.Close()
	m.renderQueue = renderer.NewQueue(func(context.Context, []string) (renderer.Output, error) { return renderer.Output{}, nil }, 0)
	t.Cleanup(func() { m.Close() })
	return &m
}
func TestHostCompletionKeepsCurrentSelectionAndExpandsCases(t *testing.T) {
	m := hostFixture(t)
	if !m.host || len(m.devices) != 0 || m.showDevicePicker || m.needsBuild {
		t.Fatal("host requires a device or APK")
	}
	if m.rendererMode != renderer.Auto || m.hostRenderer == nil || m.hostRenderer.Status().Backend != renderer.Auto {
		t.Fatal("default TUI bypasses automatic renderer selection")
	}
	first := m.scanResult.AllPreviews[0]
	m.state.PreviewSel = 1 // User navigated while First was rendering.
	output := renderer.Output{Fingerprint: m.sourceFingerprint, Images: []renderer.Image{
		{MethodFQN: first.FQN, PreviewID: first.FQN + "_Dark", Case: "dark_0.png", PNG: []byte("dark0")},
		{MethodFQN: first.FQN, PreviewID: first.FQN + "_Dark", Case: "dark_1.png", PNG: []byte("dark1")},
	}}
	updated, _ := m.Update(hostRenderMsg{id: m.hostRequest, preview: first, result: renderer.Result{Output: output}})
	*m = updated.(Model)
	selected, _ := m.selectedPreview()
	if selected.FunctionName != "Second" {
		t.Fatalf("completion stole selection: %+v", selected)
	}
	previews := m.modules[0].Previews
	if len(previews) != 3 || previews[0].CacheKey() == previews[1].CacheKey() {
		t.Fatal("parameter provider cases not represented")
	}
	for _, p := range previews[:2] {
		if m.screenshotCache.Get(p.CacheKey()) == nil {
			t.Fatalf("case not cached: %+v", p)
		}
	}
	data, _ := os.ReadFile(filepath.Join(m.screenshotCache.SharedDir(), "state.json"))
	var state map[string]any
	json.Unmarshal(data, &state)
	if state["fqn"] != selected.FQN || state["hasScreenshot"] != false {
		t.Fatalf("wrong viewer publication: %s", data)
	}
}
func TestHostIgnoresObsoleteResultAndInvalidatesEdits(t *testing.T) {
	m := hostFixture(t)
	first := m.scanResult.AllPreviews[0]
	m.hostRequest = 2
	m.capturing = true
	updated, _ := m.Update(hostRenderMsg{id: 1, preview: first, result: renderer.Result{Output: renderer.Output{Images: []renderer.Image{{MethodFQN: first.FQN, PNG: []byte("obsolete")}}}}})
	*m = updated.(Model)
	if !m.capturing || len(m.modules[0].Previews) != 2 {
		t.Fatal("obsolete result changed model")
	}
	m.screenshotCache.Put(first.CacheKey(), []byte("old"))
	m.hostRendered = true
	m.updateHost(inputSnapshotMsg{fingerprint: "edited-generation"})
	if entry := m.screenshotCache.Get(first.CacheKey()); entry == nil || !entry.Dirty {
		t.Fatal("edit lost last-good image or dirty status")
	}
	if !m.capturing || m.hostRequest <= 2 {
		t.Fatal("edit did not queue a fresh render")
	}
}
func TestHostControlsRenderWithoutADB(t *testing.T) {
	m := hostFixture(t)
	if cmd := m.launchPreview(); cmd == nil {
		t.Fatal("Enter did not queue host render")
	}
	if cmd := m.captureScreenshot(); cmd == nil {
		t.Fatal("S did not queue latest host render")
	}
	if m.errorMsg != "" || !m.capturing {
		t.Fatalf("host rendering failed: %s", m.errorMsg)
	}
}

func TestBackgroundRenderPreservesFilteredSelection(t *testing.T) {
	m := hostFixture(t)
	first := m.scanResult.AllPreviews[0]
	m.state.Filter = "Second"
	m.state.PreviewSel = 0
	output := renderer.Output{Fingerprint: m.sourceFingerprint, Images: []renderer.Image{{MethodFQN: first.FQN, PreviewID: first.FQN + "_Dark", Case: "dark_0.png", PNG: []byte("png")}}}
	updated, _ := m.Update(hostRenderMsg{id: m.hostRequest, preview: first, result: renderer.Result{Output: output}})
	*m = updated.(Model)
	selected, ok := m.selectedPreview()
	if !ok || selected.FunctionName != "Second" {
		t.Fatalf("filtered selection lost: %+v", m.state)
	}
}

func TestHostRestoresCachedCasesAcrossSessionsAndOfflineEdits(t *testing.T) {
	m := hostFixture(t)
	initial := m.scanResult
	p, _ := m.selectedPreview()
	image := fullscreenPNG(t, color.NRGBA{B: 180, A: 255})
	output := renderer.Output{Fingerprint: m.sourceFingerprint, Images: []renderer.Image{
		{MethodFQN: p.FQN, PreviewID: p.FQN + "_Dark", Case: "Preview_0.png", PNG: image},
		{MethodFQN: p.FQN, PreviewID: p.FQN + "_Dark", Case: "Preview_1.png", PNG: image},
	}}
	if err := m.applyHostOutput(output); err != nil {
		t.Fatal(err)
	}
	for _, edited := range []bool{false, true} {
		if edited {
			if err := os.WriteFile(filepath.Join(m.projectRoot, "Source.kt"), []byte("// changed while closed"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		reopened := NewModel(initial, m.projectRoot, Options{Target: m.target})
		t.Cleanup(func() { reopened.Close() })
		previews := reopened.modules[0].Previews
		if len(previews) != 3 || previews[0].Case != "Preview_0.png" || previews[1].Case != "Preview_1.png" {
			t.Fatalf("rendered cases disappeared on restart: %+v", previews)
		}
		entry := reopened.screenshotCache.Get(previews[0].CacheKey())
		if entry == nil || !bytes.Equal(entry.PNGData, image) || entry.Dirty != edited {
			t.Fatalf("restart freshness mismatch (edited=%v): %+v", edited, entry)
		}
		if reopened.capturing || reopened.fullscreenPreview() != nil || reopened.capturing {
			t.Fatal("viewing a saved preview queued a render")
		}
		reopened.syncFullscreen(true)
		if !bytes.Equal(reopened.fullscreen.data, image) || reopened.fullscreen.dirty != edited {
			t.Fatal("fullscreen did not restore persisted image/freshness")
		}
	}
}

func TestHostReportsSnapshotWriteFailureInBothViewers(t *testing.T) {
	m := hostFixture(t)
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocked, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COMPOSE_PREVIEW_CACHE_DIR", blocked)
	m.screenshotCache = screenshot.NewCache(m.projectRoot, m.target, renderer.CacheBackend(m.rendererMode))
	p, _ := m.selectedPreview()
	updated, _ := m.Update(hostRenderMsg{id: m.hostRequest, preview: p, result: renderer.Result{Output: renderer.Output{
		Fingerprint: m.sourceFingerprint, Images: []renderer.Image{{MethodFQN: p.FQN, PNG: []byte("pixels")}},
	}}})
	*m = updated.(Model)
	if !strings.Contains(m.errorMsg, "cache rendered preview") || m.previewErrors[p.FQN] != m.errorMsg {
		t.Fatal("cache write failure was presented as a saved preview")
	}
	data, err := os.ReadFile(filepath.Join(m.screenshotCache.SharedDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	if state["error"] != m.errorMsg || state["hasScreenshot"] != false {
		t.Fatalf("cache failure missing from web viewer: %s", data)
	}
}
