package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ignaciotcrespo/compose-preview-cli/internal/renderer"
)

type sessionRenderer interface {
	Render(context.Context, []string) (renderer.Output, error)
}

type sessionRequest struct {
	ID     json.RawMessage `json:"id"`
	Op     string          `json:"op"`
	FQNs   []string        `json:"fqns"`
	Output string          `json:"output"`
}

type sessionImage struct {
	FQN       string `json:"methodFqn"`
	PreviewID string `json:"previewId"`
	Case      string `json:"case"`
	Path      string `json:"imagePath"`
	SHA256    string `json:"sha256"`
}

type sessionResponse struct {
	Backend     string             `json:"backend,omitempty"`
	ID          json.RawMessage    `json:"id,omitempty"`
	RendererPID int                `json:"rendererPid,omitempty"`
	Success     bool               `json:"success"`
	Error       string             `json:"error,omitempty"`
	Fingerprint string             `json:"fingerprint,omitempty"`
	Images      []sessionImage     `json:"images,omitempty"`
	Warnings    []string           `json:"warnings,omitempty"`
	Timings     map[string]float64 `json:"timings,omitempty"`
}

func runSessionStdio(root, target string, mode renderer.Mode) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = os.Stdin.Close() })
	defer stop()
	session := renderer.NewHost(root, target, mode)
	defer session.Close()
	return serveSession(ctx, session, os.Stdin, os.Stdout)
}

// A failed build emits no images and keeps the session available for the next
// corrected source generation. stdout is JSON only; no cached frame is returned.
func serveSession(ctx context.Context, session sessionRenderer, input io.Reader, output io.Writer) error {
	decoder, encoder := json.NewDecoder(input), json.NewEncoder(output)
	for {
		var request sessionRequest
		if err := decoder.Decode(&request); err != nil {
			if err == io.EOF || ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("decode session request: %w", err)
		}
		response := sessionResponse{ID: request.ID}
		if request.Op == "close" {
			response.Success = true
			return encoder.Encode(response)
		}
		if request.Op != "" && request.Op != "render" {
			response.Error = "unknown operation; use render or close"
		} else if request.Output == "" {
			response.Error = "output is required (PNG filename or directory)"
		} else if len(request.FQNs) == 0 {
			response.Error = "at least one fully qualified preview name is required"
		} else {
			result, err := session.Render(ctx, request.FQNs)
			if err != nil {
				response.Error = err.Error()
			} else {
				paths, err := saveImages(result, request.Output)
				if err != nil {
					response.Error = err.Error()
				} else {
					response.Success = true
					response.Backend = result.Backend.String()
					response.RendererPID = result.RendererPID
					response.Fingerprint = result.Fingerprint
					response.Warnings = result.Warnings
					response.Timings = map[string]float64{"totalMs": float64(result.Elapsed) / float64(time.Millisecond), "buildMs": float64(result.BuildElapsed) / float64(time.Millisecond), "renderMs": float64(result.RenderElapsed) / float64(time.Millisecond)}
					for i, image := range result.Images {
						response.Images = append(response.Images, sessionImage{FQN: image.MethodFQN, PreviewID: image.PreviewID, Case: image.Case, Path: paths[i], SHA256: fmt.Sprintf("%x", sha256.Sum256(image.PNG))})
					}
				}
			}
		}
		if err := encoder.Encode(response); err != nil {
			return err
		}
	}
}
