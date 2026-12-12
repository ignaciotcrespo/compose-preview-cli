package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ignaciotcrespo/compose-preview-cli/internal/adb"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/gradle"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/renderer"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/scanner"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/server"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/ui"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/ui/imgrender"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/ui/screenshot"
)

// version is set by goreleaser via ldflags.
var version = "dev"

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "-v") {
		fmt.Println("compose-preview", version)
		return
	}

	// Check for flags
	webMode := false
	deviceMode := false
	rendererMode, sessionStdio := renderer.Auto, false
	graphicsMode := imgrender.GraphicsAuto
	target := ""
	listMode := false
	clearCache := false
	dismissDialog := false
	runPreview := ""
	screenshotPreview := ""
	screenshotOutput := "preview.png"
	screenshotDelay := 1
	webPort := 9999
	args := []string{}
	for i := 1; i < len(os.Args); i++ {
		arg := os.Args[i]
		if arg == "--help" || arg == "-h" {
			fmt.Println(`compose-preview [project-path] [options]

Render Compose previews without a device, emulator, or IDE.
Requires the official Android CLI with preview list/render support.

  --target :app@freeDebug  Android build reference (default: detected module@debug)
                          Use @debug for a standalone root library
  --renderer auto|cli|session
                          Auto prefers a compatible persistent session (default)
                          cli uses the public Android CLI; session requires compatibility
  --experimental-session  Alias for --renderer session
  --session-stdio         Persistent JSONL frontend for automation (auto fallback)
  --graphics auto|kitty|iterm2|text|none
                          Pane/fullscreen image display (independent of renderer)
  --device                Use the legacy ADB backend instead
  --web                   Open the TUI and HD preview in a browser
  --port 9999             Web server port
  --list                  List compiled previews as JSON (source scan in device mode)
  --run NAME              Render a preview (launch on device with --device)
  --screenshot NAME       Render and save PNG(s)
  --output preview.png    Output file; multiple images use a sibling directory
  --clear                 Clear cached previews
  --delay 1               Capture delay in seconds (device mode only)
  --dismiss-dialog        Dismiss compatibility dialog (device mode only)`)
			return
		} else if arg == "--experimental-session" {
			rendererMode = renderer.Persistent
		} else if arg == "--renderer" || strings.HasPrefix(arg, "--renderer=") {
			value := strings.TrimPrefix(arg, "--renderer=")
			if arg == "--renderer" {
				if i+1 >= len(os.Args) {
					fmt.Fprintln(os.Stderr, "Error: --renderer requires auto, cli, or session")
					os.Exit(1)
				}
				i++
				value = os.Args[i]
			}
			parsed, err := renderer.ParseMode(value)
			if err != nil {
				fmt.Fprintln(os.Stderr, "Error:", err)
				os.Exit(1)
			}
			rendererMode = parsed
		} else if arg == "--session-stdio" {
			sessionStdio = true
		} else if arg == "--graphics" || strings.HasPrefix(arg, "--graphics=") {
			value := strings.TrimPrefix(arg, "--graphics=")
			if arg == "--graphics" {
				if i+1 >= len(os.Args) {
					fmt.Fprintln(os.Stderr, "Error: --graphics requires a mode")
					os.Exit(1)
				}
				i++
				value = os.Args[i]
			}
			parsed, err := imgrender.ParseGraphics(value)
			if err != nil {
				fmt.Fprintln(os.Stderr, "Error:", err)
				os.Exit(1)
			}
			graphicsMode = parsed
		} else if arg == "--device" {
			deviceMode = true
		} else if arg == "--target" && i+1 < len(os.Args) {
			i++
			target = os.Args[i]
		} else if strings.HasPrefix(arg, "--target=") {
			target = strings.TrimPrefix(arg, "--target=")
		} else if arg == "--web" || arg == "-w" {
			webMode = true
		} else if arg == "--list" || arg == "-l" {
			listMode = true
		} else if (arg == "--run" || arg == "-r") && i+1 < len(os.Args) {
			i++
			runPreview = os.Args[i]
		} else if arg == "--screenshot" && i+1 < len(os.Args) {
			i++
			screenshotPreview = os.Args[i]
		} else if arg == "--output" && i+1 < len(os.Args) {
			i++
			screenshotOutput = os.Args[i]
		} else if arg == "--delay" && i+1 < len(os.Args) {
			i++
			d, err := strconv.Atoi(os.Args[i])
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: invalid delay %q\n", os.Args[i])
				os.Exit(1)
			}
			screenshotDelay = d
		} else if arg == "--clear" {
			clearCache = true
		} else if arg == "--dismiss-dialog" {
			dismissDialog = true
		} else if (arg == "--port" || arg == "-p") && i+1 < len(os.Args) {
			i++
			p, err := strconv.Atoi(os.Args[i])
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: invalid port %q\n", os.Args[i])
				os.Exit(1)
			}
			webPort = p
		} else {
			args = append(args, arg)
		}
	}

	if (rendererMode == renderer.Persistent || sessionStdio) && deviceMode {
		fmt.Fprintln(os.Stderr, "Error: persistent sessions are device-free; omit --device")
		os.Exit(1)
	}
	if sessionStdio && (webMode || listMode || runPreview != "" || screenshotPreview != "") {
		fmt.Fprintln(os.Stderr, "Error: --session-stdio cannot be combined with web/list/one-shot modes")
		os.Exit(1)
	}
	if rendererMode == renderer.Persistent && !sessionStdio && (runPreview != "" || screenshotPreview != "") {
		fmt.Fprintln(os.Stderr, "Error: use --session-stdio for repeated renders, or --renderer cli for one-shot output")
		os.Exit(1)
	}

	// Determine project root
	dir := "."
	if len(args) > 0 {
		dir = args[0]
	}

	absDir, err := filepath.Abs(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	root, err := gradle.FindProjectRoot(absDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		fmt.Fprintf(os.Stderr, "Run this command from an Android/Gradle project directory, or pass the path as an argument.\n")
		os.Exit(1)
	}

	if clearCache {
		dir := screenshot.StorageDir()
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintf(os.Stderr, "Error clearing cache: %v\n", err)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "Cleared screenshot cache: %s\n", dir)
		return
	}

	result := scanner.Scan(root)
	if target == "" {
		target = renderer.DefaultTarget(result)
	}
	if sessionStdio {
		if err := runSessionStdio(root, target, rendererMode); err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
			os.Exit(1)
		}
		return
	}
	if webMode {
		runWebMode(root, webPort, target, deviceMode, rendererMode, graphicsMode)
		return
	}
	// One-shot rendering can resolve an explicit FQN or an exact source match
	// without building a complete preview catalog first. The renderer still
	// compiles and validates it; ambiguous/custom declarations use discovery.
	if !deviceMode && !listMode && (runPreview != "" || screenshotPreview != "") {
		query := runPreview
		if screenshotPreview != "" {
			query = screenshotPreview
		}
		if err := runHostMode(root, target, query, screenshotOutput, result); err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
			os.Exit(1)
		}
		return
	}
	if !deviceMode {
		fmt.Fprintln(os.Stderr, "Discovering compiled Compose previews (Android CLI)...")
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		var err error
		result, err = (renderer.Android{Root: root, Target: target}).Discover(ctx, result)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
			os.Exit(1)
		}
	}
	if listMode {
		runListResult(result, root)
		return
	}
	if deviceMode {
		if runPreview != "" {
			runPreviewMode(root, runPreview)
			return
		}
		if screenshotPreview != "" {
			runScreenshotMode(root, screenshotPreview, screenshotOutput, screenshotDelay)
			return
		}
	}
	fmt.Fprintf(os.Stderr, "Found %d previews across %d modules\n", len(result.AllPreviews), len(result.Modules))

	if len(result.AllPreviews) == 0 {
		totalComposables := 0
		for _, mod := range result.Modules {
			totalComposables += mod.ComposableCount
		}
		if totalComposables > 0 {
			fmt.Fprintf(os.Stderr, "No @Preview composables found, but %d @Composable functions exist.\n", totalComposables)
			fmt.Fprintf(os.Stderr, "Add @Preview annotations to enable preview browsing.\n")
		} else {
			fmt.Fprintf(os.Stderr, "No @Preview or @Composable functions found.\n")
		}
		os.Exit(0)
	}

	// Launch TUI
	display := imgrender.NewDisplay(os.Stdout, graphicsMode)
	defer display.Close()
	var terminalProgram atomic.Pointer[tea.Program]
	input := io.Reader(os.Stdin)
	var bridge *imgrender.InputBridge
	if imgrender.TerminalOutput(os.Stdin) {
		bridge, err = imgrender.NewInputBridge(os.Stdin, func(reply imgrender.TerminalReply) {
			if p := terminalProgram.Load(); p != nil {
				p.Send(reply)
			}
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error initializing terminal input:", err)
			os.Exit(1)
		}
		defer bridge.Close()
		input = bridge.Input
	}
	model := ui.NewModel(result, root, ui.Options{
		Display:         display,
		RendererMode:    rendererMode,
		Device:          deviceMode,
		Target:          target,
		DismissDialog:   dismissDialog,
		ScreenshotDelay: time.Duration(screenshotDelay) * time.Second,
	})
	p := tea.NewProgram(model, tea.WithInput(input), tea.WithOutput(display), tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithReportFocus())
	terminalProgram.Store(p)
	final, err := p.Run()
	terminalProgram.Store(nil)
	if bridge != nil {
		bridge.Close()
	}
	display.Close()
	if finalModel, ok := final.(ui.Model); ok {
		finalModel.Close()
	} else {
		model.Close()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func runWebMode(root string, port int, target string, device bool, mode renderer.Mode, graphics imgrender.GraphicsMode) {
	// In web mode, start the server and open the browser.
	// The server spawns the TUI in a PTY internally.
	goBinary, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	backend := renderer.CacheBackend(mode)
	childArgs := []string{"--target", target, "--renderer", mode.String(), "--graphics", graphics.String()}
	pollInterval := 200 * time.Millisecond
	if mode != renderer.CLI && !device {
		pollInterval = 50 * time.Millisecond
	}
	if device {
		backend = "adb"
		childArgs = append(childArgs, "--device")
	}
	srv := server.New(port, goBinary, root, server.Options{SharedDir: screenshot.NewCache(root, target, backend).SharedDir(), Args: childArgs, PollInterval: pollInterval})
	defer srv.Stop()
	actualPort, err := srv.Start()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error starting server: %v\n", err)
		os.Exit(1)
	}

	url := fmt.Sprintf("http://localhost:%d", actualPort)
	fmt.Fprintf(os.Stderr, "Compose Preview running at %s\n", url)

	// Open browser
	switch runtime.GOOS {
	case "darwin":
		exec.Command("open", url).Start()
	case "windows":
		exec.Command("cmd", "/c", "start", url).Start()
	default:
		exec.Command("xdg-open", url).Start()
	}

	// Keep running until Ctrl+C
	fmt.Fprintf(os.Stderr, "Press Ctrl+C to stop\n")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
}

func runListResult(result scanner.ScanResult, root string) {

	type previewEntry struct {
		Module   string `json:"module"`
		Function string `json:"function"`
		FQN      string `json:"fqn"`
		File     string `json:"file"`
		Line     int    `json:"line"`
		Name     string `json:"name,omitempty"`
	}

	var entries []previewEntry
	for _, p := range result.AllPreviews {
		rel, _ := filepath.Rel(root, p.FilePath)
		entries = append(entries, previewEntry{
			Module:   p.Module,
			Function: p.FunctionName,
			FQN:      p.FQN,
			File:     rel,
			Line:     p.LineNumber,
			Name:     p.PreviewName,
		})
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.Encode(entries)
}

// resolvedPreview holds everything needed to launch a preview on a device.
type resolvedPreview struct {
	preview  scanner.PreviewFunc
	serial   string
	packages []string
}

// resolvePreview scans the project, finds the matching preview, device, and installed app.
func resolvePreview(root, query string) resolvedPreview {
	result := scanner.Scan(root)
	if len(result.AllPreviews) == 0 {
		fmt.Fprintf(os.Stderr, "No @Preview composables found.\n")
		os.Exit(1)
	}

	var match *scanner.PreviewFunc
	var partialMatches []scanner.PreviewFunc
	queryLower := strings.ToLower(query)
	for i, p := range result.AllPreviews {
		if p.FQN == query || p.FunctionName == query {
			match = &result.AllPreviews[i]
			break
		}
		if strings.Contains(strings.ToLower(p.FunctionName), queryLower) {
			partialMatches = append(partialMatches, p)
		}
	}
	if match == nil && len(partialMatches) == 1 {
		match = &partialMatches[0]
	}
	if match == nil {
		if len(partialMatches) > 1 {
			fmt.Fprintf(os.Stderr, "Multiple previews match %q:\n", query)
			for _, p := range partialMatches {
				fmt.Fprintf(os.Stderr, "  %s  (%s)\n", p.FunctionName, p.FQN)
			}
		} else {
			fmt.Fprintf(os.Stderr, "No preview found matching %q\n", query)
		}
		os.Exit(1)
	}

	devices, err := adb.DetectDevices()
	if err != nil || len(devices) == 0 {
		fmt.Fprintf(os.Stderr, "Error: no device connected\n")
		os.Exit(1)
	}
	serial := devices[0].Serial

	appId, _ := findAppApplicationId(result.Modules, root)
	if appId == "" {
		fmt.Fprintf(os.Stderr, "Error: could not detect applicationId — check build.gradle.kts\n")
		os.Exit(1)
	}

	packages := adb.FindInstalledPackage(serial, appId)
	if len(packages) == 0 {
		fmt.Fprintf(os.Stderr, "Error: app not installed on %s\n", serial)
		fmt.Fprintf(os.Stderr, "Install it first:\n")
		fmt.Fprintf(os.Stderr, "  compose-preview          (TUI, press 'i')\n")
		fmt.Fprintf(os.Stderr, "  ./gradlew installDebug   (manual)\n")
		os.Exit(1)
	}

	return resolvedPreview{preview: *match, serial: serial, packages: packages}
}

// launchPreview launches the preview on the device, trying all installed variants.
func launchPreview(r resolvedPreview) {
	fmt.Fprintf(os.Stderr, "Launching %s on %s...\n", r.preview.FunctionName, r.serial)
	for _, pkg := range r.packages {
		if err := adb.LaunchPreview(r.serial, pkg, r.preview.FQN, false); err == nil {
			fmt.Fprintf(os.Stderr, "Launched: %s (%s)\n", r.preview.FunctionName, pkg)
			return
		}
	}
	fmt.Fprintf(os.Stderr, "Error: failed to launch preview with any installed variant\n")
	os.Exit(1)
}

func runPreviewMode(root, query string) {
	r := resolvePreview(root, query)
	launchPreview(r)
}

func runScreenshotMode(root, query, output string, delay int) {
	r := resolvePreview(root, query)
	launchPreview(r)

	fmt.Fprintf(os.Stderr, "Waiting %ds for preview to render...\n", delay)
	time.Sleep(time.Duration(delay) * time.Second)

	png, err := adb.CaptureScreenshot(r.serial)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error capturing screenshot: %v\n", err)
		os.Exit(1)
	}

	if err := os.WriteFile(output, png, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "Error writing %s: %v\n", output, err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "Screenshot saved to %s\n", output)

	// Display inline using the best available terminal graphics protocol
	proto := imgrender.DetectGraphics()
	w, h := imgrender.TerminalSize(os.Stdout)
	fmt.Print(proto.Render(png, w, h))
}

func findAppApplicationId(modules []scanner.Module, projectRoot string) (string, string) {
	for _, name := range []string{":composeApp", ":app"} {
		for _, mod := range modules {
			if mod.Name == name {
				if id := gradle.FindApplicationId(mod.Path); id != "" {
					return id, mod.Path
				}
			}
		}
	}
	for _, mod := range modules {
		if id := gradle.FindApplicationId(mod.Path); id != "" {
			return id, mod.Path
		}
	}
	return "", ""
}
