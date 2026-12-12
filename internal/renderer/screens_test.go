package renderer

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScreenQueueCarriesImmutableOptions(t *testing.T) {
	got := make(chan ScreenOptions, 1)
	q := NewQueue(func(ctx context.Context, _ []string) (Output, error) {
		got <- *screenOptions(ctx)
		return Output{}, nil
	}, 0)
	defer q.Close()
	options := ScreenOptions{FQN: testFQN, FontScale: 2}
	future := q.Submit(Request{FQNs: []string{testFQN}, Screens: &options})
	options.FontScale = 1
	if result := <-future; result.Err != nil {
		t.Fatal(result.Err)
	}
	if value := <-got; value.FontScale != 2 || value.FQN != testFQN {
		t.Fatal("queue lost configuration identity")
	}
}
func TestIdentifyScreensRejectsAmbiguousAndPartialResults(t *testing.T) {
	options := &ScreenOptions{FQN: testFQN, FontScale: 1}
	bare := testFQN[strings.LastIndex(testFQN, ".")+1:]
	legacy := Output{Images: []Image{{PreviewID: bare, Case: bare + "_2.png"}, {PreviewID: bare, Case: bare + "_0.png"}, {PreviewID: bare, Case: bare + "_1.png"}}}
	if err := identifyScreens(&legacy, options); err != nil {
		t.Fatal(err)
	}
	if legacy.Images[0].ScreenID != "tablet" || legacy.Images[1].ScreenID != "compact" {
		t.Fatal("relied on response sort order")
	}
	modern := Output{Images: []Image{{PreviewID: testFQN + "_screens-phone_abc"}, {PreviewID: testFQN + "_screens-tablet_def"}, {PreviewID: testFQN + "_screens-compact_ghi"}}}
	if err := identifyScreens(&modern, options); err != nil {
		t.Fatal(err)
	}
	modern.Images[1].PreviewID = modern.Images[0].PreviewID
	if err := identifyScreens(&modern, options); err == nil {
		t.Fatal("accepted duplicate configuration")
	}
	legacy.Images = legacy.Images[:2]
	if err := identifyScreens(&legacy, options); err == nil {
		t.Fatal("accepted incomplete set")
	}
}
func TestScreenOverlayCleanupRestoresOnlyItsOwnManifest(t *testing.T) {
	script, config, cleanup, err := prepareScreens(&ScreenOptions{FQN: testFQN, FontScale: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if _, err := os.Stat(script); err != nil {
		t.Fatal(err)
	}
	var request struct {
		Sizes     []ScreenSize `json:"sizes"`
		FontScale float64      `json:"fontScale"`
	}
	data, _ := os.ReadFile(config)
	if json.Unmarshal(data, &request) != nil || len(request.Sizes) != 3 || request.FontScale != 2 {
		t.Fatal("invalid overlay request")
	}
	dir := filepath.Dir(config)
	manifest := filepath.Join(t.TempDir(), "runfiles.json")
	original := []byte(`{"classpath":["original"]}`)
	_ = os.WriteFile(filepath.Join(dir, "manifest-path.txt"), []byte(manifest), 0600)
	_ = os.WriteFile(filepath.Join(dir, "original-manifest.json"), original, 0600)
	patched, _ := json.Marshal(map[string]any{"classpath": []string{filepath.Join(dir, "classes"), "original"}})
	_ = os.WriteFile(manifest, patched, 0600)
	cleanup()
	got, _ := os.ReadFile(manifest)
	if string(got) != string(original) {
		t.Fatal("left a deleted overlay in runfiles")
	}
}
