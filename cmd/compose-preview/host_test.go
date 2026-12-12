package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ignaciotcrespo/compose-preview-cli/internal/renderer"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/scanner"
)

func TestSaveImagesPreservesEveryConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preview.png")
	output := renderer.Output{Images: []renderer.Image{
		{PreviewID: "Home_Dark", Case: "dark_0.png", PNG: []byte("dark")},
		{PreviewID: "Home_Light", Case: "light_0.png", PNG: []byte("light")},
	}}
	paths, err := saveImages(output, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 || paths[0] == paths[1] {
		t.Fatalf("images overwritten: %v", paths)
	}
	for i, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != string(output.Images[i].PNG) {
			t.Fatalf("bad saved image %s: %v", path, err)
		}
	}
}
func TestFindPreviewRejectsAmbiguousNamesButAllowsAnnotationCases(t *testing.T) {
	p := scanner.PreviewFunc{FQN: "one.HomeKt.Preview", FunctionName: "Preview"}
	second := p
	second.FQN = "two.HomeKt.Preview"
	result := scanner.ScanResult{AllPreviews: []scanner.PreviewFunc{p, p, second}}
	if _, err := findPreview(result, "Preview"); err == nil {
		t.Fatal("ambiguous name accepted")
	}
	if found, err := findPreview(result, p.FQN); err != nil || found.FQN != p.FQN {
		t.Fatalf("qualified name failed: %+v %v", found, err)
	}
	result.AllPreviews = result.AllPreviews[:2]
	if _, err := findPreview(result, "Preview"); err != nil {
		t.Fatal("annotations made method ambiguous", err)
	}
}
