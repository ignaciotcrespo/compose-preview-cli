package renderer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ignaciotcrespo/compose-preview-cli/internal/scanner"
)

func TestDefaultTarget(t *testing.T) {
	preview := []scanner.PreviewFunc{{FunctionName: "Preview"}}
	for _, tt := range []struct {
		name    string
		modules []scanner.Module
		want    string
	}{
		{"standalone root library", []scanner.Module{{Name: ":", Previews: preview}}, "@debug"},
		{"root with only custom annotations", []scanner.Module{{Name: ":"}}, "@debug"},
		{"Android app", []scanner.Module{{Name: ":app"}}, ":app@debug"},
		{"KMP app", []scanner.Module{{Name: ":composeApp"}}, ":composeApp@debug"},
		{"nested library", []scanner.Module{{Name: ":features:auth", Previews: preview}}, ":features:auth@debug"},
		{"prefer app over root", []scanner.Module{{Name: ":", Previews: preview}, {Name: ":app"}}, ":app@debug"},
		{"empty project", nil, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := DefaultTarget(scanner.ScanResult{Modules: tt.modules}); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFingerprintInvalidatesResourceAndBuildConfiguration(t *testing.T) {
	root := t.TempDir()
	write := func(path, data string) {
		t.Helper()
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	fingerprint := func() string {
		t.Helper()
		result, err := Fingerprint(root)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	write("app/src/main/res/values/strings.xml", "before")
	write("settings.gradle.kts", "settings")
	initial := fingerprint()
	write("app/build/generated/ignored.kt", "generated")
	if fingerprint() != initial {
		t.Fatal("generated output invalidated source generation")
	}
	resource := filepath.Join(root, "app/src/main/res/values/strings.xml")
	info, _ := os.Stat(resource)
	write("app/src/main/res/values/strings.xml", "after!")
	os.Chtimes(resource, info.ModTime(), info.ModTime())
	changed := fingerprint()
	if changed == initial {
		t.Fatal("same-size resource edit with preserved timestamp was missed")
	}
	write("settings.gradle.kts", "new settings")
	if fingerprint() == changed {
		t.Fatal("build configuration edit was missed")
	}
}

// Opt-in benchmark against a real workspace, excluding generated build trees.
// This quantifies the cost of polling without making filesystem timestamps the
// authority for whether a build can be skipped.
func BenchmarkFingerprint(b *testing.B) {
	root := os.Getenv("COMPOSE_PREVIEW_BENCH_ROOT")
	if root == "" {
		b.Skip("set COMPOSE_PREVIEW_BENCH_ROOT to an Android workspace")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Fingerprint(root); err != nil {
			b.Fatal(err)
		}
	}
}
