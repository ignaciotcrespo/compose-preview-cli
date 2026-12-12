package main

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/server"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/ui/screenshot"
)

func TestWebScreenSizesUseOriginalPNGsAndSharedControls(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix PTY harness")
	}
	base := t.TempDir()
	root := filepath.Join(base, "project")
	source := filepath.Join(root, "src/main/kotlin/com/example/Preview.kt")
	if err := os.MkdirAll(filepath.Dir(source), 0700); err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string]string{filepath.Join(root, "settings.gradle.kts"): "rootProject.name = \"sample\"", filepath.Join(root, "build.gradle.kts"): "", source: "package com.example\n@Preview\n@Composable\nfun SamplePreview() {}\n"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(base, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nexec '" + strings.ReplaceAll(executable, "'", "'\\''") + "' -test.run=^TestFullscreenAndroidProcess$ -- \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "android"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"COMPOSE_TEST_FULLSCREEN": "1", "COMPOSE_TEST_PROJECT": root, "COMPOSE_TEST_SOURCE": source, "COMPOSE_TEST_COUNTER": filepath.Join(base, "renders"), "COMPOSE_TEST_GRAPHICS": "text", "COMPOSE_PREVIEW_CACHE_DIR": filepath.Join(base, "cache"), "PATH": bin + string(os.PathListSeparator) + os.Getenv("PATH"), "TERM_PROGRAM": "", "LC_TERMINAL": "", "TMUX": ""} {
		t.Setenv(key, value)
	}
	shared := filepath.Join(base, "viewer")
	srv := server.New(0, executable, "-test.run=^TestFullscreenAppProcess$", server.Options{SharedDir: shared, PollInterval: 10 * time.Millisecond})
	t.Cleanup(srv.Stop)
	if _, err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(srv.URL(), "http:", "ws:", 1)+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })
	var transcript bytes.Buffer
	var mu sync.Mutex
	go func() {
		for {
			_, data, err := ws.ReadMessage()
			if err != nil {
				return
			}
			mu.Lock()
			transcript.Write(data)
			mu.Unlock()
		}
	}()
	text := func() string { mu.Lock(); defer mu.Unlock(); return transcript.String() }
	wait := func(label string, predicate func() bool) {
		t.Helper()
		deadline := time.Now().Add(12 * time.Second)
		for time.Now().Before(deadline) {
			if predicate() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		out := text()
		if len(out) > 1500 {
			out = out[len(out)-1500:]
		}
		t.Fatalf("timeout %s: %s", label, out)
	}
	type state struct {
		View         string
		CollectionID string  `json:"collectionId"`
		FontScale    float64 `json:"fontScale"`
		Capturing    bool
		Previews     []screenshot.ViewerImage
	}
	current := func() state {
		var value state
		data, _ := os.ReadFile(filepath.Join(shared, "state.json"))
		_ = json.Unmarshal(data, &value)
		return value
	}
	ready := func(scale float64) bool {
		s := current()
		if s.View != "screens" || s.FontScale != scale || s.Capturing || len(s.Previews) != 3 {
			return false
		}
		for _, p := range s.Previews {
			if !p.HasScreenshot {
				return false
			}
		}
		return true
	}
	send := func(input string) {
		t.Helper()
		if err := ws.WriteMessage(websocket.TextMessage, []byte(input)); err != nil {
			t.Fatal(err)
		}
	}
	wait("web TUI", func() bool { return strings.Contains(text(), "Compose Preview Browser") })
	offset := len(text())
	send("s")
	wait("three HQ originals", func() bool { return ready(1) })
	normal := current()
	for _, image := range normal.Previews {
		response, err := http.Get(srv.URL() + image.Src)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		config, err := png.DecodeConfig(bytes.NewReader(data))
		if response.StatusCode != http.StatusOK || err != nil || config.Width != image.WidthDp || config.Height != image.HeightDp {
			t.Fatalf("image %s was a thumbnail instead of the original: %v %v", image.ID, config, err)
		}
	}
	wait("web control view", func() bool { return strings.Contains(text()[offset:], "HQ previews are in the browser image area.") })
	if strings.Contains(text()[offset:], "▀") {
		t.Fatal("embedded terminal duplicated the web grid with text thumbnails")
	}
	send("b")
	wait("big font originals", func() bool { return ready(2) })
	big := current()
	if big.CollectionID == normal.CollectionID {
		t.Fatal("font mode identity did not change")
	}
	for i, image := range big.Previews {
		if image.Src == normal.Previews[i].Src {
			t.Fatal("font toggle reused normal-font pixels")
		}
	}
	send("\x1b")
	wait("normal viewer restored", func() bool { return current().View == "preview" })
	if len(current().Previews) != 0 {
		t.Fatal("closing size mode left the old collection visible")
	}
}
