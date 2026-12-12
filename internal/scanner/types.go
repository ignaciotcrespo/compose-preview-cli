package scanner

import "encoding/json"

// PreviewFunc represents one direct or expanded @Preview configuration.
type PreviewFunc struct {
	PreviewID    string            // canonical renderer preview/configuration ID
	Case         string            // renderer output filename (parameter-provider case)
	Package      string            // e.g. "com.example.myapp.ui"
	FunctionName string            // e.g. "MyButtonPreview"
	FQN          string            // Package + "." + FunctionName
	FilePath     string            // absolute path to .kt file
	LineNumber   int               // line of the direct annotation or wrapper usage
	PreviewName  string            // from @Preview(name = "...")
	Params       map[string]string // other @Preview params
	Module       string            // gradle module name (e.g. ":app")
}

// Module represents a gradle module containing previews.
type Module struct {
	Name            string        // e.g. ":app"
	Path            string        // absolute path to module root
	Previews        []PreviewFunc // previews found in this module
	ComposableCount int           // total @Composable functions (with and without @Preview)
}

// ScanResult holds the complete scan output.
type ScanResult struct {
	Modules     []Module
	AllPreviews []PreviewFunc // flat list across all modules
	ProjectName string
}

// CacheKey distinguishes annotations and parameter cases of the same method.
func (p PreviewFunc) CacheKey() string {
	if p.PreviewID != "" {
		data, _ := json.Marshal([]string{p.FQN, p.PreviewID, p.Case})
		return string(data)
	}
	data, _ := json.Marshal(struct {
		FQN, PreviewID, Case, Name string
		Params                     map[string]string
	}{p.FQN, p.PreviewID, p.Case, p.PreviewName, p.Params})
	return string(data)
}
