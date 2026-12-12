package renderer

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/scanner"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Exercise the real subprocess boundary, argument passing, and file handling
// without requiring an Android SDK, Gradle project, or connected device.
func TestMain(m *testing.M) {
	if os.Getenv("COMPOSE_FAKE_ANDROID") == "1" {
		fakeAndroid()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

const testFQN = "com.example.HomeKt.Preview"

func fakeAndroid() {
	args := os.Args[1:]
	if len(args) < 2 || args[0] != "preview" {
		os.Exit(8)
	}
	if log := os.Getenv("COMPOSE_FAKE_LOG"); log != "" {
		data, _ := json.Marshal(args)
		os.WriteFile(log, data, 0600)
	}
	scenario := os.Getenv("COMPOSE_FAKE_SCENARIO")
	if scenario == "exit" {
		fmt.Fprintln(os.Stderr, "Gradle compilation failed")
		os.Exit(1)
	}
	if scenario == "invalidJSON" {
		fmt.Print("not JSON")
		return
	}
	if scenario == "buildFailure" || scenario == "buildFailureExit" {
		fmt.Fprintln(os.Stderr, "Build log: /tmp/compose-preview-build.log")
		fmt.Fprintln(os.Stderr, "Cannot locate tasks as project 'app' not found in root project 'sample-library'.")
		fmt.Print(`{"success":false,"globalError":"Runfiles command failed with exit code 1"}`)
		if scenario == "buildFailureExit" {
			os.Exit(1)
		}
		return
	}
	if scenario == "downloadProgress" {
		fmt.Print("\rDownloading preview pack... ...\n")
	}
	if args[1] == "list" {
		fmt.Printf(`{"success":true,"previews":[{"methodFqn":%q,"name":"Dark","previewParams":{"uiMode":"32"}},{"methodFqn":"com.example.CustomKt.CustomPreview","name":"Custom"}]}`, testFQN)
		return
	}
	var dir string
	for _, arg := range args {
		if strings.HasPrefix(arg, "--output=") {
			dir = strings.TrimPrefix(arg, "--output=")
		}
	}
	if dir == "" {
		os.Exit(9)
	}
	if scenario == "globalError" {
		fmt.Print(`{"success":false,"globalError":"cannot resolve target"}`)
		return
	}
	if scenario == "noResults" {
		fmt.Print(`{"success":true,"results":[]}`)
		return
	}
	results := []map[string]any{}
	for i := 0; i < 2; i++ {
		path := filepath.Join(dir, fmt.Sprintf("Preview_Dark_%d.png", i))
		if scenario == "badPNG" {
			os.WriteFile(path, []byte("not a png"), 0600)
		} else if scenario != "missingPNG" {
			f, _ := os.Create(path)
			png.Encode(f, image.NewRGBA(image.Rect(0, 0, 2, 2)))
			f.Close()
		}
		row := map[string]any{"methodFqn": testFQN, "previewId": testFQN + "_Dark_123", "imagePath": path}
		if scenario == "foreign" {
			row["methodFqn"] = "com.unrequested.Preview"
		}
		if scenario == "outside" {
			row["imagePath"] = filepath.Join(dir, "..", "outside.png")
		}
		if scenario == "legacyError" {
			row["error"] = map[string]any{"message": "Missing class", "stackTrace": "example.kt:20"}
		}
		if scenario == "issueError" {
			row["issues"] = []any{map[string]any{"severity": "ERROR", "message": "Broken resources"}}
		}
		if scenario == "modern" {
			row["issues"] = []any{map[string]any{"severity": "WARNING", "message": "Preview warning"}}
		}
		results = append(results, row)
	}
	json.NewEncoder(os.Stdout).Encode(map[string]any{"success": true, "results": results})
}
func fakeClient(t *testing.T, scenario string) Android {
	t.Helper()
	t.Setenv("COMPOSE_FAKE_ANDROID", "1")
	t.Setenv("COMPOSE_FAKE_SCENARIO", scenario)
	return Android{Root: t.TempDir(), Target: ":app@freeDebug", Binary: os.Args[0]}
}
func TestRenderDaemonAndParameterCases(t *testing.T) {
	a := fakeClient(t, "modern")
	log := filepath.Join(t.TempDir(), "args.json")
	t.Setenv("COMPOSE_FAKE_LOG", log)
	output, err := a.Render(context.Background(), []string{testFQN, testFQN})
	if err != nil {
		t.Fatal(err)
	}
	if len(output.Images) != 2 || output.Images[0].Case == output.Images[1].Case {
		t.Fatalf("parameter cases lost: %+v", output)
	}
	if len(output.Warnings) != 2 {
		t.Fatalf("warnings lost: %+v", output.Warnings)
	}
	var args []string
	data, _ := os.ReadFile(log)
	json.Unmarshal(data, &args)
	joined := strings.Join(args, " ")
	for _, flag := range []string{"preview render :app@freeDebug", "--daemon", "--format=json", "--fqn=" + testFQN} {
		if !strings.Contains(joined, flag) {
			t.Errorf("missing %s: %v", flag, args)
		}
	}
	if strings.Count(joined, "--fqn=") != 1 {
		t.Fatal("duplicate FQN was not coalesced")
	}
	for _, arg := range args {
		if strings.HasPrefix(arg, "--output=") {
			if _, err := os.Stat(strings.TrimPrefix(arg, "--output=")); !os.IsNotExist(err) {
				t.Error("temporary render output not cleaned up")
			}
		}
	}
}
func TestRenderRejectsFailureAndInvalidOutput(t *testing.T) {
	for _, scenario := range []string{"exit", "invalidJSON", "globalError", "noResults", "badPNG", "missingPNG", "legacyError", "issueError", "foreign", "outside"} {
		t.Run(scenario, func(t *testing.T) {
			output, err := fakeClient(t, scenario).Render(context.Background(), []string{testFQN})
			if err == nil || len(output.Images) != 0 {
				t.Fatalf("accepted failed render: %+v, %v", output, err)
			}
		})
	}
}
func TestCompiledDiscoveryIncludesUnknownSourcePreviews(t *testing.T) {
	a := fakeClient(t, "")
	source := scannerFixture()
	result, err := a.Discover(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.AllPreviews) != 2 {
		t.Fatalf("got %+v", result)
	}
	if result.AllPreviews[0].FilePath != "Home.kt" {
		t.Fatal("source location lost")
	}
	if result.AllPreviews[1].FunctionName != "CustomPreview" {
		t.Fatal("compiled custom preview lost")
	}
}

func TestCompiledDiscoveryRetainsMultiPreviewUsageLocation(t *testing.T) {
	a := fakeClient(t, "")
	dir := filepath.Join(a.Root, "feature", "src", "main", "kotlin")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "Custom.kt")
	for file, data := range map[string]string{
		filepath.Join(a.Root, "feature", "build.gradle.kts"): "",
		path: `package com.example
@Preview(name = "Source light")
@Preview(name = "Source dark")
annotation class ThemePreviews

@ThemePreviews
@Composable
fun CustomPreview() {}
`,
	} {
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	source := scanner.Scan(a.Root)
	if len(source.AllPreviews) != 2 {
		t.Fatalf("multi-preview not expanded: %+v", source)
	}
	result, err := a.Discover(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.AllPreviews) != 2 {
		t.Fatalf("source configurations replaced the compiled catalog: %+v", result.AllPreviews)
	}
	p := result.AllPreviews[1]
	if p.FilePath != path || p.LineNumber != 6 || p.Module != ":feature" || p.PreviewName != "Custom" {
		t.Fatalf("compiled metadata or multi-preview source location lost: %+v", p)
	}
}

func TestBuildFailurePreservesDiagnostics(t *testing.T) {
	for _, scenario := range []string{"buildFailure", "buildFailureExit"} {
		for _, action := range []string{"list", "render"} {
			t.Run(scenario+"/"+action, func(t *testing.T) {
				a := fakeClient(t, scenario)
				var err error
				if action == "list" {
					_, err = a.List(context.Background())
				} else {
					_, err = a.Render(context.Background(), []string{testFQN})
				}
				if err == nil {
					t.Fatal("build failure accepted")
				}
				for _, detail := range []string{"Runfiles command failed", "project 'app' not found", "Build log:", a.Root, a.Target} {
					if !strings.Contains(err.Error(), detail) {
						t.Errorf("missing %q from error: %v", detail, err)
					}
				}
				if strings.Contains(err.Error(), "Install or update") {
					t.Error("build failure incorrectly blamed on CLI installation")
				}
			})
		}
	}
}

func TestFirstUseDownloadProgressBeforeJSON(t *testing.T) {
	a := fakeClient(t, "downloadProgress")
	if _, err := a.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Render(context.Background(), []string{testFQN}); err != nil {
		t.Fatal(err)
	}
}

func scannerFixture() scanner.ScanResult {
	p := scanner.PreviewFunc{FQN: testFQN, FunctionName: "Preview", FilePath: "Home.kt", Module: ":app"}
	return scanner.ScanResult{Modules: []scanner.Module{{Name: ":app", Previews: []scanner.PreviewFunc{p}}}, AllPreviews: []scanner.PreviewFunc{p}}
}

func TestExplicitRootTargetAvoidsDirectoryResolution(t *testing.T) {
	a := fakeClient(t, "")
	a.Target = "@debug"
	log := filepath.Join(t.TempDir(), "args.json")
	t.Setenv("COMPOSE_FAKE_LOG", log)
	for _, action := range []string{"list", "render"} {
		if action == "list" {
			if _, err := a.List(context.Background()); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := a.Render(context.Background(), []string{testFQN}); err != nil {
				t.Fatal(err)
			}
		}
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		var args []string
		if err = json.Unmarshal(data, &args); err != nil {
			t.Fatal(err)
		}
		if len(args) < 3 || args[2] != ":@debug" {
			t.Fatalf("%s did not explicitly select the root project: %v", action, args)
		}
	}
}
