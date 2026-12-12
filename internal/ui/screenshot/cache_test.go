package screenshot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ignaciotcrespo/compose-preview-cli/internal/scanner"
)

func TestCacheIsolationFreshnessAndPublication(t *testing.T) {
	old := SharedDir
	SharedDir = t.TempDir()
	t.Cleanup(func() { SharedDir = old })
	t.Setenv("COMPOSE_PREVIEW_SHARED_DIR", "")
	t.Setenv("COMPOSE_PREVIEW_ELECTRON", "")
	root := t.TempDir()
	a := NewCache(root, ":app@debug", "android-cli")
	a.SetGeneration("build1")
	b := NewCache(t.TempDir(), ":app@debug", "android-cli")
	b.SetGeneration("build1")
	variant := NewCache(root, ":app@release", "android-cli")
	variant.SetGeneration("build1")
	p := scanner.PreviewFunc{FQN: "SameKt.Preview", PreviewID: "Dark", Case: "0.png"}
	if err := a.Put(p.CacheKey(), []byte("dark0")); err != nil {
		t.Fatal(err)
	}
	if b.Get(p.CacheKey()) != nil || variant.Get(p.CacheKey()) != nil {
		t.Fatal("cache leaked across projects/variants")
	}
	if _, err := os.Stat(filepath.Join(a.SharedDir(), "state.json")); !os.IsNotExist(err) {
		t.Fatal("storage changed the viewer selection")
	}
	second := p
	second.Case = "1.png"
	if a.Get(second.CacheKey()) != nil {
		t.Fatal("provider cases collided")
	}
	a.SignalSelection(p.CacheKey(), p.FQN)
	var state map[string]any
	data, _ := os.ReadFile(filepath.Join(a.SharedDir(), "state.json"))
	json.Unmarshal(data, &state)
	if state["hasScreenshot"] != true || state["fqn"] != p.FQN {
		t.Fatalf("bad viewer state %v", state)
	}
	a.SetGeneration("build2")
	if a.Get(p.CacheKey()) != nil {
		t.Fatal("old build image still current")
	}
	a.SignalSelection(p.CacheKey(), p.FQN)
	data, _ = os.ReadFile(filepath.Join(a.SharedDir(), "state.json"))
	json.Unmarshal(data, &state)
	if state["hasScreenshot"] != false {
		t.Fatal("viewer still displays obsolete build")
	}
	session := NewCache(root, ":app@debug", "android-cli")
	if session.Get(p.CacheKey()) != nil || session.SharedDir() == a.SharedDir() {
		t.Fatal("new session reused unverified pixels/viewer")
	}
}
