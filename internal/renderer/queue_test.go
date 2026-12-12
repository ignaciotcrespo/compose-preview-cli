package renderer

import (
	"context"
	"errors"
	"testing"
	"time"
)

func await(t *testing.T, future <-chan Result) Result {
	t.Helper()
	select {
	case result := <-future:
		return result
	case <-time.After(3 * time.Second):
		t.Fatal("render future did not resolve")
		return Result{}
	}
}
func TestQueueSerializesAndSupersedes(t *testing.T) {
	started := make(chan string, 4)
	release := make(chan struct{}, 4)
	q := NewQueue(func(ctx context.Context, fqns []string) (Output, error) {
		started <- fqns[0]
		select {
		case <-release:
			return Output{}, nil
		case <-ctx.Done():
			return Output{}, ctx.Err()
		}
	}, 0)
	defer q.Close()
	first := q.Submit(Request{FQNs: []string{"first"}})
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("first render did not start")
	}
	middle := q.Submit(Request{FQNs: []string{"middle"}})
	last := q.Submit(Request{FQNs: []string{"last"}})
	if !errors.Is(await(t, middle).Err, ErrSuperseded) {
		t.Fatal("pending request not superseded")
	}
	select {
	case name := <-started:
		t.Fatalf("overlapping render %s", name)
	default:
	}
	release <- struct{}{}
	if !errors.Is(await(t, first).Err, ErrSuperseded) {
		t.Fatal("obsolete in-flight result accepted")
	}
	select {
	case name := <-started:
		if name != "last" {
			t.Fatal(name)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("last render did not start")
	}
	release <- struct{}{}
	if err := await(t, last).Err; err != nil {
		t.Fatal(err)
	}
}
func TestQueueDebounceAndShutdown(t *testing.T) {
	calls := make(chan string, 10)
	q := NewQueue(func(ctx context.Context, fqns []string) (Output, error) { calls <- fqns[0]; return Output{}, nil }, 30*time.Millisecond)
	first := q.Submit(Request{FQNs: []string{"one"}})
	last := q.Submit(Request{FQNs: []string{"two"}})
	if !errors.Is(await(t, first).Err, ErrSuperseded) {
		t.Fatal("first request not coalesced")
	}
	if await(t, last).Err != nil {
		t.Fatal("last request failed")
	}
	if len(calls) != 1 || <-calls != "two" {
		t.Fatal("unexpected renders")
	}
	q.Close()
	if !errors.Is(await(t, q.Submit(Request{})).Err, context.Canceled) {
		t.Fatal("closed queue accepted request")
	}
}
func TestQueueInvalidateAndCancel(t *testing.T) {
	started := make(chan struct{})
	q := NewQueue(func(ctx context.Context, _ []string) (Output, error) {
		close(started)
		<-ctx.Done()
		return Output{}, ctx.Err()
	}, 0)
	active := q.Submit(Request{FQNs: []string{"active"}})
	<-started
	pending := q.Submit(Request{FQNs: []string{"pending"}})
	q.Invalidate()
	if !errors.Is(await(t, pending).Err, ErrSuperseded) {
		t.Fatal("pending result survived invalidation")
	}
	q.Close()
	if !errors.Is(await(t, active).Err, context.Canceled) {
		t.Fatal("active command not canceled on shutdown")
	}
}
