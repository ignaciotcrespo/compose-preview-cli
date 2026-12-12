package renderer

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Mode selects the backend for a long-lived frontend. The zero value is Auto.
type Mode string

const (
	Auto       Mode = ""
	CLI        Mode = "cli"
	Persistent Mode = "session"
)

func ParseMode(value string) (Mode, error) {
	switch value {
	case "auto", "":
		return Auto, nil
	case string(CLI):
		return CLI, nil
	case string(Persistent):
		return Persistent, nil
	default:
		return Auto, fmt.Errorf("unknown renderer %q; use auto, cli, or session", value)
	}
}

func (m Mode) String() string {
	if m == Auto {
		return "auto"
	}
	return string(m)
}

// CacheBackend isolates explicit modes and automatic selection. Each frontend
// also has its own generation, so changing backends cannot revive an old frame.
func CacheBackend(mode Mode) string {
	switch mode {
	case CLI:
		return "android-cli"
	case Persistent:
		return SessionBackend
	default:
		return "android-auto"
	}
}

type HostStatus struct {
	Backend        Mode
	FallbackReason string
}

type sessionBackend interface {
	Render(context.Context, []string) (Output, error)
	Close()
}

// Host selects persistence lazily and falls back only for session availability
// failures. Compilation, preview and freshness failures remain real failures.
type Host struct {
	mu       sync.Mutex
	statusMu sync.RWMutex
	status   HostStatus
	mode     Mode
	root     string
	primary  sessionBackend
	public   func(context.Context, []string) (Output, error)
	ctx      context.Context
	cancel   context.CancelFunc
}

func NewHost(root, target string, mode Mode) *Host {
	ctx, cancel := context.WithCancel(context.Background())
	return &Host{mode: mode, root: root, status: HostStatus{Backend: mode}, primary: NewSession(root, target),
		public: (Android{Root: root, Target: target}).Render, ctx: ctx, cancel: cancel}
}

func (h *Host) Status() HostStatus {
	h.statusMu.RLock()
	defer h.statusMu.RUnlock()
	return h.status
}

func (h *Host) setStatus(status HostStatus) {
	h.statusMu.Lock()
	defer h.statusMu.Unlock()
	h.status = status
}

func (h *Host) Render(ctx context.Context, fqns []string) (Output, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	started := time.Now()
	requestCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(h.ctx, cancel)
	defer cancel()
	defer stop()
	if h.ctx.Err() != nil {
		return Output{}, h.ctx.Err()
	}
	if requestCtx.Err() != nil {
		return Output{}, requestCtx.Err()
	}
	if h.Status().Backend == CLI {
		return h.renderPublic(requestCtx, fqns)
	}

	output, err := h.primary.Render(requestCtx, fqns)
	if h.ctx.Err() != nil {
		return Output{}, h.ctx.Err()
	}
	if requestCtx.Err() != nil {
		return Output{}, requestCtx.Err()
	}
	if !errors.Is(err, ErrSessionUnavailable) {
		h.setStatus(HostStatus{Backend: Persistent})
		output.Backend = Persistent
		return output, err
	}
	if h.mode != Auto {
		return Output{}, err
	}

	// Release the private worker before starting the public command. Remember
	// the decision so unsupported setups aren't probed again on every save.
	h.primary.Close()
	reason := err.Error()
	h.setStatus(HostStatus{Backend: CLI, FallbackReason: reason})
	if h.ctx.Err() != nil {
		return Output{}, h.ctx.Err()
	}
	if requestCtx.Err() != nil {
		return Output{}, requestCtx.Err()
	}
	output, publicErr := h.renderPublic(requestCtx, fqns)
	if publicErr != nil {
		return Output{}, fmt.Errorf("public Android CLI fallback (persistent session unavailable: %s): %w", reason, publicErr)
	}
	output.Warnings = append(output.Warnings, "Using public Android CLI: "+reason)
	output.Elapsed = time.Since(started)
	return output, nil
}

func (h *Host) renderPublic(ctx context.Context, fqns []string) (Output, error) {
	started := time.Now()
	before, err := Fingerprint(h.root)
	if err != nil {
		return Output{}, err
	}
	output, err := h.public(ctx, fqns)
	if err != nil {
		return Output{}, err
	}
	after, err := Fingerprint(h.root)
	if err != nil {
		return Output{}, err
	}
	if before != after {
		return Output{}, ErrInputsChanged
	}
	output.Fingerprint = after
	output.Backend = CLI
	output.Elapsed = time.Since(started)
	return output, nil
}

func (h *Host) Close() {
	h.cancel()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.primary.Close()
}
