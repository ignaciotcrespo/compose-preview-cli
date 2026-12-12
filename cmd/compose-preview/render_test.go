package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ignaciotcrespo/compose-preview-cli/internal/renderer"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/scanner"
)

func TestMain(m *testing.M) {
	if os.Getenv("COMPOSE_RENDER_HELPER") == "1" {
		runRenderHelper()
		os.Exit(0)
	}
	os.Exit(m.Run())
}
func runRenderHelper() {
	args := os.Args[1:]
	log, _ := os.OpenFile(os.Getenv("COMPOSE_RENDER_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	json.NewEncoder(log).Encode(args)
	log.Close()
	canonical := "example.RealFacade.Preview"
	if args[1] == "list" {
		fmt.Printf(`{"success":true,"previews":[{"methodFqn":%q}]}`, canonical)
		return
	}
	var fqn, dir string
	for _, arg := range args {
		if strings.HasPrefix(arg, "--fqn=") {
			fqn = strings.TrimPrefix(arg, "--fqn=")
		}
		if strings.HasPrefix(arg, "--output=") {
			dir = strings.TrimPrefix(arg, "--output=")
		}
	}
	if fqn != canonical {
		fmt.Print(`{"success":false,"globalError":"Preview method not found"}`)
		return
	}
	path := filepath.Join(dir, "Preview_0.png")
	f, _ := os.Create(path)
	png.Encode(f, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	f.Close()
	json.NewEncoder(os.Stdout).Encode(map[string]any{"success": true, "results": []any{map[string]any{"methodFqn": fqn, "previewId": "Preview", "imagePath": path}}})
}
func TestOneShotAvoidsRedundantDiscovery(t *testing.T) {
	const canonical = "example.RealFacade.Preview"
	for _, tt := range []struct {
		name, query, sourceFQN string
		want                   []string
	}{
		{"explicit FQN", canonical, "", []string{"render"}},
		{"exact source name", "Preview", canonical, []string{"render"}},
		{"custom annotation requires discovery", "Preview", "", []string{"list", "render"}},
		{"JvmName fallback", "Preview", "example.GuessedKt.Preview", []string{"render", "list", "render"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("COMPOSE_RENDER_HELPER", "1")
			log := filepath.Join(t.TempDir(), "commands.jsonl")
			t.Setenv("COMPOSE_RENDER_LOG", log)
			source := scanner.ScanResult{}
			if tt.sourceFQN != "" {
				source.AllPreviews = []scanner.PreviewFunc{{FQN: tt.sourceFQN, FunctionName: "Preview"}}
			}
			android := renderer.Android{Root: t.TempDir(), Target: "@debug", Binary: os.Args[0]}
			output, err := renderHostPreview(context.Background(), android, tt.query, source)
			if err != nil || len(output.Images) != 1 {
				t.Fatalf("render failed: %+v, %v", output, err)
			}
			data, _ := os.ReadFile(log)
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			if len(lines) != len(tt.want) {
				t.Fatalf("unexpected commands: %s", data)
			}
			for i, line := range lines {
				var args []string
				json.Unmarshal([]byte(line), &args)
				if args[1] != tt.want[i] {
					t.Fatalf("unexpected command order: %s", data)
				}
			}
		})
	}
}
