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

	"github.com/ignaciotcrespo/compose-preview-cli/internal/scanner"
)

var SharedDir = filepath.Join(os.TempDir(), "compose-preview")

type Entry struct {
	PNGData    []byte
	CapturedAt time.Time
	Generation string
	Dirty      bool `json:"-"`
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

func scopeID(root, target, backend string) string {
	abs, _ := filepath.Abs(root)
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	data, _ := json.Marshal([]string{abs, target, backend})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// ViewerDir isolates projects, build variants, and rendering backends. The
// shared viewer protocol (state.json/current.png) remains unchanged.
func ViewerDir(root, target, backend string) string {
	return filepath.Join(SharedDir, scopeID(root, target, backend))
}

// StorageDir is durable across launches; per-session web state stays in SharedDir.
func StorageDir() string {
	if dir := os.Getenv("COMPOSE_PREVIEW_CACHE_DIR"); dir != "" {
		return dir
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "compose-preview")
}

type Cache struct {
	mu                         sync.RWMutex
	dir, sharedDir, generation string
}

func NewCache(scope ...string) *Cache {
	shared, storage := SharedDir, filepath.Join(StorageDir(), "unscoped")
	if len(scope) == 3 {
		id := scopeID(scope[0], scope[1], scope[2])
		shared = filepath.Join(SharedDir, id)
		storage = filepath.Join(StorageDir(), id)
	}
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
	return &Cache{dir: filepath.Join(storage, "snapshots-v1"), sharedDir: viewer}
}
func (c *Cache) SharedDir() string { return c.sharedDir }
func (c *Cache) SetGeneration(generation string) {
	c.mu.Lock()
	c.generation = generation
	c.mu.Unlock()
}
func (c *Cache) path(key string) string {
	return filepath.Join(c.dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(key))))
}
func (c *Cache) Get(key string) *Entry {
	data, err := readSnapshot(c.path(key))
	if err != nil {
		return nil
	}
	var entry Entry
	if json.Unmarshal(data, &entry) != nil || len(entry.PNGData) == 0 {
		return nil
	}
	c.mu.RLock()
	entry.Dirty = c.generation == "" || entry.Generation != c.generation
	c.mu.RUnlock()
	return &entry
}

// Has is used for list markers without repeatedly loading full PNGs on redraw.
func (c *Cache) Has(key string) bool {
	info, err := os.Stat(c.path(key))
	return err == nil && info.Mode().IsRegular()
}

// PNG and fingerprint are committed in one atomic snapshot so a reader can
// never associate another process's pixels with the wrong generation.
func (c *Cache) Put(key string, data []byte) error {
	c.mu.RLock()
	generation := c.generation
	c.mu.RUnlock()
	entry := Entry{PNGData: data, CapturedAt: time.Now(), Generation: generation}
	encoded, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	return atomicWrite(c.path(key), encoded)
}

// Rendered cases have canonical IDs absent from the initial discovery catalog.
// Persist them with their keys so the next frontend can find every cached case.
func (c *Cache) SavePreviews(fqn string, previews []scanner.PreviewFunc) error {
	data, err := json.Marshal(previews)
	if err != nil {
		return err
	}
	return atomicWrite(c.path("catalog:"+fqn), data)
}
func (c *Cache) Previews(fqn string) []scanner.PreviewFunc {
	data, err := readSnapshot(c.path("catalog:" + fqn))
	if err != nil {
		return nil
	}
	var previews []scanner.PreviewFunc
	if json.Unmarshal(data, &previews) != nil {
		return nil
	}
	var available []scanner.PreviewFunc
	for _, preview := range previews {
		if preview.FQN == fqn && c.Has(preview.CacheKey()) {
			available = append(available, preview)
		}
	}
	return available
}

func (c *Cache) SignalSelection(key string, label ...string) {
	fqn := key
	if len(label) > 0 {
		fqn = label[0]
	}
	c.signal(key, fqn, false, "")
}
func (c *Cache) SignalCapturing(fqn string, key ...string) {
	selected := fqn
	if len(key) > 0 {
		selected = key[0]
	}
	c.signal(selected, fqn, true, "")
}
func (c *Cache) SignalError(fqn, message string, key ...string) {
	selected := fqn
	if len(key) > 0 {
		selected = key[0]
	}
	c.signal(selected, fqn, false, message)
}
func (c *Cache) signal(key, fqn string, capturing bool, message string) {
	c.publish(c.viewerState(key, fqn, capturing, message))
}

// ViewerImage describes an original PNG in a browser collection. CacheKey never
// leaves this process; the browser receives an immutable, session-local URL.
type ViewerImage struct {
	CacheKey      string `json:"-"`
	ID            string `json:"id"`
	Label         string `json:"label"`
	WidthDp       int    `json:"widthDp"`
	HeightDp      int    `json:"heightDp"`
	Src           string `json:"src,omitempty"`
	HasScreenshot bool   `json:"hasScreenshot"`
	Dirty         bool   `json:"dirty"`
	Age           string `json:"age,omitempty"`
}

func (c *Cache) SignalCollection(key, label string, fontScale float64, images []ViewerImage, capturing bool, message string) {
	state := c.viewerState(key, label, capturing, message)
	state["view"] = "screens"
	state["collectionId"] = fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
	state["fontScale"] = fontScale
	items := append([]ViewerImage(nil), images...)
	for i := range items {
		item := &items[i]
		entry := c.Get(item.CacheKey)
		if entry == nil {
			continue
		}
		name := fmt.Sprintf("%x.png", sha256.Sum256(entry.PNGData))
		path := filepath.Join(c.sharedDir, "images", name)
		if info, err := os.Stat(path); err != nil || info.Size() != int64(len(entry.PNGData)) {
			if err := atomicWrite(path, entry.PNGData); err != nil {
				state["error"] = err.Error()
				continue
			}
		}
		item.Src = "/images/" + name
		item.HasScreenshot = true
		item.Dirty = entry.Dirty || message != ""
		item.Age = entry.Age()
		if item.Dirty {
			state["dirty"] = true
		}
	}
	state["previews"] = items
	c.publish(state)
}

func (c *Cache) viewerState(key, fqn string, capturing bool, message string) map[string]any {
	entry := c.Get(key)
	state := map[string]any{"view": "preview", "fqn": fqn, "hasScreenshot": entry != nil, "capturing": capturing, "timestamp": time.Now().UnixNano()}
	if message != "" {
		state["error"] = message
	}
	if entry != nil {
		if err := atomicWrite(filepath.Join(c.sharedDir, "current.png"), entry.PNGData); err != nil {
			state["error"], state["hasScreenshot"] = err.Error(), false
			_ = os.Remove(filepath.Join(c.sharedDir, "current.png"))
		}
		state["dirty"] = entry.Dirty || message != ""
		state["age"] = entry.Age()
		state["capturedAt"] = entry.CapturedAt.Format("15:04:05")
	} else {
		_ = os.Remove(filepath.Join(c.sharedDir, "current.png"))
	}
	return state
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
	return replaceSnapshot(f.Name(), path)
}
