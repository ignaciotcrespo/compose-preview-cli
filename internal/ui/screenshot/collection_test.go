package screenshot

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCollectionPublishesOriginalsAndRetainsDirtyImages(t *testing.T) {
	t.Setenv("COMPOSE_PREVIEW_SHARED_DIR", t.TempDir())
	t.Setenv("COMPOSE_PREVIEW_CACHE_DIR", t.TempDir())
	c := NewCache()
	c.SetGeneration("first")
	items := []ViewerImage{{CacheKey: "compact-key", ID: "compact", Label: "Compact", WidthDp: 360, HeightDp: 800}, {CacheKey: "phone-key", ID: "phone", Label: "Phone", WidthDp: 412, HeightDp: 915}, {CacheKey: "tablet-key", ID: "tablet", Label: "Tablet", WidthDp: 840, HeightDp: 1180}}
	for _, item := range items {
		if err := c.Put(item.CacheKey, []byte("original PNG: "+item.ID)); err != nil {
			t.Fatal(err)
		}
	}
	read := func() struct {
		View             string
		CollectionID     string  `json:"collectionId"`
		FontScale        float64 `json:"fontScale"`
		Capturing, Dirty bool
		Error            string
		Previews         []ViewerImage
	} {
		t.Helper()
		var state struct {
			View             string
			CollectionID     string  `json:"collectionId"`
			FontScale        float64 `json:"fontScale"`
			Capturing, Dirty bool
			Error            string
			Previews         []ViewerImage
		}
		data, err := os.ReadFile(filepath.Join(c.SharedDir(), "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &state); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("compact-key")) {
			t.Fatal("raw cache key leaked into viewer state")
		}
		return state
	}
	c.SignalCollection("normal-board", "Screen sizes", 1, items, false, "")
	first := read()
	if first.View != "screens" || len(first.Previews) != 3 || first.FontScale != 1 {
		t.Fatal("collection metadata missing")
	}
	for _, item := range first.Previews {
		if !item.HasScreenshot || item.Dirty {
			t.Fatal("fresh original missing or marked dirty")
		}
		data, err := os.ReadFile(filepath.Join(c.SharedDir(), strings.TrimPrefix(item.Src, "/")))
		if err != nil || string(data) != "original PNG: "+item.ID {
			t.Fatal("viewer image was resized or came from another case")
		}
	}
	c.SetGeneration("edited")
	c.SignalCollection("normal-board", "Screen sizes", 1, items, true, "")
	dirty := read()
	if !dirty.Dirty || !dirty.Capturing || dirty.Previews[0].Src != first.Previews[0].Src {
		t.Fatal("edit lost the last-good original or its dirty state")
	}
	c.SignalCollection("normal-board", "Screen sizes", 1, items, false, "compile failed")
	failed := read()
	if !failed.Previews[0].HasScreenshot || !failed.Previews[0].Dirty || failed.Error != "compile failed" {
		t.Fatal("render failure discarded last-good images")
	}
	if err := c.Put("compact-key", []byte("new original PNG")); err != nil {
		t.Fatal(err)
	}
	c.SignalCollection("normal-board", "Screen sizes", 1, items, false, "")
	fresh := read()
	if fresh.Previews[0].Src == first.Previews[0].Src || fresh.Previews[0].Dirty {
		t.Fatal("updated original reused an immutable old URL")
	}
	old, _ := os.ReadFile(filepath.Join(c.SharedDir(), strings.TrimPrefix(first.Previews[0].Src, "/")))
	if string(old) != "original PNG: compact" {
		t.Fatal("in-flight old image URL changed its pixels")
	}
	c.SignalCollection("big-board", "Screen sizes", 2, items, false, "")
	if read().CollectionID == first.CollectionID {
		t.Fatal("font toggle did not change collection identity")
	}
	c.SignalSelection("compact-key", "Selected preview")
	if read().View != "preview" || len(read().Previews) != 0 {
		t.Fatal("closing sizes left stale collection metadata")
	}
}
