// Package server provides a localhost HTTP server that embeds the TUI
// in a browser via xterm.js + WebSocket, with a live preview image panel.
package server

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/creack/pty"
	"github.com/gorilla/websocket"
)

type Options struct {
	SharedDir    string
	Args         []string
	ViewerOnly   bool // attach to an existing TUI instead of spawning a second one
	PollInterval time.Duration
}

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

// Server serves the full app (TUI + preview) in a browser.
type Server struct {
	options     Options
	done        chan struct{}
	stopOnce    sync.Once
	process     *exec.Cmd
	processDone chan struct{}
	port        int
	goBinary    string
	projectDir  string
	ptmx        *os.File
	listener    net.Listener
	sseClients  map[chan string]bool
	mu          sync.Mutex
	lastJSON    string
}

// New creates a server.
func New(port int, goBinary, projectDir string, options ...Options) *Server {
	var opt Options
	if len(options) > 0 {
		opt = options[0]
	}
	if opt.SharedDir == "" {
		opt.SharedDir = filepath.Join(os.TempDir(), "compose-preview")
	}

	return &Server{
		options:    opt,
		done:       make(chan struct{}),
		port:       port,
		goBinary:   goBinary,
		projectDir: projectDir,
		sseClients: make(map[chan string]bool),
	}
}

// URL returns the server URL.
func (s *Server) URL() string {
	return fmt.Sprintf("http://localhost:%d", s.port)
}

// Start starts the HTTP server and PTY process. Returns the actual port.
func (s *Server) Start() (int, error) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/ws", s.handleWebSocket)
	mux.HandleFunc("/events", s.handleSSE)
	mux.HandleFunc("/screenshot", s.handleScreenshot)
	mux.HandleFunc("/images/", s.handleImage)

	listener, err := net.Listen("tcp", fmt.Sprintf("localhost:%d", s.port))
	if err != nil {
		listener, err = net.Listen("tcp", "localhost:0")
		if err != nil {
			return 0, err
		}
	}
	s.port = listener.Addr().(*net.TCPAddr).Port
	s.listener = listener

	go http.Serve(listener, mux)
	go s.watchState()

	return s.port, nil
}

// Stop lets the TUI release its owned build/render session before closing its
// terminal. A bounded fallback also handles children that ignore interruption.
func (s *Server) Stop() {
	s.stopOnce.Do(func() {
		close(s.done)
		s.mu.Lock()
		listener, terminal, process, exited := s.listener, s.ptmx, s.process, s.processDone
		s.mu.Unlock()
		if listener != nil {
			listener.Close()
		}
		if process != nil && process.Process != nil {
			_ = process.Process.Signal(os.Interrupt)
			timer := time.NewTimer(7 * time.Second)
			select {
			case <-exited:
			case <-timer.C:
				_ = process.Process.Kill()
			}
			timer.Stop()
		}
		if terminal != nil {
			terminal.Close()
		}
	})
}

// startPTY starts the Go TUI in a PTY. Called on first WebSocket connection.
func (s *Server) startPTY() (*os.File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.done:
		return nil, fmt.Errorf("server stopped")
	default:
	}
	if s.options.ViewerOnly {
		return nil, fmt.Errorf("viewer attached to existing TUI")
	}
	if s.ptmx != nil {
		return s.ptmx, nil
	}

	args := append([]string{s.projectDir}, s.options.Args...)
	cmd := exec.Command(s.goBinary, args...)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COMPOSE_PREVIEW_ELECTRON=1", "COMPOSE_PREVIEW_SHARED_DIR="+s.options.SharedDir)

	ptmx, err := pty.Start(cmd)
	if err != nil {
		return nil, err
	}
	pty.Setsize(ptmx, &pty.Winsize{Rows: 40, Cols: 120})
	s.ptmx = ptmx
	s.process = cmd
	exited := make(chan struct{})
	s.processDone = exited

	// Clean up when process exits
	go func() {
		cmd.Wait()
		close(exited)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.ptmx == ptmx {
			s.ptmx.Close()
			s.ptmx = nil
			s.process = nil
		}
	}()

	return ptmx, nil
}

func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	ptmx, err := s.startPTY()
	if err != nil {
		conn.WriteMessage(websocket.TextMessage, []byte(fmt.Sprintf("Error: %v\r\n", err)))
		return
	}

	// PTY → WebSocket
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := ptmx.Read(buf)
			if err != nil {
				conn.WriteMessage(websocket.CloseMessage, nil)
				return
			}
			conn.WriteMessage(websocket.BinaryMessage, buf[:n])
		}
	}()

	// WebSocket → PTY
	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}

		// Check for resize message: \x01{"cols":N,"rows":N}
		if len(msg) > 1 && msg[0] == 1 {
			var size struct {
				Cols uint16 `json:"cols"`
				Rows uint16 `json:"rows"`
			}
			if json.Unmarshal(msg[1:], &size) == nil && size.Cols > 0 && size.Rows > 0 {
				pty.Setsize(ptmx, &pty.Winsize{Rows: size.Rows, Cols: size.Cols})
				continue
			}
		}

		ptmx.Write(msg)
	}
}

// SSE for screenshot updates

func (s *Server) watchState() {
	stateFile := filepath.Join(s.options.SharedDir, "state.json")
	interval := s.options.PollInterval
	if interval <= 0 {
		interval = 200 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var lastMod time.Time
	for {
		select {
		case <-s.done:
			return
		case <-ticker.C:
		}
		info, err := os.Stat(stateFile)
		if err != nil {
			continue
		}
		if info.ModTime().After(lastMod) {
			lastMod = info.ModTime()
			data, _ := os.ReadFile(stateFile)
			s.notifySSE(string(data))
		}
	}
}

func (s *Server) notifySSE(jsonData string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastJSON = jsonData
	for ch := range s.sseClients {
		select {
		case ch <- jsonData:
		default:
		}
	}
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "SSE not supported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := make(chan string, 10)
	s.mu.Lock()
	s.sseClients[ch] = true
	last := s.lastJSON
	s.mu.Unlock()

	if last != "" {
		fmt.Fprintf(w, "data: %s\n\n", last)
		flusher.Flush()
	}

	defer func() {
		s.mu.Lock()
		delete(s.sseClients, ch)
		s.mu.Unlock()
	}()

	for {
		select {
		case msg := <-ch:
			fmt.Fprintf(w, "data: %s\n\n", msg)
			flusher.Flush()
		case <-s.done:
			return
		case <-r.Context().Done():
			return
		}
	}
}

func (s *Server) handleScreenshot(w http.ResponseWriter, r *http.Request) {
	data, err := os.ReadFile(filepath.Join(s.options.SharedDir, "current.png"))
	if err != nil {
		http.Error(w, "No screenshot", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(data)
}

var viewerImageName = regexp.MustCompile(`^[a-f0-9]{64}\.png$`)

func (s *Server) handleImage(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/images/")
	if !viewerImageName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeFile(w, r, filepath.Join(s.options.SharedDir, "images", name))
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html")
	w.Header().Set("Cache-Control", "no-store")
	html := indexHTML
	if s.options.ViewerOnly {
		html = strings.Replace(html, "<head>", "<head><style>#terminal-pane,#divider{display:none!important}#preview-pane{width:100%!important}</style>", 1)
		html = strings.Replace(html, "const viewerOnly = false;", "const viewerOnly = true;", 1)
	}
	io.WriteString(w, html)
}

//go:embed index.html
var indexHTML string
