package screenshot

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestSnapshotReplacementWaitsForWindowsReader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preview.json")
	if err := atomicWrite(path, []byte("old complete snapshot")); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	// Deliberately omit FILE_SHARE_DELETE to reproduce a reader that prevents
	// replacement, including readers in another running CLI process.
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	reader := os.NewFile(uintptr(handle), path)
	defer reader.Close()
	done := make(chan error, 1)
	go func() { done <- atomicWrite(path, []byte("new complete snapshot")) }()
	select {
	case err := <-done:
		t.Fatalf("replacement returned before the reader released the file: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "old complete snapshot" {
		t.Fatalf("last-good snapshot changed while locked: %q, %v", data, err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("replacement did not complete after the reader closed")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "new complete snapshot" {
		t.Fatalf("replacement snapshot: %q, %v", data, err)
	}
}
