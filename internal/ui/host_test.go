package ui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ignaciotcrespo/compose-preview-cli/internal/renderer"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/scanner"
)

func hostFixture(t *testing.T) *Model {
	t.Helper()
	t.Setenv("COMPOSE_PREVIEW_SHARED_DIR", t.TempDir())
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
	if m.screenshotCache.Get(first.CacheKey()) != nil {
		t.Fatal("edit retained stale image")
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
