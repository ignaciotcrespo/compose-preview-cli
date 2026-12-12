package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOriginalImageEndpointIsImmutableAndSessionScoped(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	name := strings.Repeat("a", 64) + ".png"
	if err := os.MkdirAll(filepath.Join(first, "images"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(first, "images", name), []byte("original pixels"), 0600); err != nil {
		t.Fatal(err)
	}
	s := New(0, "", "", Options{SharedDir: first, ViewerOnly: true})
	response := httptest.NewRecorder()
	s.handleImage(response, httptest.NewRequest("GET", "/images/"+name, nil))
	if response.Code != http.StatusOK || response.Body.String() != "original pixels" || !strings.Contains(response.Header().Get("Cache-Control"), "immutable") {
		t.Fatal("original image was changed or not cacheable")
	}
	other := New(0, "", "", Options{SharedDir: second, ViewerOnly: true})
	response = httptest.NewRecorder()
	other.handleImage(response, httptest.NewRequest("GET", "/images/"+name, nil))
	if response.Code != http.StatusNotFound {
		t.Fatal("viewer served another session's image")
	}
	for _, path := range []string{"/images/../state.json", "/images/current.png", "/images/a.png"} {
		response = httptest.NewRecorder()
		s.handleImage(response, httptest.NewRequest("GET", path, nil))
		if response.Code != http.StatusNotFound {
			t.Fatal("invalid image path was accepted")
		}
	}
}
