package renderer

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ScreenSize describes a layout viewport in dp, rather than an OEM device.
type ScreenSize struct {
	ID     string `json:"id"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

var ScreenSizes = []ScreenSize{{"compact", 360, 800}, {"phone", 412, 915}, {"tablet", 840, 1180}}

type ScreenOptions struct {
	FQN       string  `json:"fqn"`
	FontScale float64 `json:"fontScale"`
}

type screenContextKey struct{}

func screenOptions(ctx context.Context) *ScreenOptions {
	options, _ := ctx.Value(screenContextKey{}).(*ScreenOptions)
	return options
}

//go:embed screens.gradle
var screensGradle []byte

func identifyScreens(output *Output, options *ScreenOptions) error {
	if options == nil {
		return nil
	}
	if len(output.Images) != len(ScreenSizes) {
		return fmt.Errorf("screen-size rendering expected %d images, received %d (multiple parameter-provider cases are not supported in this window)", len(ScreenSizes), len(output.Images))
	}
	seen := map[string]bool{}
	for i := range output.Images {
		img := &output.Images[i]
		id := ""
		for _, size := range ScreenSizes {
			if strings.Contains(img.PreviewID, "screens-"+size.ID) {
				id = size.ID
				break
			}
		}
		if id == "" {
			// Older CLIs expose declaration ordinals instead of configuration IDs.
			bare := options.FQN[strings.LastIndex(options.FQN, ".")+1:]
			name := strings.TrimSuffix(filepath.Base(img.Case), ".png")
			if img.PreviewID == bare && strings.HasPrefix(name, bare+"_") {
				ordinal, err := strconv.Atoi(strings.TrimPrefix(name, bare+"_"))
				if err == nil && ordinal >= 0 && ordinal < len(ScreenSizes) {
					id = ScreenSizes[ordinal].ID
				}
			}
		}
		if id == "" || seen[id] {
			return fmt.Errorf("renderer did not identify each screen-size configuration uniquely")
		}
		seen[id] = true
		img.ScreenID = id
	}
	return nil
}

// prepareScreens supplies a temporary classpath overlay to the real build and
// renderer. It never changes a source file or a compiled project class.
func prepareScreens(options *ScreenOptions) (script, config string, cleanup func(), err error) {
	if options == nil {
		return "", "", func() {}, nil
	}
	if options.FQN == "" || (options.FontScale != 1 && options.FontScale != 2) {
		return "", "", nil, fmt.Errorf("invalid screen-size render options")
	}
	dir, err := os.MkdirTemp("", "compose-preview-screens-")
	if err != nil {
		return "", "", nil, err
	}
	cleanup = func() {
		// The runfiles task owns its manifest. Restore its original classpath so
		// an up-to-date normal build cannot reuse a deleted overlay.
		path, readErr := os.ReadFile(filepath.Join(dir, "manifest-path.txt"))
		original, originalErr := os.ReadFile(filepath.Join(dir, "original-manifest.json"))
		if readErr == nil && originalErr == nil {
			current, currentErr := os.ReadFile(string(path))
			var model struct {
				Classpath []string `json:"classpath"`
			}
			if currentErr == nil && json.Unmarshal(current, &model) == nil && len(model.Classpath) > 0 && model.Classpath[0] == filepath.Join(dir, "classes") {
				_ = os.WriteFile(string(path), original, 0600)
			}
		}
		_ = os.RemoveAll(dir)
	}
	script, config = filepath.Join(dir, "screens.gradle"), filepath.Join(dir, "options.json")
	data, _ := json.Marshal(struct {
		*ScreenOptions
		Output string       `json:"output"`
		Sizes  []ScreenSize `json:"sizes"`
	}{options, dir, ScreenSizes})
	if err = os.WriteFile(script, screensGradle, 0600); err == nil {
		err = os.WriteFile(config, data, 0600)
	}
	if err != nil {
		cleanup()
		return "", "", nil, err
	}
	return script, config, cleanup, nil
}
