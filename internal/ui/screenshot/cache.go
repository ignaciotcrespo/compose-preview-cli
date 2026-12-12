// Package screenshot stores preview images and publishes selection state to viewers.
package screenshot

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var SharedDir = filepath.Join(os.TempDir(), "compose-preview")

type Entry struct {
	PNGData    []byte
	CapturedAt time.Time
}

func (e *Entry) Age() string {
	d := time.Since(e.CapturedAt)
	if d < time.Minute {
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh ago", int(d.Hours()))
}

// ViewerDir isolates projects, build variants, and rendering backends. The
// shared viewer protocol (state.json/current.png) remains unchanged.
func ViewerDir(root, target, backend string) string {
	abs, _ := filepath.Abs(root)
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	data, _ := json.Marshal([]string{abs, target, backend})
	return filepath.Join(SharedDir, fmt.Sprintf("%x", sha256.Sum256(data)))
}

type Cache struct {
	mu                         sync.RWMutex
	dir, sharedDir, generation string
}

func NewCache(scope ...string) *Cache {
	shared := SharedDir
	if len(scope) == 3 {
		shared = ViewerDir(scope[0], scope[1], scope[2])
	}
	// A new session must build before claiming freshness: external dependency and
	// environment changes cannot be detected by a workspace-only fingerprint.
	viewer := os.Getenv("COMPOSE_PREVIEW_SHARED_DIR")
	if viewer == "" && os.Getenv("COMPOSE_PREVIEW_ELECTRON") == "1" {
		viewer = SharedDir
	}
	if viewer == "" {
		os.MkdirAll(shared, 0755)
		viewer, _ = os.MkdirTemp(shared, "viewer-")
		if viewer == "" {
			viewer = shared
		}
	}
	return &Cache{dir: filepath.Join(shared, "screenshots"), sharedDir: viewer, generation: fmt.Sprint(time.Now().UnixNano())}
}
func (c *Cache) SharedDir() string { return c.sharedDir }
func (c *Cache) SetGeneration(generation string) {
	c.mu.Lock()
	previous := c.generation
	c.generation = generation
	c.mu.Unlock()
	// Input generations are local to a session. Retire its old images rather than
	// leaving a PNG for every edit on disk; other sessions have different keys.
	if previous != generation {
		_ = os.RemoveAll(c.generationDir(previous))
	}
}
func (c *Cache) generationDir(generation string) string {
	return filepath.Join(c.dir, fmt.Sprintf("%x", sha256.Sum256([]byte(generation))))
}
func (c *Cache) path(key string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return filepath.Join(c.generationDir(c.generation), fmt.Sprintf("%x.png", sha256.Sum256([]byte(key))))
}
func (c *Cache) Get(key string) *Entry {
	path := c.path(key)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	return &Entry{PNGData: data, CapturedAt: info.ModTime()}
}

// Has is used for list markers without repeatedly loading full PNGs on redraw.
func (c *Cache) Has(key string) bool {
	info, err := os.Stat(c.path(key))
	return err == nil && info.Mode().IsRegular()
}

// Put only stores an image. Selection publication is separate so background
// renders can never change the preview currently displayed by the browser.
func (c *Cache) Put(key string, data []byte) error { return atomicWrite(c.path(key), data) }

func (c *Cache) SignalSelection(key string, label ...string) {
	fqn := key
	if len(label) > 0 {
		fqn = label[0]
	}
	entry := c.Get(key)
	state := map[string]any{"fqn": fqn, "hasScreenshot": entry != nil, "timestamp": time.Now().UnixNano()}
	if entry != nil {
		if err := atomicWrite(filepath.Join(c.sharedDir, "current.png"), entry.PNGData); err != nil {
			c.SignalError(fqn, err.Error())
			return
		}
		state["age"] = entry.Age()
		state["capturedAt"] = entry.CapturedAt.Format("15:04:05")
	}
	if entry == nil {
		_ = os.Remove(filepath.Join(c.sharedDir, "current.png"))
	}
	c.publish(state)
}
func (c *Cache) SignalCapturing(fqn string) {
	_ = os.Remove(filepath.Join(c.sharedDir, "current.png"))
	c.publish(map[string]any{"fqn": fqn, "hasScreenshot": false, "capturing": true, "timestamp": time.Now().UnixNano()})
}
func (c *Cache) SignalError(fqn, message string) {
	_ = os.Remove(filepath.Join(c.sharedDir, "current.png"))
	c.publish(map[string]any{"fqn": fqn, "hasScreenshot": false, "error": message, "timestamp": time.Now().UnixNano()})
}
func (c *Cache) publish(state map[string]any) {
	data, _ := json.Marshal(state)
	_ = atomicWrite(filepath.Join(c.sharedDir, "state.json"), data)
}
func atomicWrite(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".preview-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
