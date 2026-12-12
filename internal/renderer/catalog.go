package renderer

import (
	"context"
	"strings"

	"github.com/ignaciotcrespo/compose-preview-cli/internal/scanner"
)

// Discover uses the compiled catalog as authority and enriches it with source
// locations when the lightweight scanner can identify the declaration.
func (a Android) Discover(ctx context.Context, source scanner.ScanResult) (scanner.ScanResult, error) {
	catalog, err := a.List(ctx)
	if err != nil {
		return source, err
	}
	result := scanner.ScanResult{ProjectName: source.ProjectName}
	for _, mod := range source.Modules {
		mod.Previews = nil
		result.Modules = append(result.Modules, mod)
	}
	target := strings.Split(a.Target, "@")[0]
	if target == "" {
		target = ":"
	}
	for _, entry := range catalog {
		p := scanner.PreviewFunc{FQN: entry.MethodFQN, PreviewName: entry.Name, Params: entry.PreviewParams, Module: target}
		parts := strings.Split(entry.MethodFQN, ".")
		p.FunctionName = parts[len(parts)-1]
		for _, candidate := range source.AllPreviews {
			if candidate.FQN == entry.MethodFQN {
				p.FilePath, p.LineNumber, p.Module, p.Package = candidate.FilePath, candidate.LineNumber, candidate.Module, candidate.Package
				break
			}
		}
		found := false
		for i := range result.Modules {
			if result.Modules[i].Name == p.Module {
				result.Modules[i].Previews = append(result.Modules[i].Previews, p)
				found = true
				break
			}
		}
		if !found {
			result.Modules = append(result.Modules, scanner.Module{Name: p.Module, Previews: []scanner.PreviewFunc{p}})
		}
		result.AllPreviews = append(result.AllPreviews, p)
	}
	return result, nil
}
