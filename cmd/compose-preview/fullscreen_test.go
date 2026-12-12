package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/server"
)

// Real PTY integration: the fake Android executable produces deterministic PNGs
// from source contents. No SDK, private sample project or emulator is required.
func TestManagedPaneAndFullscreenPTY(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix PTY harness; Windows is cross-compiled separately")
	}
	base := t.TempDir()
	root := filepath.Join(base, "project")
	source := filepath.Join(root, "src/main/kotlin/com/example/Preview.kt")
	counter := filepath.Join(base, "renders.log")
	if err := os.MkdirAll(filepath.Dir(source), 0755); err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string]string{filepath.Join(root, "settings.gradle.kts"): "rootProject.name = \"sample\"", filepath.Join(root, "build.gradle.kts"): "", source: "package com.example\n@Preview\n@Composable\nfun SamplePreview() {}\n"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(base, "bin")
	os.MkdirAll(bin, 0755)
	script := "#!/bin/sh\nexec '" + strings.ReplaceAll(exe, "'", "'\\''") + "' -test.run=^TestFullscreenAndroidProcess$ -- \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "android"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestFullscreenAppProcess$")
	cmd.Env = append(os.Environ(), "COMPOSE_TEST_FULLSCREEN=1", "COMPOSE_TEST_PROJECT="+root, "COMPOSE_TEST_SOURCE="+source, "COMPOSE_TEST_COUNTER="+counter, "COMPOSE_PREVIEW_SHARED_DIR="+filepath.Join(base, "viewer"), "COMPOSE_PREVIEW_CACHE_DIR="+filepath.Join(base, "cache"), "TERM=xterm-256color", "TERM_PROGRAM=", "LC_TERMINAL=", "COMPOSE_PREVIEW_ELECTRON=", "TMUX=", "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	tty, err := pty.Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	defer func() {
		if cmd.Process != nil {
			cmd.Process.Kill()
		}
	}()
	if err := pty.Setsize(tty, &pty.Winsize{Rows: 40, Cols: 120}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var transcript bytes.Buffer
	stop := make(chan struct{})
	go func() {
		defer close(stop)
		queries := map[string]bool{}
		geometryCount := 0
		for {
			data := make([]byte, 65536)
			n, e := tty.Read(data)
			if n > 0 {
				mu.Lock()
				transcript.Write(data[:n])
				text := transcript.String()
				mu.Unlock()
				count := strings.Count(text, "\x1b[16t")
				for geometryCount < count {
					tty.Write([]byte("\x1b[6;16;8t"))
					geometryCount++
				}
				for _, match := range regexp.MustCompile(`a=q,i=([0-9]+)`).FindAllStringSubmatch(text, -1) {
					if !queries[match[1]] {
						queries[match[1]] = true
						tty.Write([]byte("\x1b_Gi=" + match[1] + ";OK\x1b\\"))
					}
				}
			}
			if e != nil {
				return
			}
		}
	}()
	snapshot := func() string { mu.Lock(); defer mu.Unlock(); return transcript.String() }
	wait := func(label string, predicate func(string) bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			if predicate(snapshot()) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		text := snapshot()
		if len(text) > 2500 {
			text = text[len(text)-2500:]
		}
		t.Fatalf("timeout waiting for %s: %q", label, text)
	}
	countRenders := func() int { data, _ := os.ReadFile(counter); return strings.Count(string(data), "\n") }
	placement := regexp.MustCompile(`\x1b\[([0-9]+);([0-9]+)H\x1b_Ga=p,[^\x1b]*,c=([0-9]+),r=([0-9]+)\x1b\\`)
	panePlaced := func(output string, bounds image.Rectangle) bool {
		matches := placement.FindAllStringSubmatch(output, -1)
		if len(matches) == 0 {
			return false
		}
		for _, match := range matches {
			row, _ := strconv.Atoi(match[1])
			col, _ := strconv.Atoi(match[2])
			cols, _ := strconv.Atoi(match[3])
			rows, _ := strconv.Atoi(match[4])
			if !image.Rect(col-1, row-1, col-1+cols, row-1+rows).In(bounds) {
				return false
			}
		}
		return true
	}
	wait("TUI", func(s string) bool { return strings.Contains(s, "Compose Preview Browser") })
	tty.Write([]byte("\r"))
	wait("native pane image", func(s string) bool {
		return strings.Contains(s, "Preview (kitty)") && panePlaced(s, image.Rect(74, 3, 119, 31))
	})
	if countRenders() != 1 {
		t.Fatalf("pane did not render exactly once: %d", countRenders())
	}
	initialUploads := strings.Count(snapshot(), "a=t,f=100")
	tty.Write([]byte("f"))
	wait("fullscreen image", func(s string) bool { return strings.Contains(s, " · kitty · fit") })
	if strings.Count(snapshot(), "a=t,f=100") != initialUploads {
		t.Fatal("opening fullscreen reuploaded the pane image")
	}
	viewer := server.New(0, exe, root, server.Options{SharedDir: filepath.Join(base, "viewer"), ViewerOnly: true})
	if _, err := viewer.Start(); err != nil {
		t.Fatal(err)
	}
	defer viewer.Stop()
	fetchWeb := func() []byte {
		t.Helper()
		response, err := http.Get(viewer.URL() + "/screenshot")
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != http.StatusOK {
			t.Fatal("web PNG unavailable", err)
		}
		return data
	}
	firstWeb := fetchWeb()
	tty.Write([]byte("1"))
	wait("1:1", func(s string) bool { return strings.Contains(s, " · 100%") })
	tty.Write([]byte("+"))
	wait("zoom", func(s string) bool { return strings.Contains(s, " · 125%") })
	tty.Write([]byte("\x1b[C"))
	wait("pan", func(s string) bool { return regexp.MustCompile(`x=[1-9][0-9]*`).MatchString(s) })
	if countRenders() != 1 {
		t.Fatal("image controls triggered a build")
	}
	if strings.Count(snapshot(), "a=t,f=100") != initialUploads {
		t.Fatal("zoom/pan reuploaded unchanged source PNG")
	}
	if err := pty.Setsize(tty, &pty.Winsize{Rows: 30, Cols: 90}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if countRenders() != 1 {
		t.Fatal("resize triggered a build")
	}
	original, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, append(original, []byte("// source edit\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	wait("live fullscreen refresh", func(s string) bool { return countRenders() == 2 && strings.Count(s, "a=t,f=100") > initialUploads })
	if bytes.Equal(firstWeb, fetchWeb()) {
		t.Fatal("fullscreen refresh did not update the existing web viewer")
	}
	returnOffset := len(snapshot())
	returnUploads := strings.Count(snapshot(), "a=t,f=100")
	tty.Write([]byte("\x1b"))
	wait("return to native pane", func(s string) bool {
		return panePlaced(s[returnOffset:], image.Rect(56, 3, 89, 21))
	})
	if strings.Count(snapshot(), "a=t,f=100") != returnUploads || countRenders() != 2 {
		t.Fatal("returning to the pane rebuilt or reuploaded the preview")
	}
	// Resizing in the main TUI must move its graphics into the new pane,
	// without using fullscreen coordinates or running another render.
	resizeOffset := len(snapshot())
	if err := pty.Setsize(tty, &pty.Winsize{Rows: 40, Cols: 120}); err != nil {
		t.Fatal(err)
	}
	wait("pane resize", func(s string) bool { return panePlaced(s[resizeOffset:], image.Rect(74, 3, 119, 31)) })
	secondWeb := fetchWeb()
	if err := os.WriteFile(source, append(original, []byte("// pane source edit\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	wait("live pane refresh", func(s string) bool {
		return countRenders() == 3 && strings.Count(s, "a=t,f=100") > returnUploads
	})
	if bytes.Equal(secondWeb, fetchWeb()) {
		t.Fatal("pane refresh did not update the existing web viewer")
	}
	mainWeb := fetchWeb()
	sizesOffset := len(snapshot())
	tty.Write([]byte("s"))
	wait("three screen sizes", func(s string) bool {
		return countRenders() == 4 && strings.Contains(s[sizesOffset:], "Screen sizes") && strings.Count(s[sizesOffset:], "a=t,f=100") >= 3
	})
	normalSizesWeb := fetchWeb()
	if bytes.Equal(mainWeb, normalSizesWeb) {
		t.Fatal("web viewer did not receive the size sheet")
	}
	fontOffset := len(snapshot())
	tty.Write([]byte("b"))
	wait("big fonts", func(s string) bool {
		return countRenders() == 5 && strings.Contains(s[fontOffset:], "Fonts: 200%") && strings.Count(s[fontOffset:], "a=t,f=100") >= 3
	})
	if bytes.Equal(normalSizesWeb, fetchWeb()) {
		t.Fatal("font toggle did not change the web image")
	}
	fontOffset = len(snapshot())
	tty.Write([]byte("b"))
	wait("cached normal fonts", func(s string) bool { return strings.Contains(s[fontOffset:], "Fonts: 100%") })
	if countRenders() != 5 || !bytes.Equal(normalSizesWeb, fetchWeb()) {
		t.Fatal("font toggle rebuilt instead of restoring its cached images")
	}
	backOffset := len(snapshot())
	tty.Write([]byte("\x1b"))
	wait("main pane after sizes", func(s string) bool { return strings.Contains(s[backOffset:], "Compose Preview Browser") })
	if !bytes.Equal(mainWeb, fetchWeb()) {
		t.Fatal("closing screen sizes did not restore the selected preview in web")
	}
	tty.Write([]byte("q"))
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case e := <-exited:
		if e != nil {
			text := snapshot()
			if start := strings.Index(text, "WARNING: DATA RACE"); start >= 0 {
				text = text[start:min(len(text), start+9000)]
			} else if len(text) > 2500 {
				text = text[len(text)-2500:]
			}
			t.Fatalf("%v\n%s", e, text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("TUI did not exit")
	}
	<-stop
	if !strings.Contains(snapshot(), "a=d,d=I,i=") {
		t.Fatal("owned terminal image was not cleaned up")
	}
	if strings.Contains(snapshot(), "compose-preview-frame=") {
		t.Fatal("internal layout synchronization marker reached the terminal")
	}
	// Start a separate CLI process with the original discovery catalog. The
	// saved canonical case must appear without an Enter key or render request.
	reopened := exec.Command(exe, "-test.run=^TestFullscreenAppProcess$")
	reopened.Env = append(cmd.Env, "COMPOSE_TEST_GRAPHICS=kitty", "COMPOSE_PREVIEW_SHARED_DIR="+filepath.Join(base, "reopened-viewer"))
	reopenedTTY, err := pty.Start(reopened)
	if err != nil {
		t.Fatal(err)
	}
	defer reopenedTTY.Close()
	defer reopened.Process.Kill()
	if err := pty.Setsize(reopenedTTY, &pty.Winsize{Rows: 40, Cols: 120}); err != nil {
		t.Fatal(err)
	}
	var reopenedMu sync.Mutex
	var reopenedOutput bytes.Buffer
	reopenedDone := make(chan struct{})
	go func() {
		defer close(reopenedDone)
		data := make([]byte, 65536)
		for {
			n, err := reopenedTTY.Read(data)
			reopenedMu.Lock()
			reopenedOutput.Write(data[:n])
			reopenedMu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	deadline := time.Now().Add(8 * time.Second)
	for {
		reopenedMu.Lock()
		output := reopenedOutput.String()
		reopenedMu.Unlock()
		if strings.Contains(output, "Preview (kitty)") && strings.Contains(output, "a=t,f=100") {
			if strings.Contains(output, "dirty") {
				t.Fatal("unchanged preview reopened dirty")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("saved preview did not reopen: %q", output)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if countRenders() != 5 {
		t.Fatal("reopening the CLI regenerated its saved preview")
	}
	reopenedTTY.Write([]byte("q"))
	reopenedExit := make(chan error, 1)
	go func() { reopenedExit <- reopened.Wait() }()
	select {
	case err := <-reopenedExit:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reopened CLI did not exit")
	}
	<-reopenedDone
}
func TestFullscreenAppProcess(t *testing.T) {
	if os.Getenv("COMPOSE_TEST_FULLSCREEN") != "1" {
		return
	}
	os.Args = []string{os.Args[0], os.Getenv("COMPOSE_TEST_PROJECT"), "--target", "@debug", "--renderer", "cli"}
	if graphics := os.Getenv("COMPOSE_TEST_GRAPHICS"); graphics != "" {
		os.Args = append(os.Args, "--graphics", graphics)
	}
	main()
	os.Exit(0)
}
func TestFullscreenAndroidProcess(t *testing.T) {
	if os.Getenv("COMPOSE_TEST_FULLSCREEN") != "1" {
		return
	}
	start := 0
	for i, arg := range os.Args {
		if arg == "--" {
			start = i + 1
			break
		}
	}
	args := os.Args[start:]
	if len(args) < 2 {
		os.Exit(2)
	}
	fqn := "com.example.PreviewKt.SamplePreview"
	if args[1] == "list" {
		fmt.Printf(`{"success":true,"previews":[{"methodFqn":%q,"name":"Sample"}]}`, fqn)
		os.Exit(0)
	}
	dir, screenConfig := "", ""
	for _, arg := range args {
		if strings.HasPrefix(arg, "--output=") {
			dir = strings.TrimPrefix(arg, "--output=")
		}
		if strings.HasPrefix(arg, "-Pcompose.preview.screens=") {
			screenConfig = strings.TrimPrefix(arg, "-Pcompose.preview.screens=")
		}
	}
	if dir == "" {
		os.Exit(3)
	}
	source, _ := os.ReadFile(os.Getenv("COMPOSE_TEST_SOURCE"))
	sum := sha256.Sum256(source)
	sizes := []image.Point{image.Pt(1280, 800)}
	fontScale := 1.
	if screenConfig != "" {
		var options struct {
			FontScale float64                       `json:"fontScale"`
			Sizes     []struct{ Width, Height int } `json:"sizes"`
		}
		data, err := os.ReadFile(screenConfig)
		if err != nil || json.Unmarshal(data, &options) != nil {
			os.Exit(6)
		}
		sizes = nil
		for _, size := range options.Sizes {
			sizes = append(sizes, image.Pt(size.Width, size.Height))
		}
		fontScale = options.FontScale
	}
	var results []any
	for i, size := range sizes {
		img := image.NewNRGBA(image.Rect(0, 0, size.X, size.Y))
		draw.Draw(img, img.Bounds(), image.NewUniform(color.NRGBA{R: sum[0], G: sum[1] ^ uint8(fontScale*40), B: sum[2], A: 255}), image.Point{}, draw.Src)
		filename, previewID := fmt.Sprintf("Sample_%d.png", i), fqn+"_Sample"
		if screenConfig != "" {
			filename = fmt.Sprintf("SamplePreview_%d.png", i)
			previewID = "SamplePreview"
		}
		file, err := os.Create(filepath.Join(dir, filename))
		if err != nil {
			os.Exit(4)
		}
		if png.Encode(file, img) != nil {
			os.Exit(5)
		}
		file.Close()
		results = append(results, map[string]any{"methodFqn": fqn, "previewId": previewID, "imagePath": file.Name()})
	}
	log, _ := os.OpenFile(os.Getenv("COMPOSE_TEST_COUNTER"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	log.WriteString(strconv.Itoa(int(sum[0])) + "\n")
	log.Close()
	json.NewEncoder(os.Stdout).Encode(map[string]any{"success": true, "results": results})
	os.Exit(0)
}
