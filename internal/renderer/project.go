package renderer

import (
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/ignaciotcrespo/compose-preview-cli/internal/scanner"
)

func DefaultTarget(result scanner.ScanResult) string {
	for _, name := range []string{":app", ":composeApp"} {
		for _, m := range result.Modules {
			if m.Name == name {
				return name + "@debug"
			}
		}
	}
	for _, m := range result.Modules {
		if len(m.Previews) > 0 {
			if m.Name == ":" {
				return "@debug"
			}
			return m.Name + "@debug"
		}
	}
	// Custom MultiPreview declarations can be invisible to the source scanner.
	// A standalone root project still has a valid Android build target.
	for _, m := range result.Modules {
		if m.Name == ":" {
			return "@debug"
		}
	}
	return ""
}

// Fingerprint conservatively invalidates images when project files change. It
// never decides whether compilation can be skipped; the Android CLI owns that.
// Inputs outside the workspace are checked again by the build on every render.
func Fingerprint(root string) (string, error) {
	hash := sha256.New()
	buffer := make([]byte, 32*1024)
	err := walkProjectInputs(root, func(path string, d fs.DirEntry) error {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		fmt.Fprintf(hash, "%s\x00", rel)
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		// Mask File.WriteTo so CopyBuffer actually reuses this buffer instead
		// of allocating a separate 32 KiB copy buffer for every source file.
		_, err = io.CopyBuffer(hash, struct{ io.Reader }{f}, buffer)
		f.Close()
		hash.Write([]byte{0})
		return err
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

// Keep watcher and session input boundaries identical.
func walkProjectInputs(root string, visit func(string, fs.DirEntry) error) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".gradle", ".kotlin", ".idea", "build", "node_modules", ".compose-preview":
				if path != root {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return visit(path, d)
	})
}
