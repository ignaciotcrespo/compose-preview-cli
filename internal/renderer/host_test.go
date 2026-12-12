package renderer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type hostPrimary struct {
	calls, closes int
	render        func(context.Context, []string) (Output, error)
}

func (p *hostPrimary) Render(ctx context.Context, fqns []string) (Output, error) {
	p.calls++
	return p.render(ctx, fqns)
}
func (p *hostPrimary) Close() { p.closes++ }

func hostUnderTest(t *testing.T, mode Mode, primary *hostPrimary, public func(context.Context, []string) (Output, error)) *Host {
	t.Helper()
	h := NewHost(t.TempDir(), "@debug", mode)
	h.primary.Close()
	h.primary = primary
	h.public = public
	t.Cleanup(h.Close)
	return h
}
func unexpectedPublic(t *testing.T) func(context.Context, []string) (Output, error) {
	t.Helper()
	return func(context.Context, []string) (Output, error) {
		t.Error("unexpected public CLI build")
		return Output{}, errors.New("unexpected build")
	}
}
func TestHostAutoReusesCompatibleSession(t *testing.T) {
	primary := &hostPrimary{render: func(context.Context, []string) (Output, error) {
		return Output{Images: []Image{{PNG: []byte("fresh session")}}, Fingerprint: "fresh"}, nil
	}}
	h := hostUnderTest(t, Auto, primary, unexpectedPublic(t))
	for range 2 {
		out, err := h.Render(context.Background(), []string{testFQN})
		if err != nil || out.Backend != Persistent || out.Fingerprint != "fresh" || string(out.Images[0].PNG) != "fresh session" {
			t.Fatalf("wrong result: %+v %v", out, err)
		}
	}
	if primary.calls != 2 || primary.closes != 0 || h.Status().Backend != Persistent {
		t.Fatal("compatible session was not retained")
	}
}
func TestHostAutoFallsBackOnceAndDiscardsFailedSessionImages(t *testing.T) {
	primary := &hostPrimary{render: func(context.Context, []string) (Output, error) {
		return Output{Images: []Image{{PNG: []byte("obsolete")}}}, fmt.Errorf("%w: unsupported CLI", ErrSessionUnavailable)
	}}
	calls := 0
	h := hostUnderTest(t, Auto, primary, func(context.Context, []string) (Output, error) {
		calls++
		if primary.closes != 1 {
			t.Fatal("private worker was not released before fallback")
		}
		return Output{Images: []Image{{PNG: []byte("fresh public")}}}, nil
	})
	for i := range 2 {
		out, err := h.Render(context.Background(), []string{testFQN})
		if err != nil || out.Backend != CLI || out.Fingerprint == "" || string(out.Images[0].PNG) != "fresh public" {
			t.Fatalf("wrong fallback result: %+v %v", out, err)
		}
		if (len(out.Warnings) > 0) != (i == 0) {
			t.Fatal("fallback reason should be reported once")
		}
	}
	if primary.calls != 1 || calls != 2 || !strings.Contains(h.Status().FallbackReason, "unsupported CLI") {
		t.Fatal("unsupported setup was probed again or reason lost")
	}
}
func TestHostPreservesBuildFreshnessAndCancellationErrors(t *testing.T) {
	for _, cause := range []error{errors.New("unresolved Kotlin reference"), ErrInputsChanged, context.Canceled, context.DeadlineExceeded} {
		t.Run(cause.Error(), func(t *testing.T) {
			primary := &hostPrimary{render: func(context.Context, []string) (Output, error) { return Output{}, cause }}
			h := hostUnderTest(t, Auto, primary, unexpectedPublic(t))
			out, err := h.Render(context.Background(), []string{testFQN})
			if !errors.Is(err, cause) || len(out.Images) != 0 || primary.closes != 0 {
				t.Fatalf("failure triggered fallback: %+v %v", out, err)
			}
		})
	}
}
func TestHostExplicitModes(t *testing.T) {
	primary := &hostPrimary{render: func(context.Context, []string) (Output, error) { return Output{}, ErrSessionUnavailable }}
	h := hostUnderTest(t, Persistent, primary, unexpectedPublic(t))
	if _, err := h.Render(context.Background(), []string{testFQN}); !errors.Is(err, ErrSessionUnavailable) {
		t.Fatal("required session silently fell back")
	}
	primary = &hostPrimary{render: unexpectedPublic(t)}
	h = hostUnderTest(t, CLI, primary, func(context.Context, []string) (Output, error) { return Output{}, nil })
	if out, err := h.Render(context.Background(), []string{testFQN}); err != nil || out.Backend != CLI || primary.calls != 0 {
		t.Fatal("explicit CLI attempted a session")
	}
}
func TestHostFallbackFailureReturnsNoImagesAndKeepsDiagnostics(t *testing.T) {
	cause := errors.New("Gradle compilation failed")
	primary := &hostPrimary{render: func(context.Context, []string) (Output, error) {
		return Output{}, fmt.Errorf("%w: wrapper version", ErrSessionUnavailable)
	}}
	h := hostUnderTest(t, Auto, primary, func(context.Context, []string) (Output, error) {
		return Output{Images: []Image{{PNG: []byte("bad")}}}, cause
	})
	out, err := h.Render(context.Background(), []string{testFQN})
	if !errors.Is(err, cause) || len(out.Images) != 0 || !strings.Contains(err.Error(), "wrapper version") {
		t.Fatalf("missing fallback diagnostics: %+v %v", out, err)
	}
}
func TestHostPublicRenderRejectsConcurrentSourceEdit(t *testing.T) {
	primary := &hostPrimary{}
	var source string
	h := hostUnderTest(t, CLI, primary, func(context.Context, []string) (Output, error) {
		if err := os.WriteFile(source, []byte("new source"), 0600); err != nil {
			return Output{}, err
		}
		return Output{Images: []Image{{PNG: []byte("obsolete")}}}, nil
	})
	source = filepath.Join(h.root, "Preview.kt")
	if err := os.WriteFile(source, []byte("old source"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := h.Render(context.Background(), []string{testFQN})
	if !errors.Is(err, ErrInputsChanged) || len(out.Images) != 0 {
		t.Fatal("public fallback accepted an obsolete generation")
	}
}
func TestHostCloseCancelsRenderWithoutFallingBack(t *testing.T) {
	started := make(chan struct{})
	primary := &hostPrimary{render: func(ctx context.Context, _ []string) (Output, error) {
		close(started)
		<-ctx.Done()
		return Output{}, ErrSessionUnavailable
	}}
	h := hostUnderTest(t, Auto, primary, unexpectedPublic(t))
	result := make(chan error, 1)
	go func() { _, err := h.Render(context.Background(), []string{testFQN}); result <- err }()
	<-started
	done := make(chan struct{})
	go func() { h.Close(); close(done) }()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("wrong cancellation: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("render did not cancel")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("close deadlocked")
	}
	if _, err := h.Render(context.Background(), []string{testFQN}); !errors.Is(err, context.Canceled) {
		t.Fatal("closed frontend rendered")
	}
}
