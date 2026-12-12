package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/renderer"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/scanner"
)

type hostRenderMsg struct {
	id      uint64
	preview scanner.PreviewFunc
	result  renderer.Result
}
type inputTickMsg struct{}
type inputSnapshotMsg struct {
	fingerprint string
	err         error
}
type hostDiscoveryMsg struct {
	result scanner.ScanResult
	err    error
}

var errInputsChanged = renderer.ErrInputsChanged

const inputPollInterval = 200 * time.Millisecond
const renderDebounce = 100 * time.Millisecond

func (m *Model) initHost() {
	m.hostContext, m.hostCancel = context.WithCancel(context.Background())
	m.android = renderer.Android{Root: m.projectRoot, Target: m.target}
	m.deviceStatus = "host"
	m.needsBuild = false
	m.buildWarning = ""
	m.session = fmt.Sprintf("%d:", time.Now().UnixNano())
	m.sourceFingerprint, _ = renderer.Fingerprint(m.projectRoot)
	m.screenshotCache.SetGeneration(m.sourceFingerprint)
	m.restoreCachedPreviews()
	android := m.android
	m.hostRenderer = renderer.NewHost(m.projectRoot, m.target, m.rendererMode)
	render := m.hostRenderer.Render
	debounce := renderDebounce
	if m.rendererMode != renderer.CLI {
		debounce = 25 * time.Millisecond
	}
	m.renderQueue = renderer.NewQueue(func(ctx context.Context, fqns []string) (renderer.Output, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		before, err := renderer.Fingerprint(android.Root)
		if err != nil {
			return renderer.Output{}, err
		}
		output, err := render(ctx, fqns)
		if err != nil {
			return output, err
		}
		after, err := renderer.Fingerprint(android.Root)
		if err != nil {
			return renderer.Output{}, err
		}
		if before != after {
			return renderer.Output{}, errInputsChanged
		}
		output.Fingerprint = after
		return output, nil
	}, debounce)
}

// Close cancels this frontend's queued commands. The official shared daemon is
// left to its idle timeout, since releasing it would interrupt other frontends.
// Persistent sessions stop only the private renderer they started.
func (m Model) Close() {
	if m.hostCancel != nil {
		m.hostCancel()
	}
	if m.renderQueue != nil {
		m.renderQueue.Close()
	}
	if m.hostRenderer != nil {
		m.hostRenderer.Close()
	}
	if m.webServer != nil {
		m.webServer.Stop()
	}
}

func (m Model) selectedPreview() (scanner.PreviewFunc, bool) {
	previews := m.filteredPreviews()
	if m.state.PreviewSel < 0 || m.state.PreviewSel >= len(previews) {
		return scanner.PreviewFunc{}, false
	}
	return previews[m.state.PreviewSel], true
}
func (m Model) selectionKey() string {
	if m.screens != nil {
		return m.screens.boardKey()
	}
	if p, ok := m.selectedPreview(); ok {
		return p.CacheKey()
	}
	return ""
}
func (m Model) publishSelection() {
	if m.screens != nil {
		m.publishScreens()
		return
	}
	if p, ok := m.selectedPreview(); ok {
		if message, failed := m.previewErrors[p.FQN]; failed {
			m.screenshotCache.SignalError(p.FQN, message, p.CacheKey())
			return
		}
		if m.capturing && p.FQN == m.previewFQN {
			m.screenshotCache.SignalCapturing(p.FQN, p.CacheKey())
			return
		}
		m.screenshotCache.SignalSelection(p.CacheKey(), p.FQN)
	} else {
		m.screenshotCache.SignalSelection("", "")
	}
}
func (m *Model) startHostRender() tea.Cmd {
	if m.screens != nil {
		return m.startScreenRender()
	}
	p, ok := m.selectedPreview()
	if !ok {
		m.errorMsg = "No preview selected"
		return nil
	}
	if m.discovering {
		m.statusMsg = "Discovering previews; render after discovery finishes"
		return nil
	}
	m.hostRequest++
	id := m.hostRequest
	m.capturing = true
	m.hostRendered = true
	m.previewFQN = p.FQN
	m.errorMsg = ""
	delete(m.previewErrors, p.FQN)
	m.statusMsg = "Rendering " + p.FunctionName + "..."
	m.screenshotCache.SignalCapturing(p.FQN, p.CacheKey())
	result := m.renderQueue.Submit(renderer.Request{FQNs: []string{p.FQN}, Generation: m.session + m.sourceFingerprint})
	return func() tea.Msg { return hostRenderMsg{id: id, preview: p, result: <-result} }
}
func (m Model) watchInputs() tea.Cmd {
	interval := inputPollInterval
	if m.hostRenderer != nil && m.hostRenderer.Status().Backend != renderer.CLI {
		interval = 50 * time.Millisecond
	}
	return tea.Tick(interval, func(time.Time) tea.Msg { return inputTickMsg{} })
}

func (m *Model) updateHost(msg tea.Msg) (bool, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.FocusMsg:
		return true, nil
	case inputTickMsg:
		root := m.projectRoot
		return true, func() tea.Msg {
			fingerprint, err := renderer.Fingerprint(root)
			return inputSnapshotMsg{fingerprint: fingerprint, err: err}
		}
	case inputSnapshotMsg:
		if msg.err != nil {
			m.errorMsg = "Watch inputs: " + msg.err.Error()
			return true, m.watchInputs()
		}
		var render tea.Cmd
		if msg.fingerprint != m.sourceFingerprint {
			m.sourceFingerprint = msg.fingerprint
			m.renderQueue.Invalidate()
			m.hostRequest++
			m.capturing = false
			m.screenshotCache.SetGeneration(m.sourceFingerprint)
			m.previewErrors = map[string]string{}
			m.publishSelection()
			if m.hostRendered {
				render = m.startHostRender()
			}
		}
		return true, tea.Batch(m.watchInputs(), render)
	case hostRenderMsg:
		if msg.id != m.hostRequest {
			return true, nil
		}
		m.capturing = false
		if errors.Is(msg.result.Err, renderer.ErrSuperseded) {
			return true, nil
		}
		if errors.Is(msg.result.Err, errInputsChanged) {
			m.statusMsg = errInputsChanged.Error()
			return true, m.startHostRender()
		}
		if msg.result.Err != nil {
			m.previewErrors[msg.preview.FQN] = msg.result.Err.Error()
			if p, ok := m.selectedPreview(); ok && p.FQN == msg.preview.FQN {
				m.errorMsg = "Render failed: " + msg.result.Err.Error()
				m.publishSelection()
			}
			return true, nil
		}
		// The successful build may include edits that preceded the next watch tick.
		// Its before/after fingerprint was stable, so use that generation directly.
		m.sourceFingerprint = msg.result.Output.Fingerprint
		m.screenshotCache.SetGeneration(m.sourceFingerprint)
		var cacheErr error
		if options := msg.result.Request.Screens; options != nil {
			cacheErr = m.applyScreenOutput(msg.result.Output, *options)
		} else {
			cacheErr = m.applyHostOutput(msg.result.Output)
		}
		if err := cacheErr; err != nil {
			m.errorMsg = err.Error()
			m.previewErrors[msg.preview.FQN] = err.Error()
			m.publishSelection()
			return true, nil
		}
		delete(m.previewErrors, msg.preview.FQN)
		m.errorMsg = ""
		m.statusMsg = fmt.Sprintf("Rendered %s (%d images, %s including build)", msg.preview.FunctionName, len(msg.result.Output.Images), msg.result.Output.Elapsed.Round(time.Millisecond))
		if len(msg.result.Output.Warnings) > 0 {
			m.statusMsg += " · warning: " + strings.Join(msg.result.Output.Warnings, "; ")
		}
		m.publishSelection()
		return true, nil
	case hostDiscoveryMsg:
		m.discovering = false
		if msg.err != nil {
			m.errorMsg = msg.err.Error()
			return true, nil
		}
		selected, hadSelection := m.selectedPreview()
		m.applyRescan(msg.result)
		m.restoreCachedPreviews()
		if hadSelection {
			m.restorePreview(selected.CacheKey(), selected.FQN)
		}

		m.statusMsg = fmt.Sprintf("Discovered %d previews", len(msg.result.AllPreviews))
		m.errorMsg = ""
		m.publishSelection()
		if m.screens != nil {
			return true, m.ensureScreens()
		}
		return true, nil
	}
	return false, nil
}

// applyHostOutput expands annotation/provider cases into distinct browser rows.
func (m *Model) applyHostOutput(output renderer.Output) error {
	byMethod := map[string][]scanner.PreviewFunc{}
	for _, image := range output.Images {
		base := scanner.PreviewFunc{FQN: image.MethodFQN, Module: strings.Split(m.target, "@")[0]}
		for _, p := range m.scanResult.AllPreviews {
			if p.FQN == image.MethodFQN {
				base = p
				break
			}
		}
		base = renderedPreview(base, image)
		if base.FunctionName == "" {
			parts := strings.Split(base.FQN, ".")
			base.FunctionName = parts[len(parts)-1]
		}
		if err := m.screenshotCache.Put(base.CacheKey(), image.PNG); err != nil {
			return fmt.Errorf("cache rendered preview: %w", err)
		}
		byMethod[image.MethodFQN] = append(byMethod[image.MethodFQN], base)
	}
	for fqn, previews := range byMethod {
		if err := m.screenshotCache.SavePreviews(fqn, previews); err != nil {
			return fmt.Errorf("cache preview catalog: %w", err)
		}
	}
	m.replaceRenderedPreviews(byMethod)
	return nil
}

func (m *Model) restoreCachedPreviews() {
	byMethod := map[string][]scanner.PreviewFunc{}
	for _, p := range m.scanResult.AllPreviews {
		if _, seen := byMethod[p.FQN]; seen {
			continue
		}
		cases := m.screenshotCache.Previews(p.FQN)
		for i := range cases {
			cases[i].FilePath, cases[i].LineNumber = p.FilePath, p.LineNumber
			cases[i].Module, cases[i].Package = p.Module, p.Package
		}
		if len(cases) > 0 {
			byMethod[p.FQN] = cases
		}
	}
	m.replaceRenderedPreviews(byMethod)
	if len(byMethod) > 0 {
		m.hostRendered = true
	}
}

func (m *Model) replaceRenderedPreviews(byMethod map[string][]scanner.PreviewFunc) {
	selected, hadSelection := m.selectedPreview()
	result := m.scanResult
	result.AllPreviews = nil
	result.Modules = append([]scanner.Module(nil), m.scanResult.Modules...)
	for i, mod := range result.Modules {
		var previews []scanner.PreviewFunc
		added := map[string]bool{}
		for _, p := range mod.Previews {
			if replacements, ok := byMethod[p.FQN]; ok {
				if !added[p.FQN] {
					previews = append(previews, replacements...)
					added[p.FQN] = true
				}
			} else {
				previews = append(previews, p)
			}
		}
		result.Modules[i].Previews = previews
		result.AllPreviews = append(result.AllPreviews, previews...)
	}
	m.applyRescan(result)
	// Preserve selection when another method finished rendering in the background.
	if hadSelection {
		m.restorePreview(selected.CacheKey(), selected.FQN)
	}
}

func (m *Model) discoverHost() tea.Cmd {
	if m.capturing || m.discovering {
		m.statusMsg = "Wait for the current render/discovery before refreshing"
		return nil
	}
	m.discovering = true
	m.statusMsg = "Discovering compiled previews..."
	m.errorMsg = ""
	android, root, parent := m.android, m.projectRoot, m.hostContext
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
		defer cancel()
		result, err := android.Discover(ctx, scanner.Scan(root))
		return hostDiscoveryMsg{result: result, err: err}
	}
}

func renderedPreview(base scanner.PreviewFunc, image renderer.Image) scanner.PreviewFunc {
	base.PreviewID = image.PreviewID
	base.Case = image.Case
	base.Params = nil
	name := strings.Trim(strings.TrimPrefix(image.PreviewID, image.MethodFQN), "_")
	stem := strings.TrimSuffix(image.Case, ".png")
	if index := strings.LastIndex(stem, "_"); index >= 0 {
		name += " [" + stem[index+1:] + "]"
	}
	base.PreviewName = strings.TrimSpace(name)
	return base
}

// Selection indices refer to the filtered list, not the module's raw catalog.
func (m *Model) restorePreview(key, fqn string) bool {
	previousModule := m.state.ModuleSel
	for _, matchKey := range []bool{true, false} {
		if (matchKey && key == "") || (!matchKey && fqn == "") {
			continue
		}
		for i := range m.modules {
			m.state.ModuleSel = i
			for j, p := range m.filteredPreviews() {
				if (matchKey && p.CacheKey() == key) || (!matchKey && p.FQN == fqn) {
					m.state.PreviewSel = j
					return true
				}
			}
		}
	}
	m.state.ModuleSel = previousModule
	return false
}
