package server

import (
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestViewerUsesSessionImagesAndDoesNotSpawnTUI(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(first, "current.png"), []byte("first"), 0600)
	os.WriteFile(filepath.Join(second, "current.png"), []byte("second"), 0600)
	s := New(0, "does-not-exist", "", Options{SharedDir: first, ViewerOnly: true})
	response := httptest.NewRecorder()
	s.handleScreenshot(response, httptest.NewRequest("GET", "/screenshot", nil))
	if response.Body.String() != "first" {
		t.Fatal("viewer leaked another session's image")
	}
	if _, err := s.startPTY(); err == nil {
		t.Fatal("attached viewer started a second TUI")
	}
	response = httptest.NewRecorder()
	s.handleIndex(response, httptest.NewRequest("GET", "/", nil))
	if !strings.Contains(response.Body.String(), "const viewerOnly = true;") {
		t.Fatal("attached viewer still opens terminal connection")
	}
	if !strings.Contains(response.Body.String(), "placeholder.textContent = data.error") {
		t.Fatal("render diagnostics missing from viewer")
	}
	s.Stop()
	s.Stop()
}

// Run a real PTY child to verify that server shutdown gives owned sessions a
// chance to clean up. A forced kill would leave the marker absent.
func TestStopAllowsPTYChildCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix PTY shutdown")
	}
	marker := filepath.Join(t.TempDir(), "exited")
	t.Setenv("COMPOSE_PREVIEW_TEST_SHUTDOWN", marker)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s := New(0, executable, "-test.run=^TestServerShutdownChild$", Options{SharedDir: t.TempDir()})
	t.Cleanup(s.Stop)
	if _, err := s.startPTY(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(marker + ".ready"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("PTY child did not become ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.Stop()
	if data, err := os.ReadFile(marker); err != nil || string(data) != "cleaned up" {
		t.Fatalf("PTY child was killed before cleanup: %q %v", data, err)
	}
}

func TestServerShutdownChild(t *testing.T) {
	marker := os.Getenv("COMPOSE_PREVIEW_TEST_SHUTDOWN")
	if marker == "" {
		return
	}
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt)
	defer signal.Stop(interrupted)
	if err := os.WriteFile(marker+".ready", []byte("ready"), 0600); err != nil {
		t.Fatal(err)
	}
	<-interrupted
	if err := os.WriteFile(marker, []byte("cleaned up"), 0600); err != nil {
		t.Fatal(err)
	}
}
