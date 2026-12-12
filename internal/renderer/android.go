// Package renderer renders Compose previews on the host through the official
// Android CLI. The CLI owns compilation and the shared renderer daemon.
package renderer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Android struct{ Root, Target, Binary string }

type Preview struct {
	MethodFQN     string            `json:"methodFqn"`
	Name          string            `json:"name"`
	PreviewParams map[string]string `json:"previewParams"`
}

type Issue struct {
	Type     string `json:"type"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	// Preserve nested diagnostic details across CLI versions.
	Details json.RawMessage `json:"details,omitempty"`
}

type Image struct {
	ScreenID  string // verified screen-size overlay configuration
	PreviewID string
	MethodFQN string
	Case      string // output filename distinguishes PreviewParameterProvider cases
	PNG       []byte
}

type Output struct {
	Backend       Mode
	Images        []Image
	Warnings      []string
	Fingerprint   string
	Elapsed       time.Duration
	BuildElapsed  time.Duration
	RenderElapsed time.Duration
	RendererPID   int
}

// Root always names the Gradle workspace root. Giving the CLI an explicit ':'
// avoids its separate androidCliProjectDirs Gradle invocation for @variant.
func (a Android) buildTarget() string {
	if strings.HasPrefix(a.Target, "@") {
		return ":" + a.Target
	}
	return a.Target
}

func (a Android) command(ctx context.Context, args ...string) ([]byte, string, error) {
	binary := a.Binary
	if binary == "" {
		binary = "android"
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = a.Root
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return stdout.Bytes(), stderr.String(), err
	}
	return stdout.Bytes(), stderr.String(), nil
}

// The CLI can report a failed build in JSON while exiting successfully. Its
// stderr contains the actual Gradle error and a path to the complete build log.
// Keep both channels, regardless of the subprocess exit status.
func (a Android) failure(action, message, stderr string, runErr error) error {
	cause := errors.New(message)
	if runErr != nil {
		cause = fmt.Errorf("%s: %w", message, runErr)
	}
	target := a.Target
	if target == "" {
		target = "(default)"
	}
	diagnostics := ""
	if stderr = strings.TrimSpace(stderr); stderr != "" {
		diagnostics = "\n\n" + stderr
	}
	if errors.Is(runErr, exec.ErrNotFound) {
		diagnostics += "\nInstall the official Android CLI with preview list/render support and ensure android is on PATH."
	}
	return fmt.Errorf("%s failed (target %q, workspace %s): %w%s", action, target, a.Root, cause, diagnostics)
}

// The CLI can print a preview-pack download progress line before its JSON on
// first use. Accept a complete JSON response after such a line, while still
// rejecting malformed or truncated responses.
func decodeResponse(data []byte, response any) error {
	err := json.Unmarshal(data, response)
	if err == nil {
		return nil
	}
	for i := 1; i < len(data); i++ {
		if data[i] == '{' && (data[i-1] == '\n' || data[i-1] == '\r') {
			if candidateErr := json.Unmarshal(data[i:], response); candidateErr == nil {
				return nil
			}
		}
	}
	return err
}

func (a Android) List(ctx context.Context) ([]Preview, error) {
	args := []string{"preview", "list"}
	if a.Target != "" {
		args = append(args, a.buildTarget())
	}
	args = append(args, "--all", "--format=json")
	data, stderr, runErr := a.command(ctx, args...)
	var out struct {
		Success     bool      `json:"success"`
		GlobalError string    `json:"globalError"`
		Previews    []Preview `json:"previews"`
	}
	if err := decodeResponse(data, &out); err != nil {
		return nil, a.failure("preview discovery", "invalid Android CLI preview list JSON: "+err.Error(), stderr, runErr)
	}
	if out.GlobalError != "" {
		return nil, a.failure("preview discovery", out.GlobalError, stderr, runErr)
	}
	if runErr != nil {
		return nil, a.failure("preview discovery", "Android CLI command failed", stderr, runErr)
	}
	if !out.Success {
		return nil, a.failure("preview discovery", "Android CLI preview discovery was unsuccessful", stderr, nil)
	}
	for _, p := range out.Previews {
		if p.MethodFQN == "" {
			return nil, fmt.Errorf("Android CLI returned a preview without methodFqn")
		}
	}
	return out.Previews, nil
}

func (a Android) Render(ctx context.Context, fqns []string) (Output, error) {
	started := time.Now()
	// Each invocation gets an empty directory: an existing PNG can never make a
	// failed render look successful, and filenames cannot collide across requests.
	dir, err := os.MkdirTemp("", "compose-preview-render-")
	if err != nil {
		return Output{}, err
	}
	defer os.RemoveAll(dir)
	args := []string{"preview", "render"}
	if a.Target != "" {
		args = append(args, a.buildTarget())
	}
	args = append(args, "--daemon", "--format=json", "--output="+dir)
	seen := map[string]bool{}
	for _, fqn := range fqns {
		if fqn != "" && !seen[fqn] {
			args = append(args, "--fqn="+fqn)
			seen[fqn] = true
		}
	}
	if len(seen) == 0 {
		return Output{}, fmt.Errorf("no preview selected")
	}
	script, config, cleanup, err := prepareScreens(screenOptions(ctx))
	if err != nil {
		return Output{}, err
	}
	defer cleanup()
	if script != "" {
		args = append(args, "--", "-I", script, "-Pcompose.preview.screens="+config, "--no-configuration-cache")
	}
	data, stderr, runErr := a.command(ctx, args...)
	output, err := a.decodeRender(data, stderr, runErr, dir, seen, started)
	if err == nil {
		err = identifyScreens(&output, screenOptions(ctx))
	}
	return output, err
}

func (a Android) decodeRender(data []byte, stderr string, runErr error, dir string, seen map[string]bool, started time.Time) (Output, error) {
	var response struct {
		Success     bool   `json:"success"`
		GlobalError string `json:"globalError"`
		Results     []struct {
			PreviewID string          `json:"previewId"`
			MethodFQN string          `json:"methodFqn"`
			ImagePath string          `json:"imagePath"`
			Error     json.RawMessage `json:"error"` // CLI versions before December 2026
			Issues    []Issue         `json:"issues"`
		} `json:"results"`
	}
	if err := decodeResponse(data, &response); err != nil {
		return Output{}, a.failure("preview render", "invalid Android CLI render JSON: "+err.Error(), stderr, runErr)
	}
	var output Output
	rendered := map[string]bool{}
	var failures []string
	if response.GlobalError != "" {
		failures = append(failures, response.GlobalError)
	}
	for _, r := range response.Results {
		if len(r.Error) > 0 && string(r.Error) != "null" {
			failures = append(failures, string(r.Error))
		}
		failed := false
		for _, issue := range r.Issues {
			diagnostic := issue.Message
			if len(issue.Details) > 0 {
				diagnostic += "\n" + string(issue.Details)
			}
			if strings.EqualFold(issue.Severity, "WARNING") {
				output.Warnings = append(output.Warnings, diagnostic)
			} else if strings.EqualFold(issue.Severity, "ERROR") {
				failed = true
				failures = append(failures, diagnostic)
			}
		}
		if failed || r.ImagePath == "" {
			continue
		}
		if !seen[r.MethodFQN] {
			return Output{}, fmt.Errorf("renderer returned unexpected method %q", r.MethodFQN)
		}
		if r.PreviewID == "" {
			return Output{}, fmt.Errorf("renderer returned no previewId for %s", r.MethodFQN)
		}
		path := r.ImagePath
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return Output{}, fmt.Errorf("renderer output is outside its output directory: %s", path)
		}
		pngData, err := os.ReadFile(path)
		if err != nil {
			return Output{}, fmt.Errorf("read render output: %w", err)
		}
		if _, err := png.DecodeConfig(bytes.NewReader(pngData)); err != nil {
			return Output{}, fmt.Errorf("invalid rendered PNG: %w", err)
		}
		rendered[r.MethodFQN] = true
		output.Images = append(output.Images, Image{PreviewID: r.PreviewID, MethodFQN: r.MethodFQN, Case: filepath.Base(path), PNG: pngData})
	}
	if len(failures) > 0 {
		return Output{}, a.failure("preview render", strings.Join(failures, "\n"), stderr, runErr)
	}
	if runErr != nil {
		return Output{}, a.failure("preview render", "Android CLI command failed", stderr, runErr)
	}
	for fqn := range seen {
		if !rendered[fqn] {
			return Output{}, a.failure("preview render", "Android CLI returned no image for "+fqn, stderr, nil)
		}
	}
	if !response.Success || len(output.Images) == 0 {
		return Output{}, a.failure("preview render", "Android CLI returned no successful preview images", stderr, nil)
	}
	sort.Slice(output.Images, func(i, j int) bool {
		return output.Images[i].PreviewID+output.Images[i].Case < output.Images[j].PreviewID+output.Images[j].Case
	})
	output.Elapsed = time.Since(started)
	return output, nil
}
