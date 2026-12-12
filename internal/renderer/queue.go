package renderer

import (
	"context"
	"errors"
	"sync"
	"time"
)

var ErrSuperseded = errors.New("render superseded by a newer request")

type Request struct {
	FQNs       []string
	Generation string
	Screens    *ScreenOptions
}
type Result struct {
	Request Request
	Output  Output
	Err     error
}
type job struct {
	request  Request
	result   chan Result
	sequence uint64
}

// Queue serializes compilation/rendering and coalesces pending requests. It
// deliberately does not terminate a shared renderer daemon or concurrent builds.
// Every submitted future resolves, including superseded requests and shutdown.
type Queue struct {
	mu       sync.Mutex
	pending  *job
	sequence uint64
	ctx      context.Context
	cancel   context.CancelFunc
	wake     chan struct{}
	done     chan struct{}
	debounce time.Duration
	render   func(context.Context, []string) (Output, error)
}

func NewQueue(render func(context.Context, []string) (Output, error), debounce time.Duration) *Queue {
	ctx, cancel := context.WithCancel(context.Background())
	q := &Queue{ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), done: make(chan struct{}), render: render, debounce: debounce}
	go q.run()
	return q
}

func (q *Queue) Submit(request Request) <-chan Result {
	q.mu.Lock()
	defer q.mu.Unlock()
	result := make(chan Result, 1)
	if q.ctx.Err() != nil {
		result <- Result{Request: request, Err: context.Canceled}
		return result
	}
	q.sequence++
	if q.pending != nil {
		q.pending.result <- Result{Request: q.pending.request, Err: ErrSuperseded}
	}
	request.FQNs = append([]string(nil), request.FQNs...)
	if request.Screens != nil {
		options := *request.Screens
		request.Screens = &options
	}
	q.pending = &job{request: request, result: result, sequence: q.sequence}
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return result
}

// Invalidate makes an in-flight result obsolete even when no render is queued.
func (q *Queue) Invalidate() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.sequence++
	if q.pending != nil {
		q.pending.result <- Result{Request: q.pending.request, Err: ErrSuperseded}
		q.pending = nil
	}
}

func (q *Queue) Close() { q.cancel(); <-q.done }

func (q *Queue) run() {
	defer close(q.done)
	defer q.Invalidate()
	for {
		select {
		case <-q.ctx.Done():
			return
		case <-q.wake:
		}
		// A quiet interval combines rapid requests into a single build.
		timer := time.NewTimer(q.debounce)
	quiet:
		for {
			select {
			case <-q.ctx.Done():
				timer.Stop()
				return
			case <-q.wake:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(q.debounce)
			case <-timer.C:
				break quiet
			}
		}
		q.mu.Lock()
		next := q.pending
		q.pending = nil
		q.mu.Unlock()
		if next == nil {
			continue
		}
		ctx := q.ctx
		if next.request.Screens != nil {
			ctx = context.WithValue(ctx, screenContextKey{}, next.request.Screens)
		}
		output, err := q.render(ctx, next.request.FQNs)
		q.mu.Lock()
		if q.ctx.Err() != nil {
			err = context.Canceled
		} else if next.sequence != q.sequence {
			err = ErrSuperseded
		}
		next.result <- Result{Request: next.request, Output: output, Err: err}
		q.mu.Unlock()
	}
}
