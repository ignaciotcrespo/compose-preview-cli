package scanner

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeSource(t *testing.T, root, path, source string) string {
	t.Helper()
	path = filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMultiPreviewResolvesAcrossModulesAndImports(t *testing.T) {
	root := t.TempDir()
	writeSource(t, root, "app/build.gradle.kts", "")
	writeSource(t, root, "design/build.gradle.kts", "")
	path := writeSource(t, root, "app/src/main/kotlin/Screen.kt", `package sample.screen
import sample.design.WcdPreview as AllThemes
import sample.design.*
import androidx.compose.ui.tooling.preview.Preview as ComposePreview

@AllThemes
@FontScalePreviews
@ComposePreview(name = "Direct", widthDp = 300)
@Composable
internal fun ScreenPreview() {}

@sample.design.ThemePreviews
@Composable
fun QualifiedPreview() {}

@Composable
fun OrdinaryComposable() {}
`)
	// The definition is visited after its uses. Its imports are deliberately
	// different from the consuming file, including an alias for base Preview.
	writeSource(t, root, "design/src/commonMain/kotlin/Themes.kt", `package sample.design
import androidx.compose.ui.tooling.preview.Preview as BasePreview

@ThemePreviews
annotation class WcdPreview

@BasePreview(name = "Light", uiMode = 16)
@BasePreview(
    name = "Dark, (night)",
    uiMode = 32,
    device = "spec:width=400dp,height=800dp"
)
annotation class ThemePreviews

@BasePreview(name = "Small font", fontScale = 0.85f)
@BasePreview(name = "Large font", fontScale = 1.5f)
annotation class FontScalePreviews
`)
	result := Scan(root)
	if len(result.AllPreviews) != 7 {
		t.Fatalf("expected 7 expanded previews: %+v", result.AllPreviews)
	}
	var names []string
	keys := make(map[string]bool)
	for _, preview := range result.AllPreviews {
		names = append(names, preview.PreviewName)
		if preview.FilePath != path || preview.Module != ":app" || preview.Package != "sample.screen" {
			t.Fatalf("definition location leaked into usage: %+v", preview)
		}
		if keys[preview.CacheKey()] {
			t.Fatalf("configurations share a cache key: %+v", preview)
		}
		keys[preview.CacheKey()] = true
	}
	want := []string{"Light", "Dark, (night)", "Small font", "Large font", "Direct", "Light", "Dark, (night)"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %v, want %v", names, want)
	}
	if p := result.AllPreviews[1]; p.Params["uiMode"] != "32" || p.Params["device"] != "spec:width=400dp,height=800dp" {
		t.Fatalf("underlying Preview parameters were lost: %+v", p)
	}
	for i, preview := range result.AllPreviews {
		line := 6
		if i == 2 || i == 3 {
			line = 7
		}
		if i == 4 {
			line = 8
		}
		if i >= 5 {
			line = 12
		}
		if preview.LineNumber != line {
			t.Errorf("%s location = %d, want %d", preview.PreviewName, preview.LineNumber, line)
		}
	}
	for _, module := range result.Modules {
		wantCount := 0
		if module.Name == ":app" {
			wantCount = 3
		}
		if module.ComposableCount != wantCount {
			t.Errorf("%s counts configurations as functions: %d", module.Name, module.ComposableCount)
		}
	}
}

func TestMultiPreviewCyclesDoNotHideOtherBranches(t *testing.T) {
	root := t.TempDir()
	path := writeSource(t, root, "Cycles.kt", `package sample
@CycleB
@Preview(name = "A")
annotation class CycleA
@CycleA
@Preview(name = "B")
annotation class CycleB

@CycleA
@CycleB
@Composable
fun CyclicPreview() {}

@MissingAnnotation
@Composable
fun UnknownWrapper() {}
`)
	previews, count := scanFile(path, ":app")
	var names []string
	for _, preview := range previews {
		names = append(names, preview.PreviewName)
	}
	if !reflect.DeepEqual(names, []string{"B", "A", "A", "B"}) || count != 2 {
		t.Fatalf("cycle resolution lost valid branches: %v, functions=%d", names, count)
	}
}

func TestScannerDoesNotTreatAnnotationMetadataOrTextAsPreviews(t *testing.T) {
	path := writeSource(t, t.TempDir(), "Noise.kt", `package sample
/* @Preview(name = "comment")
   /* nested @Preview */
   fun Commented() {} */
val text = "@Preview fun StringPreview() {}"
val raw = """
@Preview
fun RawPreview() {}
"""

@Preview(name = "definition")
annotation class ThemePreviews

@Composable
fun NotAPreview() {}

@PreviewParameter(String::class)
@Composable
fun ParameterAnnotationIsNotAPreview() {}

@ThemePreviews @Composable fun RealPreview() {}

@Preview(name = "first") @Preview(name = "second")
@Composable fun StackedPreview() {}
`)
	previews, count := scanFile(path, ":app")
	if len(previews) != 3 || count != 4 {
		t.Fatalf("false positives or lost stacked annotations: %+v, functions=%d", previews, count)
	}
	if previews[0].FunctionName != "RealPreview" || previews[0].PreviewName != "definition" {
		t.Fatalf("annotation declaration attached to the wrong function: %+v", previews[0])
	}
}

func TestMultiPreviewUsesPackageIdentity(t *testing.T) {
	root := t.TempDir()
	writeSource(t, root, "build.gradle.kts", "")
	writeSource(t, root, "src/main/kotlin/a/Theme.kt", `package a
@androidx.compose.ui.tooling.preview.Preview(name = "correct")
annotation class ThemePreviews
`)
	writeSource(t, root, "src/main/kotlin/b/Theme.kt", `package b
@Preview(name = "wrong package")
annotation class ThemePreviews
`)
	writeSource(t, root, "src/main/kotlin/use/Screen.kt", `package use
import a.ThemePreviews
@ThemePreviews @Composable fun Selected() {}
`)
	writeSource(t, root, "src/main/kotlin/use/Unknown.kt", `package use
@ThemePreviews @Composable fun Unresolved() {}
`)
	writeSource(t, root, "src/main/kotlin/use/WrongPreview.kt", `package use
import other.Preview
@Preview @Composable fun OtherPreviewAnnotation() {}
`)
	writeSource(t, root, "src/main/kotlin/use/Ambiguous.kt", `package use
import a.*
import b.*
@ThemePreviews @Composable fun Ambiguous() {}
`)
	result := Scan(root)
	if len(result.AllPreviews) != 1 || result.AllPreviews[0].PreviewName != "correct" || !strings.HasSuffix(result.AllPreviews[0].FQN, ".Selected") {
		t.Fatalf("matched an unrelated same-name annotation: %+v", result.AllPreviews)
	}
}
