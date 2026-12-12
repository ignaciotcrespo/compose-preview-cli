package renderer

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// This adapter uses an internal Android CLI embedding API. Pin the
// exact inspected artifact instead of accidentally running against a new ABI.
const sessionCLIVersion = "1.1.16717390"

const SessionBackend = "android-session-" + sessionCLIVersion
const sessionJarSHA = "90d8fa176378d4dd75a4b1689c9289cc014534f3ed6f6780381eb094078b6872"

//go:embed session/PreviewSession.java
var sessionJava []byte

var ErrInputsChanged = errors.New("project changed during rendering; retrying")
var ErrSessionUnavailable = errors.New("persistent session unavailable")

type sessionReply struct {
	data json.RawMessage
	err  error
}
type sessionLog struct {
	mu   sync.Mutex
	data []byte
}

func (l *sessionLog) Write(data []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := len(data)
	l.data = append(l.data, data...)
	if len(l.data) > 65536 {
		l.data = append([]byte(nil), l.data[len(l.data)-65536:]...)
	}
	return n, nil
}
func (l *sessionLog) String() string { l.mu.Lock(); defer l.mu.Unlock(); return string(l.data) }

type sessionRuntime struct {
	jar, packs, gradle, java, javac, task string
	wrapper                               []byte
}

// Session owns one JVM helper, one Tooling API connection and a private renderer
// daemon. Every request still runs the real build graph and reloads its manifest.
type Session struct {
	lastInputs   map[string]sessionInput
	mu           sync.Mutex
	root, target string
	ctx          context.Context
	cancel       context.CancelFunc
	command      *exec.Cmd
	input        io.WriteCloser
	replies      chan sessionReply
	done         chan struct{}
	work         string
	runtime      sessionRuntime
	log          sessionLog
	sequence     uint64
}

func NewSession(root, target string) *Session {
	ctx, cancel := context.WithCancel(context.Background())
	return &Session{root: root, target: target, ctx: ctx, cancel: cancel}
}

func sessionTask(target string) (string, error) {
	parts := strings.Split(target, "@")
	if len(parts) != 2 || !regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`).MatchString(parts[1]) {
		return "", fmt.Errorf("experimental session requires a Gradle module@variant target, e.g. @debug or :app@freeDebug")
	}
	module := parts[0]
	if module == "" {
		module = ":"
	}
	if !regexp.MustCompile(`^:(?:[A-Za-z0-9_.-]+:)*[A-Za-z0-9_.-]*$`).MatchString(module) {
		return "", fmt.Errorf("unsupported session module %q", module)
	}
	variant := parts[1]
	return strings.TrimSuffix(module, ":") + ":generate" + strings.ToUpper(variant[:1]) + variant[1:] + "ComposePreviewRunfiles", nil
}

func discoverSessionRuntime(ctx context.Context, root, target string) (sessionRuntime, error) {
	var config sessionRuntime
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		return config, fmt.Errorf("session runtime is currently validated only on macOS arm64")
	}
	task, err := sessionTask(target)
	if err != nil {
		return config, err
	}
	config.task = task
	version, err := exec.CommandContext(ctx, "android", "--version").Output()
	if err != nil {
		return config, fmt.Errorf("inspect Android CLI version: %w", err)
	}
	fields := strings.Fields(string(version))
	if len(fields) == 0 || fields[0] != sessionCLIVersion {
		return config, fmt.Errorf("session supports Android CLI %s only; installed version is %q", sessionCLIVersion, strings.TrimSpace(string(version)))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return config, err
	}
	androidHome := os.Getenv("ANDROID_USER_HOME")
	if androidHome == "" {
		androidHome = filepath.Join(home, ".android")
	}
	jars, _ := filepath.Glob(filepath.Join(androidHome, "cli", "bundles", "*", "main.jar"))
	for _, jar := range jars {
		f, err := os.Open(jar)
		if err != nil {
			continue
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err == nil && fmt.Sprintf("%x", h.Sum(nil)) == sessionJarSHA {
			config.jar = jar
			break
		}
	}
	if config.jar == "" {
		return config, fmt.Errorf("the pinned Android CLI JVM bundle was not found; session adapter refuses an unknown ABI")
	}
	config.packs = filepath.Join(androidHome, "cli", "packs", sessionCLIVersion)
	for _, path := range []string{filepath.Join(config.packs, "preview", "renderer"), filepath.Join(config.packs, "gradle", "plugin", "compose-preview-init.gradle")} {
		if _, err := os.Stat(path); err != nil {
			return config, fmt.Errorf("missing session dependency %s; run a normal android preview render once to install the official packs", path)
		}
	}
	config.wrapper, err = os.ReadFile(filepath.Join(root, "gradle", "wrapper", "gradle-wrapper.properties"))
	if err != nil {
		return config, fmt.Errorf("read Gradle wrapper: %w", err)
	}
	if !validSessionWrapper(config.wrapper) {
		return config, fmt.Errorf("session is pinned to Gradle 8.9; incompatible project wrapper")
	}
	gradleUserHome := os.Getenv("GRADLE_USER_HOME")
	if gradleUserHome == "" {
		gradleUserHome = filepath.Join(home, ".gradle")
	}
	for _, archive := range []string{"bin", "all"} {
		homes, _ := filepath.Glob(filepath.Join(gradleUserHome, "wrapper", "dists", "gradle-8.9-"+archive, "*", "gradle-8.9"))
		for _, path := range homes {
			if _, err := os.Stat(filepath.Join(path, "lib", "gradle-tooling-api-8.9.jar")); err == nil {
				config.gradle = path
				break
			}
		}
		if config.gradle != "" {
			break
		}
	}
	if config.gradle == "" {
		return config, fmt.Errorf("Gradle 8.9 distribution is not cached; run the project wrapper once before starting a session")
	}
	config.java, err = exec.LookPath("java")
	if err != nil {
		return config, err
	}
	config.javac, err = exec.LookPath("javac")
	if err != nil {
		return config, fmt.Errorf("experimental session requires a JDK with javac (17 or higher): %w", err)
	}
	return config, nil
}

func (s *Session) start(ctx context.Context) error {
	if s.command != nil {
		return nil
	}
	config, err := discoverSessionRuntime(ctx, s.root, s.target)
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "compose-preview-session-")
	if err != nil {
		return err
	}
	s.work = work
	s.runtime = config
	launched := false
	defer func() {
		if !launched {
			_ = os.RemoveAll(work)
			s.work = ""
		}
	}()
	source := filepath.Join(work, "PreviewSession.java")
	classes := filepath.Join(work, "classes")
	if err = os.WriteFile(source, sessionJava, 0600); err != nil {
		return err
	}
	compile := exec.CommandContext(ctx, config.javac, "--release", "17", "-cp", config.jar+string(os.PathListSeparator)+filepath.Join(config.gradle, "lib", "gradle-tooling-api-8.9.jar"), "-d", classes, source)
	if data, err := compile.CombinedOutput(); err != nil {
		return fmt.Errorf("compile experimental session helper: %w\n%s", err, data)
	}
	classpath := strings.Join([]string{classes, config.jar, filepath.Join(config.gradle, "lib", "*")}, string(os.PathListSeparator))
	command := exec.CommandContext(s.ctx, config.java, "-cp", classpath, "PreviewSession", s.root, config.packs, config.gradle, work, config.task)
	command.Dir = s.root
	command.Stderr = &s.log
	// Let the helper cancel its build and stop its own renderer on shutdown.
	command.Cancel = func() error { return command.Process.Signal(syscall.SIGTERM) }
	command.WaitDelay = 5 * time.Second
	input, err := command.StdinPipe()
	if err != nil {
		return err
	}
	output, err := command.StdoutPipe()
	if err != nil {
		input.Close()
		return err
	}
	if err = command.Start(); err != nil {
		input.Close()
		return err
	}
	launched = true
	s.command = command
	s.input = input
	s.replies = make(chan sessionReply, 1)
	s.done = make(chan struct{})
	go func() { defer close(s.done); _ = command.Wait() }()
	go func() {
		decoder := json.NewDecoder(bufio.NewReader(output))
		for {
			var data json.RawMessage
			err := decoder.Decode(&data)
			select {
			case s.replies <- sessionReply{data: data, err: err}:
			case <-s.ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	reply, err := s.receive(ctx)
	if err != nil {
		return err
	}
	var hello struct {
		Ready bool `json:"ready"`
	}
	if json.Unmarshal(reply, &hello) != nil || !hello.Ready {
		s.cancel()
		return fmt.Errorf("invalid session startup response")
	}
	return nil
}
func (s *Session) receive(ctx context.Context) (json.RawMessage, error) {
	select {
	case reply := <-s.replies:
		if reply.err != nil {
			return nil, fmt.Errorf("%w: worker exited: %w\n%s", ErrSessionUnavailable, reply.err, s.log.String())
		}
		return reply.data, nil
	case <-ctx.Done():
		s.cancel()
		return nil, ctx.Err()
	case <-s.ctx.Done():
		return nil, context.Canceled
	}
}

func (s *Session) Render(ctx context.Context, fqns []string) (Output, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return Output{}, fmt.Errorf("persistent session is closed; restart it: %w", s.ctx.Err())
	}
	requestCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.ctx, cancel)
	defer cancel()
	defer stop()
	seen := map[string]bool{}
	var selected []string
	for _, fqn := range fqns {
		if fqn != "" && !seen[fqn] {
			seen[fqn] = true
			selected = append(selected, fqn)
		}
	}
	if len(selected) == 0 {
		return Output{}, fmt.Errorf("no preview selected")
	}
	started := time.Now()
	if err := s.start(requestCtx); err != nil {
		if requestCtx.Err() != nil {
			return Output{}, requestCtx.Err()
		}
		if errors.Is(err, ErrSessionUnavailable) {
			return Output{}, err
		}
		return Output{}, fmt.Errorf("%w: %w", ErrSessionUnavailable, err)
	}
	wrapper, err := os.ReadFile(filepath.Join(s.root, "gradle", "wrapper", "gradle-wrapper.properties"))
	if err != nil || !bytes.Equal(wrapper, s.runtime.wrapper) {
		return Output{}, fmt.Errorf("%w: Gradle wrapper changed during this session", ErrSessionUnavailable)
	}
	before, err := Fingerprint(s.root)
	if err != nil {
		return Output{}, err
	}

	inputs, err := snapshotSessionInputs(s.root)
	if err != nil {
		return Output{}, err
	}
	changed, force := changedSessionInputs(s.lastInputs, inputs)

	dir, err := os.MkdirTemp(s.work, "render-")
	if err != nil {
		return Output{}, err
	}
	defer os.RemoveAll(dir)
	s.sequence++
	script, config, cleanup, err := prepareScreens(screenOptions(ctx))
	if err != nil {
		return Output{}, err
	}
	defer cleanup()
	request := struct {
		ID           uint64   `json:"requestId"`
		FQNs         []string `json:"fqns"`
		Output       string   `json:"output"`
		Changed      []string `json:"changedPaths"`
		Force        bool     `json:"forceRebuild"`
		ScreenScript string   `json:"screenScript,omitempty"`
		ScreenConfig string   `json:"screenConfig,omitempty"`
	}{s.sequence, selected, dir, changed, force, script, config}
	if err = json.NewEncoder(s.input).Encode(request); err != nil {
		s.cancel()
		return Output{}, fmt.Errorf("%w: send render: %w", ErrSessionUnavailable, err)
	}
	data, err := s.receive(requestCtx)
	if err != nil {
		return Output{}, err
	}
	var response struct {
		ID          uint64 `json:"requestId"`
		BuildLog    string `json:"buildLog"`
		RendererPID int    `json:"rendererPid"`
		Timings     struct {
			Build  float64 `json:"buildMs"`
			Render float64 `json:"renderMs"`
		} `json:"timings"`
	}
	if err = json.Unmarshal(data, &response); err != nil || response.ID != s.sequence {
		s.cancel()
		return Output{}, fmt.Errorf("%w: response does not match the requested generation", ErrSessionUnavailable)
	}
	s.lastInputs = inputs
	output, err := (Android{Root: s.root, Target: s.target}).decodeRender(data, response.BuildLog, nil, dir, seen, started)
	if err != nil {
		return Output{}, err
	}
	after, err := Fingerprint(s.root)
	if err != nil {
		return Output{}, err
	}
	if before != after {
		// The next generation will explicitly invalidate its newer input paths.
		return Output{}, ErrInputsChanged
	}
	afterInputs, err := snapshotSessionInputs(s.root)
	if err != nil {
		return Output{}, err
	}
	if !maps.Equal(inputs, afterInputs) {
		// Detect saves/undo cycles even when the final bytes match the initial
		// bytes. The build may have consumed an intermediate generation.
		s.lastInputs = nil
		return Output{}, ErrInputsChanged
	}
	output.RendererPID = response.RendererPID
	if err := identifyScreens(&output, screenOptions(ctx)); err != nil {
		return Output{}, err
	}
	output.Fingerprint = after
	output.Elapsed = time.Since(started)
	output.BuildElapsed = time.Duration(response.Timings.Build * float64(time.Millisecond))
	output.RenderElapsed = time.Duration(response.Timings.Render * float64(time.Millisecond))
	return output, nil
}

func (s *Session) Close() {
	s.cancel()
	s.mu.Lock()
	done, work := s.done, s.work
	s.mu.Unlock()
	if done != nil {
		<-done
	}
	if work != "" {
		_ = os.RemoveAll(work)
	}
}

type sessionInput struct {
	Digest                  [32]byte
	Size, Modified, Changed int64
}

func snapshotSessionInputs(root string) (map[string]sessionInput, error) {
	inputs := make(map[string]sessionInput)
	buffer := make([]byte, 32*1024)
	err := walkProjectInputs(root, func(path string, d fs.DirEntry) error {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		info, err := f.Stat()
		if err != nil {
			f.Close()
			return err
		}
		h := sha256.New()
		_, err = io.CopyBuffer(h, struct{ io.Reader }{f}, buffer)
		f.Close()
		if err != nil {
			return err
		}
		var sum [32]byte
		copy(sum[:], h.Sum(nil))
		inputs[path] = sessionInput{Digest: sum, Size: info.Size(), Modified: info.ModTime().UnixNano(), Changed: sessionChangeTime(info)}
		return nil
	})
	return inputs, err
}

// These snapshots never skip a build. They invalidate Gradle's VFS accurately
// and detect cases where its stat-keyed file hash can no longer be trusted.
func changedSessionInputs(previous, current map[string]sessionInput) ([]string, bool) {
	changed := make([]string, 0)
	force := previous == nil // The first generation cannot trust prior daemon state.
	for path, now := range current {
		old, exists := previous[path]
		if !exists || old != now {
			changed = append(changed, path)
		}
		if exists && old.Digest != now.Digest && old.Size == now.Size && old.Modified == now.Modified {
			force = true
		}
	}
	for path := range previous {
		if _, exists := current[path]; !exists {
			changed = append(changed, path)
		}
	}
	sort.Strings(changed)
	return changed, force
}

func validSessionWrapper(properties []byte) bool {
	match := regexp.MustCompile(`(?m)^\s*distributionUrl\s*=\s*([^\r\n]+)`).FindSubmatch(properties)
	if len(match) != 2 {
		return false
	}
	url := strings.TrimSpace(string(match[1]))
	return strings.HasSuffix(url, "/gradle-8.9-bin.zip") || strings.HasSuffix(url, "/gradle-8.9-all.zip")
}
