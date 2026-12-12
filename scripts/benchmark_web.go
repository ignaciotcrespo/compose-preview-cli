//go:build ignore

// Measure real WebSocket TUI control, SSE notification and HTTP PNG delivery.
// Run explicitly: go run scripts/benchmark_web.go -help
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image/png"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/ignaciotcrespo/compose-preview-cli/internal/server"
)

type state struct {
	FQN           string `json:"fqn"`
	Timestamp     int64  `json:"timestamp"`
	HasScreenshot bool   `json:"hasScreenshot"`
	Error         string `json:"error"`
}

type sample struct {
	Sample    int     `json:"sample"`
	ElapsedMs float64 `json:"elapsedMs"`
	SHA256    string  `json:"pngSha256"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() (err error) {
	binary := flag.String("binary", "", "prebuilt compose-preview binary")
	project := flag.String("project", "", "Gradle workspace")
	source := flag.String("source", "", "LoginComponentsPreview.kt (temporarily edited and restored)")
	output := flag.String("output", "", "result JSON")
	count := flag.Int("samples", 5, "source edits")
	mode := flag.String("renderer", "auto", "auto, cli, or session")
	flag.Parse()
	if *binary == "" || *project == "" || *source == "" || *output == "" || *count < 1 {
		return errors.New("binary, project, source, output and positive samples are required")
	}
	original, err := os.ReadFile(*source)
	if err != nil {
		return err
	}
	needle := []byte("label = \"Password\"")
	if !bytes.Contains(original, needle) {
		return errors.New("expected preview label absent")
	}
	work, err := os.MkdirTemp("", "compose-preview-web-benchmark-")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(work, "source.original"), original, 0600); err != nil {
		return err
	}
	log, err := os.Create(filepath.Join(work, "terminal.log"))
	if err != nil {
		return err
	}
	defer log.Close()
	expected := original
	rows := []sample{}
	result := map[string]any{"project": *project, "binary": *binary, "renderer": *mode, "artifacts": work, "endpoint": "source save to SSE notification plus fetched validated PNG; browser paint excluded", "complete": false}
	srv := server.New(0, *binary, *project, server.Options{SharedDir: filepath.Join(work, "viewer"), Args: []string{"--target", "@debug", "--renderer", *mode}, PollInterval: 50 * time.Millisecond})
	defer func() {
		if current, e := os.ReadFile(*source); e == nil && bytes.Equal(current, expected) {
			e = os.WriteFile(*source, original, 0600)
			result["sourceRestored"] = e == nil
			if e != nil && err == nil {
				err = e
			}
		} else {
			result["sourceRestored"] = false
			if err == nil {
				err = errors.New("concurrent source change; original backup retained")
			}
		}
		srv.Stop()
		result["samples"] = rows
		if len(rows) > 0 {
			values := make([]float64, len(rows))
			for i, row := range rows {
				values[i] = row.ElapsedMs
			}
			sort.Float64s(values)
			median := values[len(values)/2]
			if len(values)%2 == 0 {
				median = (values[len(values)/2-1] + median) / 2
			}
			result["summary"] = map[string]any{"edit": map[string]any{"samples": len(values), "medianMs": median, "p95Ms": values[int(math.Ceil(.95*float64(len(values))))-1]}}
		}
		if err != nil {
			result["failure"] = err.Error()
		}
		data, _ := json.MarshalIndent(result, "", "  ")
		if e := os.WriteFile(*output, append(data, '\n'), 0600); e != nil && err == nil {
			err = e
		}
	}()
	if _, err = srv.Start(); err != nil {
		return err
	}
	ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(srv.URL(), "http:", "ws:", 1)+"/ws", nil)
	if err != nil {
		return err
	}
	defer ws.Close()
	ready := make(chan struct{})
	failures := make(chan error, 2)
	go func() {
		var once sync.Once
		var transcript bytes.Buffer
		for {
			_, data, e := ws.ReadMessage()
			if e != nil {
				failures <- e
				return
			}
			log.Write(data)
			transcript.Write(data)
			if bytes.Contains(transcript.Bytes(), []byte("host")) {
				once.Do(func() { close(ready) })
			}
		}
	}()
	select {
	case <-ready:
	case err = <-failures:
		return err
	case <-time.After(120 * time.Second):
		return errors.New("TUI startup timeout")
	}
	client := &http.Client{Timeout: 120 * time.Second}
	events, err := client.Get(srv.URL() + "/events")
	if err != nil {
		return err
	}
	defer events.Body.Close()
	states := make(chan state, 64)
	go func() {
		scanner := bufio.NewScanner(events.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "data: ") {
				var value state
				if e := json.Unmarshal([]byte(line[6:]), &value); e != nil {
					failures <- e
					return
				}
				states <- value
			}
		}
		if e := scanner.Err(); e != nil {
			failures <- e
		} else {
			failures <- io.EOF
		}
	}()
	wait := func(predicate func(state) bool) (state, error) {
		timer := time.NewTimer(120 * time.Second)
		defer timer.Stop()
		for {
			select {
			case current := <-states:
				if current.Error != "" {
					return state{}, errors.New(current.Error)
				}
				if predicate(current) {
					return current, nil
				}
			case e := <-failures:
				return state{}, e
			case <-timer.C:
				return state{}, errors.New("SSE state timeout")
			}
		}
	}
	send := func(value string) error { return ws.WriteMessage(websocket.TextMessage, []byte(value)) }
	if err = send("/"); err != nil {
		return err
	}
	time.Sleep(50 * time.Millisecond)
	if err = send("PasswordTextFieldEmptyDarkPreview"); err != nil {
		return err
	}
	time.Sleep(50 * time.Millisecond)
	if err = send("\r"); err != nil {
		return err
	}
	if _, err = wait(func(s state) bool { return strings.HasSuffix(s.FQN, ".PasswordTextFieldEmptyDarkPreview") }); err != nil {
		return err
	}
	if err = send("\r"); err != nil {
		return err
	}
	previous, err := wait(func(s state) bool { return s.HasScreenshot })
	if err != nil {
		return err
	}
	fetch := func() (string, error) {
		response, e := client.Get(srv.URL() + "/screenshot")
		if e != nil {
			return "", e
		}
		defer response.Body.Close()
		data, e := io.ReadAll(response.Body)
		if e != nil {
			return "", e
		}
		if response.StatusCode != 200 {
			return "", fmt.Errorf("PNG HTTP %d", response.StatusCode)
		}
		if _, e = png.DecodeConfig(bytes.NewReader(data)); e != nil {
			return "", e
		}
		return fmt.Sprintf("%x", sha256.Sum256(data)), nil
	}
	previousHash, err := fetch()
	if err != nil {
		return err
	}
	for i := 1; i <= *count; i++ {
		current, e := os.ReadFile(*source)
		if e != nil {
			return e
		}
		if !bytes.Equal(current, expected) {
			return errors.New("concurrent source edit")
		}
		start := time.Now()
		expected = bytes.Replace(original, needle, []byte(fmt.Sprintf("label = \"Web Bench %03d\"", i)), 1)
		if err = os.WriteFile(*source, expected, 0600); err != nil {
			return err
		}
		currentState, e := wait(func(s state) bool { return s.HasScreenshot && s.Timestamp != previous.Timestamp })
		if e != nil {
			return e
		}
		currentHash, e := fetch()
		if e != nil {
			return e
		}
		if currentHash == previousHash {
			return errors.New("source edit returned stale pixels")
		}
		row := sample{Sample: i, ElapsedMs: float64(time.Since(start)) / float64(time.Millisecond), SHA256: currentHash}
		rows = append(rows, row)
		data, _ := json.Marshal(row)
		fmt.Println(string(data))
		previous = currentState
		previousHash = currentHash
	}
	result["complete"] = true
	return nil
}
