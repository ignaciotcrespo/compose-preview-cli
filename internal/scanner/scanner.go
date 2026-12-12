package scanner

import (
	"os"
	"path/filepath"
	"strings"
)

// Scan indexes annotation declarations across modules before resolving preview
// usages. A shared index allows wrappers defined in a UI library to be used by
// another module, regardless of filesystem traversal order.
func Scan(root string) ScanResult {
	result := ScanResult{ProjectName: filepath.Base(root), Modules: discoverModules(root)}
	var files []*kotlinFile
	for _, module := range result.Modules {
		files = append(files, moduleFiles(module.Path, module.Name)...)
	}
	index := annotationIndex(files)
	for _, file := range files {
		previews, count := file.previews(index)
		result.AllPreviews = append(result.AllPreviews, previews...)
		for i := range result.Modules {
			if result.Modules[i].Name == file.module {
				result.Modules[i].Previews = append(result.Modules[i].Previews, previews...)
				result.Modules[i].ComposableCount += count
				break
			}
		}
	}
	return result
}

// discoverModules finds gradle modules by looking for build.gradle(.kts) files.
func discoverModules(root string) []Module {
	var modules []Module
	seen := make(map[string]bool)

	filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			name := info.Name()
			if name == ".gradle" || name == ".idea" || name == "build" || name == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		base := info.Name()
		if base == "build.gradle" || base == "build.gradle.kts" {
			dir := filepath.Dir(path)
			if seen[dir] {
				return nil
			}
			seen[dir] = true

			rel, _ := filepath.Rel(root, dir)
			var moduleName string
			if rel == "." {
				moduleName = ":"
			} else {
				moduleName = ":" + strings.ReplaceAll(rel, string(filepath.Separator), ":")
			}
			modules = append(modules, Module{
				Name: moduleName,
				Path: dir,
			})
		}
		return nil
	})
	return modules
}

func moduleFiles(modulePath, moduleName string) []*kotlinFile {
	var files []*kotlinFile
	filepath.Walk(filepath.Join(modulePath, "src"), func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(path, ".kt") {
			if file := readKotlinFile(path, moduleName); file != nil {
				files = append(files, file)
			}
		}
		return nil
	})
	return files
}

// jvmClassName returns the JVM class name for top-level functions in a Kotlin file.
// e.g. "LoginComponentsPreview.kt" → "LoginComponentsPreviewKt"
func jvmClassName(filePath string) string {
	base := filepath.Base(filePath)
	name := strings.TrimSuffix(base, ".kt")
	return name + "Kt"
}

// scanFile resolves declarations within one file; Scan uses the project-wide index.
func scanFile(path, moduleName string) ([]PreviewFunc, int) {
	file := readKotlinFile(path, moduleName)
	if file == nil {
		return nil, 0
	}
	return file.previews(annotationIndex([]*kotlinFile{file}))
}
