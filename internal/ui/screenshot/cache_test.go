package screenshot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/ignaciotcrespo/compose-preview-cli/internal/scanner"
)

func TestCacheIsolationFreshnessAndPublication(t *testing.T) {
	old := SharedDir
	SharedDir = t.TempDir()
	t.Cleanup(func() { SharedDir = old })
	t.Setenv("COMPOSE_PREVIEW_SHARED_DIR", "")
	t.Setenv("COMPOSE_PREVIEW_CACHE_DIR", t.TempDir())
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
	if entry := a.Get(p.CacheKey()); entry == nil || !entry.Dirty || string(entry.PNGData) != "dark0" {
		t.Fatal("old build image was lost or not marked dirty")
	}
	a.SignalSelection(p.CacheKey(), p.FQN)
	data, _ = os.ReadFile(filepath.Join(a.SharedDir(), "state.json"))
	json.Unmarshal(data, &state)
	if state["hasScreenshot"] != true || state["dirty"] != true {
		t.Fatal("viewer did not retain a dirty image")
	}
	session := NewCache(root, ":app@debug", "android-cli")
	session.SetGeneration("build1")
	if entry := session.Get(p.CacheKey()); entry == nil || entry.Dirty || string(entry.PNGData) != "dark0" || session.SharedDir() == a.SharedDir() {
		t.Fatal("new session did not restore unchanged image with its own viewer")
	}
	session.SignalCapturing(p.FQN, p.CacheKey())
	data, _ = os.ReadFile(filepath.Join(session.SharedDir(), "state.json"))
	json.Unmarshal(data, &state)
	if state["hasScreenshot"] != true || state["capturing"] != true {
		t.Fatal("refresh removed last-good image")
	}
	session.SignalError(p.FQN, "build failed", p.CacheKey())
	data, _ = os.ReadFile(filepath.Join(session.SharedDir(), "state.json"))
	json.Unmarshal(data, &state)
	if state["hasScreenshot"] != true || state["dirty"] != true || state["error"] != "build failed" {
		t.Fatal("failure removed last-good image or diagnostics")
	}
	session.SetGeneration("build2")
	if entry := session.Get(p.CacheKey()); entry == nil || !entry.Dirty {
		t.Fatal("restart lost dirty status")
	}
	if err := session.Put(p.CacheKey(), []byte("fresh")); err != nil {
		t.Fatal(err)
	}
	if entry := session.Get(p.CacheKey()); entry == nil || entry.Dirty {
		t.Fatal("successful refresh stayed dirty")
	}
}

func TestConcurrentSnapshotsKeepPixelsAndFingerprintTogether(t *testing.T) {
	t.Setenv("COMPOSE_PREVIEW_CACHE_DIR", t.TempDir())
	t.Setenv("COMPOSE_PREVIEW_SHARED_DIR", t.TempDir())
	root := t.TempDir()
	a, b := NewCache(root, "@debug", "cli"), NewCache(root, "@debug", "cli")
	a.SetGeneration("a")
	b.SetGeneration("b")
	var wg sync.WaitGroup
	for _, cache := range []*Cache{a, b} {
		wg.Add(1)
		go func(c *Cache) {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				if err := c.Put("preview", []byte(c.generation)); err != nil {
					t.Error(err)
					return
				}
				entry := c.Get("preview")
				if entry == nil || string(entry.PNGData) != entry.Generation {
					t.Errorf("mixed snapshot: %+v", entry)
					return
				}
			}
		}(cache)
	}
	wg.Wait()
	if err := os.WriteFile(a.path("preview"), []byte("interrupted/corrupt snapshot"), 0600); err != nil {
		t.Fatal(err)
	}
	if entry := a.Get("preview"); entry != nil {
		t.Fatalf("corrupt snapshot accepted: %+v", entry)
	}
}
