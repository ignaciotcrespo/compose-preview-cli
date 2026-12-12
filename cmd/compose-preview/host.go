package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/ignaciotcrespo/compose-preview-cli/internal/renderer"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/scanner"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/ui/imgrender"
)

func findPreview(result scanner.ScanResult, query string) (scanner.PreviewFunc, error) {
	var exact, partial []scanner.PreviewFunc
	seen := map[string]bool{}
	for _, p := range result.AllPreviews {
		if seen[p.FQN] {
			continue
		}
		seen[p.FQN] = true
		if p.FQN == query {
			return p, nil
		}
		if p.FunctionName == query {
			exact = append(exact, p)
		} else if strings.Contains(strings.ToLower(p.FunctionName), strings.ToLower(query)) {
			partial = append(partial, p)
		}
	}
	if len(exact) == 1 {
		return exact[0], nil
	}
	if len(exact) > 1 {
		partial = exact
	}
	if len(partial) == 1 {
		return partial[0], nil
	}
	if len(partial) == 0 {
		return scanner.PreviewFunc{}, fmt.Errorf("no preview matching %q", query)
	}
	var names []string
	for _, p := range partial {
		names = append(names, p.FQN)
	}
	return scanner.PreviewFunc{}, fmt.Errorf("multiple previews match %q; use a fully qualified name:\n%s", query, strings.Join(names, "\n"))
}

func renderHostPreview(ctx context.Context, android renderer.Android, query string, source scanner.ScanResult) (renderer.Output, error) {
	p, err := findPreview(source, query)
	// Fully qualified names need no source scanning or discovery at all.
	explicitFQN := strings.Contains(query, ".") && !strings.ContainsAny(query, " /\\")
	if explicitFQN {
		p = scanner.PreviewFunc{FQN: query}
	}
	fastSource := !explicitFQN && err == nil && p.FunctionName == query
	if explicitFQN || fastSource {
		output, renderErr := android.Render(ctx, []string{p.FQN})
		if renderErr == nil || explicitFQN || ctx.Err() != nil {
			return output, renderErr
		}
		// A regex-derived FileKt name is provisional (@file:JvmName, object
		// declarations, etc.). Resolve it from bytecode before reporting failure.
		catalog, discoveryErr := android.Discover(ctx, source)
		if discoveryErr != nil {
			return renderer.Output{}, fmt.Errorf("%w\nCompiled discovery also failed: %v", renderErr, discoveryErr)
		}
		resolved, resolveErr := findPreview(catalog, query)
		if resolveErr == nil && resolved.FQN != p.FQN {
			return android.Render(ctx, []string{resolved.FQN})
		}
		return renderer.Output{}, renderErr
	}
	catalog, err := android.Discover(ctx, source)
	if err != nil {
		return renderer.Output{}, err
	}
	p, err = findPreview(catalog, query)
	if err != nil {
		return renderer.Output{}, err
	}
	return android.Render(ctx, []string{p.FQN})
}

func runHostMode(root, target, query, outputPath string, result scanner.ScanResult) error {
	started := time.Now()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	fmt.Fprintln(os.Stderr, "Rendering", query, "on host...")
	output, err := renderHostPreview(ctx, renderer.Android{Root: root, Target: target}, query, result)
	if err != nil {
		return err
	}
	for _, warning := range output.Warnings {
		fmt.Fprintln(os.Stderr, "Warning:", warning)
	}
	paths, err := saveImages(output, outputPath)
	if err != nil {
		return err
	}
	proto := imgrender.DetectGraphics()
	width, height := imgrender.TerminalSize(os.Stdout)
	for i, path := range paths {
		fmt.Fprintln(os.Stderr, "Preview saved to", path)
		fmt.Print(proto.Render(output.Images[i].PNG, width, height))
	}
	fmt.Fprintf(os.Stderr, "Completed in %s (build/render %s)\n", time.Since(started).Round(time.Millisecond), output.Elapsed.Round(time.Millisecond))
	return nil
}

// Multiple annotation/provider images are kept individually instead of silently
// selecting one or overwriting the requested file.
func saveImages(output renderer.Output, path string) ([]string, error) {
	var paths []string
	for _, image := range output.Images {
		dest := path
		if len(output.Images) > 1 || strings.ToLower(filepath.Ext(path)) != ".png" {
			dir := path
			if strings.ToLower(filepath.Ext(path)) == ".png" {
				dir = strings.TrimSuffix(path, filepath.Ext(path))
			}
			name := strings.NewReplacer("/", "_", "\\", "_", ":", "_").Replace(image.MethodFQN + "_" + image.PreviewID + "_" + image.Case)
			dest = filepath.Join(dir, name)
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(dest, image.PNG, 0644); err != nil {
			return nil, err
		}
		paths = append(paths, dest)
	}
	return paths, nil
}
