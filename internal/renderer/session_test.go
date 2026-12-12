package renderer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

type workerRequest struct {
	ID      uint64   `json:"requestId"`
	FQNs    []string `json:"fqns"`
	Output  string   `json:"output"`
	Changed []string `json:"changedPaths"`
	Force   bool     `json:"forceRebuild"`
}

func fakeSession(t *testing.T, handler func(workerRequest) (map[string]any, error)) *Session {
	t.Helper()
	root := t.TempDir()
	wrapper := []byte("distributionUrl=https\\://services.gradle.org/distributions/gradle-8.9-bin.zip\n")
	if err := os.MkdirAll(filepath.Join(root, "gradle", "wrapper"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "gradle", "wrapper", "gradle-wrapper.properties"), wrapper, 0600); err != nil {
		t.Fatal(err)
	}
	s := NewSession(root, "@debug")
	s.work = t.TempDir()
	s.runtime.wrapper = wrapper
	s.command = &exec.Cmd{}
	s.replies = make(chan sessionReply, 1)
	reader, writer := io.Pipe()
	s.input = writer
	go func() {
		decoder := json.NewDecoder(reader)
		for {
			var request workerRequest
			if err := decoder.Decode(&request); err != nil {
				return
			}
			data, err := handler(request)
			raw, _ := json.Marshal(data)
			select {
			case s.replies <- sessionReply{data: raw, err: err}:
			case <-s.ctx.Done():
				return
			}
		}
	}()
	t.Cleanup(func() { reader.Close(); writer.Close(); s.Close() })
	return s
}
func successfulSessionReply(request workerRequest) (map[string]any, error) {
	path := filepath.Join(request.Output, "Preview_0.png")
	var imageBytes bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: uint8(request.ID), A: 255})
	if err := png.Encode(&imageBytes, img); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, imageBytes.Bytes(), 0600); err != nil {
		return nil, err
	}
	return map[string]any{"requestId": request.ID, "success": true, "results": []any{map[string]any{"methodFqn": request.FQNs[0], "previewId": "Preview", "imagePath": path}}, "timings": map[string]any{"buildMs": 10, "renderMs": 20}}, nil
}
func TestSessionTaskAndWrapperGuards(t *testing.T) {
	for _, tt := range []struct{ target, task string }{
		{"@debug", ":generateDebugComposePreviewRunfiles"},
		{":@debug", ":generateDebugComposePreviewRunfiles"},
		{":app@freeDebug", ":app:generateFreeDebugComposePreviewRunfiles"},
		{":feature:auth@debug", ":feature:auth:generateDebugComposePreviewRunfiles"},
	} {
		got, err := sessionTask(tt.target)
		if err != nil || got != tt.task {
			t.Fatalf("%s: %q %v", tt.target, got, err)
		}
	}
	for _, target := range []string{"", ":app", "@", "gradle://project?:app@debug", "@debug;task"} {
		if _, err := sessionTask(target); err == nil {
			t.Fatalf("accepted %q", target)
		}
	}
	if !validSessionWrapper([]byte("distributionUrl=https\\://example/gradle-8.9-bin.zip\n")) {
		t.Fatal("valid wrapper rejected")
	}
	if validSessionWrapper([]byte("# gradle-8.9-bin.zip\ndistributionUrl=https\\://example/gradle-9.0-bin.zip\n")) {
		t.Fatal("comment bypassed wrapper version pin")
	}
}
func TestSessionBuildFailureDoesNotPoisonRecovery(t *testing.T) {
	requests := make(chan workerRequest, 3)
	s := fakeSession(t, func(request workerRequest) (map[string]any, error) {
		requests <- request
		if request.ID == 2 {
			return map[string]any{"requestId": request.ID, "success": false, "globalError": "compilation failed", "buildLog": "Preview.kt: unresolved reference"}, nil
		}
		return successfulSessionReply(request)
	})
	first, err := s.Render(context.Background(), []string{testFQN, testFQN})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Images) != 1 || first.BuildElapsed != 10_000_000 {
		t.Fatalf("bad result: %+v", first)
	}
	request := <-requests
	if !request.Force || len(request.FQNs) != 1 {
		t.Fatal("initial generation was not rebuilt or FQNs not deduplicated")
	}
	failed, err := s.Render(context.Background(), []string{testFQN})
	if err == nil || len(failed.Images) != 0 || !bytes.Contains([]byte(err.Error()), []byte("unresolved reference")) {
		t.Fatalf("bad failed build: %+v %v", failed, err)
	}
	if errors.Is(err, ErrSessionUnavailable) {
		t.Fatal("compilation failure classified as an unavailable session")
	}
	<-requests
	recovered, err := s.Render(context.Background(), []string{testFQN})
	if err != nil || len(recovered.Images) != 1 {
		t.Fatalf("recovery failed: %+v %v", recovered, err)
	}
	if request = <-requests; request.Force {
		t.Fatal("unchanged generation unnecessarily forced a full rebuild")
	}
}
func TestSessionRejectsWrongGeneration(t *testing.T) {
	s := fakeSession(t, func(request workerRequest) (map[string]any, error) {
		data, err := successfulSessionReply(request)
		data["requestId"] = request.ID + 1
		return data, err
	})
	output, err := s.Render(context.Background(), []string{testFQN})
	if !errors.Is(err, ErrSessionUnavailable) || len(output.Images) != 0 {
		t.Fatal("mismatched response published")
	}
	if s.ctx.Err() == nil {
		t.Fatal("corrupt protocol session was reused")
	}
}
func TestSessionRejectsSourceChangedDuringRender(t *testing.T) {
	var source string
	s := fakeSession(t, func(request workerRequest) (map[string]any, error) {
		if err := os.WriteFile(source, []byte("edited"), 0600); err != nil {
			return nil, err
		}
		return successfulSessionReply(request)
	})
	source = filepath.Join(s.root, "Preview.kt")
	os.WriteFile(source, []byte("original"), 0600)
	output, err := s.Render(context.Background(), []string{testFQN})
	if !errors.Is(err, ErrInputsChanged) || len(output.Images) != 0 {
		t.Fatalf("obsolete pixels accepted: %+v %v", output, err)
	}
}
func TestSessionDetectsSaveUndoWithRestoredMetadata(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("ctime guard is currently macOS-specific")
	}
	var source string
	s := fakeSession(t, func(request workerRequest) (map[string]any, error) {
		info, err := os.Stat(source)
		if err != nil {
			return nil, err
		}
		if err = os.WriteFile(source, []byte("B"), 0600); err != nil {
			return nil, err
		}
		if err = os.WriteFile(source, []byte("A"), 0600); err != nil {
			return nil, err
		}
		if err = os.Chtimes(source, info.ModTime(), info.ModTime()); err != nil {
			return nil, err
		}
		return successfulSessionReply(request)
	})
	source = filepath.Join(s.root, "Preview.kt")
	os.WriteFile(source, []byte("A"), 0600)
	output, err := s.Render(context.Background(), []string{testFQN})
	if !errors.Is(err, ErrInputsChanged) || len(output.Images) != 0 {
		t.Fatalf("save/undo race accepted: %+v %v", output, err)
	}
	if s.lastInputs != nil {
		t.Fatal("intermediate-generation build was trusted")
	}
}
func TestSessionInputTrackingForcesMetadataPreservingEdits(t *testing.T) {
	original := sessionInput{Digest: [32]byte{1}, Size: 8, Modified: 100, Changed: 100}
	changed := original
	changed.Digest[0] = 2
	changed.Changed = 200
	paths, force := changedSessionInputs(map[string]sessionInput{"Preview.kt": original}, map[string]sessionInput{"Preview.kt": changed})
	if !force || len(paths) != 1 || paths[0] != "Preview.kt" {
		t.Fatal("same-size/same-time content change was trusted")
	}
	changed.Modified = 200
	_, force = changedSessionInputs(map[string]sessionInput{"Preview.kt": original}, map[string]sessionInput{"Preview.kt": changed})
	if force {
		t.Fatal("normal edit lost incremental build")
	}
	paths, _ = changedSessionInputs(map[string]sessionInput{"deleted.kt": original}, map[string]sessionInput{})
	if len(paths) != 1 || paths[0] != "deleted.kt" {
		t.Fatal("deleted input not invalidated")
	}
}
func TestSessionRejectsChangedWrapper(t *testing.T) {
	s := fakeSession(t, func(workerRequest) (map[string]any, error) { return nil, fmt.Errorf("unexpected build") })
	path := filepath.Join(s.root, "gradle", "wrapper", "gradle-wrapper.properties")
	os.WriteFile(path, []byte("new wrapper"), 0600)
	if _, err := s.Render(context.Background(), []string{testFQN}); !errors.Is(err, ErrSessionUnavailable) {
		t.Fatal("wrapper changed without restarting session")
	}
}

func TestSessionUnsupportedRuntimeIsClassifiedForFallback(t *testing.T) {
	s := NewSession(t.TempDir(), "unsupported-target")
	defer s.Close()
	output, err := s.Render(context.Background(), []string{testFQN})
	if !errors.Is(err, ErrSessionUnavailable) || len(output.Images) != 0 {
		t.Fatalf("unsupported setup was not classified: %+v %v", output, err)
	}
}
func TestSessionEmptyOrClosedDoesNotStartRuntime(t *testing.T) {
	s := NewSession(t.TempDir(), "@debug")
	if _, err := s.Render(context.Background(), nil); err == nil || s.command != nil {
		t.Fatal("empty request started a runtime")
	}
	s.Close()
	if _, err := s.Render(context.Background(), []string{testFQN}); !errors.Is(err, context.Canceled) {
		t.Fatalf("closed session rendered: %v", err)
	}
}
