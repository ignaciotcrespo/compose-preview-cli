package imgrender

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

type GraphicsMode string

const (
	GraphicsAuto  GraphicsMode = ""
	GraphicsKitty GraphicsMode = "kitty"
	GraphicsITerm GraphicsMode = "iterm2"
	GraphicsText  GraphicsMode = "text"
	GraphicsNone  GraphicsMode = "none"
)

func ParseGraphics(s string) (GraphicsMode, error) {
	switch s {
	case "", "auto":
		return GraphicsAuto, nil
	case "kitty":
		return GraphicsKitty, nil
	case "iterm2":
		return GraphicsITerm, nil
	case "text":
		return GraphicsText, nil
	case "none":
		return GraphicsNone, nil
	}
	return "", fmt.Errorf("unknown graphics mode %q; use auto, kitty, iterm2, text, or none", s)
}
func (m GraphicsMode) String() string {
	if m == GraphicsAuto {
		return "auto"
	}
	return string(m)
}

type TerminalReply struct{ Sequence string }
type Frame struct {
	Active bool
	PNG    []byte
	Hash   [32]byte
	Layout Layout
}

// Display serializes text and graphics output. Native graphics never enter
// Lipgloss or Bubble Tea's text-diff buffer. The presenter owns only its image ID.
type Display struct {
	mu                                                                sync.Mutex
	out                                                               io.Writer
	mode, backend                                                     GraphicsMode
	tty, mux, tmux, legacy, legacyConfirmed, started, closed, probing bool
	geometry                                                          Geometry
	frame                                                             Frame
	dirty, ready, visible                                             bool
	painted                                                           Layout
	uploaded                                                          [32]byte
	hasUpload                                                         bool
	imageID                                                           uint32
	frameSerial                                                       uint64
	err                                                               error
}

func NewDisplay(out io.Writer, mode GraphicsMode) *Display {
	var seed [4]byte
	_, _ = rand.Read(seed[:])
	id := binary.LittleEndian.Uint32(seed[:])
	if id < 256 {
		id += 256
	}
	d := &Display{out: out, mode: mode, backend: GraphicsText, geometry: TerminalGeometry(out), tty: TerminalOutput(out), imageID: id, mux: os.Getenv("TMUX") != "" || strings.HasPrefix(os.Getenv("TERM"), "screen")}
	d.tmux = os.Getenv("TMUX") != ""
	name := os.Getenv("TERM_PROGRAM")
	d.legacy = name == "iTerm.app" || name == "WezTerm" || os.Getenv("LC_TERMINAL") == "iTerm2"
	if mode == GraphicsNone {
		d.backend = GraphicsNone
	}
	if d.tty && os.Getenv("COMPOSE_PREVIEW_ELECTRON") != "1" && mode != GraphicsAuto {
		d.backend = mode
	}
	if !d.tty {
		d.backend = GraphicsNone
	}
	return d
}
func (d *Display) Fd() uintptr {
	if f, ok := d.out.(interface{ Fd() uintptr }); ok {
		return f.Fd()
	}
	return ^uintptr(0)
}
func (d *Display) Read(p []byte) (int, error) { return 0, io.EOF }
func (d *Display) Name() string               { return "compose-preview display" }
func (d *Display) Backend() GraphicsMode      { d.mu.Lock(); defer d.mu.Unlock(); return d.backend }
func (d *Display) Geometry() Geometry         { d.mu.Lock(); defer d.mu.Unlock(); return d.geometry }
func (d *Display) Err() error                 { d.mu.Lock(); defer d.mu.Unlock(); return d.err }
func (d *Display) ObserveGeometry(g Geometry) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.geometry.Columns = g.Columns
	d.geometry.Rows = g.Rows
	if g.PixelsKnown() {
		d.geometry.CellWidth = g.CellWidth
		d.geometry.CellHeight = g.CellHeight
	}
}
func (d *Display) control(s string) string {
	if d.tmux {
		return "\x1bPtmux;" + strings.ReplaceAll(s, "\x1b", "\x1b\x1b") + "\x1b\\"
	}
	return s
}
func (d *Display) queryGeometry() string {
	return d.control("\x1b[16t") + d.control("\x1b]1337;ReportCellSize\x07")
}
func (d *Display) QueryGeometry() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.tty && !d.closed && d.native() {
		_, d.err = io.WriteString(d.out, d.queryGeometry())
	}
}

// Probe runs once, after the sole terminal input reader is active. Unknown or
// multiplexed automatic transports stay on text unless support is confirmed.
func (d *Display) Probe() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.started || d.closed {
		return
	}
	d.started = true
	if !d.tty || os.Getenv("COMPOSE_PREVIEW_ELECTRON") == "1" || d.mode == GraphicsText || d.mode == GraphicsNone {
		return
	}
	if d.mux && d.mode == GraphicsAuto {
		return
	}
	query := d.queryGeometry()
	if d.mode == GraphicsAuto {
		d.probing = true
		query += d.control(fmt.Sprintf("\x1b_Ga=q,i=%d,s=1,v=1,f=24,t=d;AAAA\x1b\\", d.imageID)) + "\x1b[c"
	}
	_, d.err = io.WriteString(d.out, query)
}

var cellReply = regexp.MustCompile(`^\x1b\[6;([0-9]+);([0-9]+)t$`)
var itermCellReply = regexp.MustCompile(`^\x1b\]1337;ReportCellSize=([0-9.]+);([0-9.]+)(?:;([0-9.]+))?(?:\x07|\x1b\\)$`)

func (d *Display) AcceptReply(reply TerminalReply) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := reply.Sequence
	if !d.started || !d.tty || d.closed {
		return
	}
	if m := cellReply.FindStringSubmatch(s); m != nil {
		h, _ := strconv.Atoi(m[1])
		w, _ := strconv.Atoi(m[2])
		if w > 0 && w < 1024 && h > 0 && h < 2048 {
			d.geometry.CellWidth = w
			d.geometry.CellHeight = h
		}
	}
	if m := itermCellReply.FindStringSubmatch(s); m != nil {
		h, _ := strconv.ParseFloat(m[1], 64)
		w, _ := strconv.ParseFloat(m[2], 64)
		scale := 1.
		if m[3] != "" {
			scale, _ = strconv.ParseFloat(m[3], 64)
		}
		if w*scale >= 1 && w*scale < 1024 && h*scale >= 1 && h*scale < 2048 {
			d.geometry.CellWidth = int(w * scale)
			d.geometry.CellHeight = int(h * scale)
			if d.probing && d.mode == GraphicsAuto && d.legacy && !d.mux && d.backend != GraphicsKitty {
				d.legacyConfirmed = true
			}
		}
	}
	if d.probing && d.mode == GraphicsAuto && strings.HasPrefix(s, "\x1b_G") {
		parts := strings.SplitN(strings.TrimSuffix(strings.TrimPrefix(s, "\x1b_G"), "\x1b\\"), ";", 2)
		if len(parts) == 2 && parts[1] == "OK" {
			for _, field := range strings.Split(parts[0], ",") {
				if field == fmt.Sprintf("i=%d", d.imageID) {
					d.backend = GraphicsKitty
				}
			}
		}
	}
}
func (d *Display) SetFrame(f Frame) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	old := d.frame
	changed := old.Active != f.Active || old.Hash != f.Hash || old.Layout != f.Layout || (len(old.PNG) == 0) != (len(f.PNG) == 0)
	if changed {
		d.frameSerial++
		d.ready = false
	}
	d.frame = f
	d.dirty = d.dirty || changed
	return changed
}

// FrameMarker travels through the text renderer but is removed by Write before
// reaching the terminal. It pairs a graphics placement with its text layout,
// even when an older text frame is flushed concurrently with Model.Update.
func (d *Display) FrameMarker() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.native() {
		return ""
	}
	return fmt.Sprintf("\x1b]777;compose-preview-frame=%d\x07", d.frameSerial)
}

var frameMarker = regexp.MustCompile(`\x1b\]777;compose-preview-frame=([0-9]+)\x07`)

func (d *Display) native() bool { return d.backend == GraphicsKitty || d.backend == GraphicsITerm }
func (d *Display) deleteImage() string {
	if d.hasUpload {
		d.hasUpload = false
		return d.control(fmt.Sprintf("\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", d.imageID))
	}
	return ""
}
func (d *Display) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	inputLength := len(p)
	if markers := frameMarker.FindAllSubmatch(p, -1); len(markers) > 0 {
		serial, _ := strconv.ParseUint(string(markers[len(markers)-1][1]), 10, 64)
		d.ready = serial == d.frameSerial
		p = frameMarker.ReplaceAll(p, nil)
	}
	// Terminal shutdown must never repaint an image onto the restored main screen.
	exiting := bytes.Contains(p, []byte("\x1b[?1049l"))
	// Erase a moved inline image before repainting text. Its old rectangle can
	// contain neighboring panes after a fullscreen/pane transition or resize.
	if d.visible && d.backend == GraphicsITerm && d.painted != d.frame.Layout {
		if err := d.clear(); err != nil {
			return 0, err
		}
	}
	if exiting || !d.frame.Active || len(d.frame.PNG) == 0 {
		if err := d.clear(); err != nil {
			return 0, err
		}
		if exiting {
			d.frame = Frame{}
		}
	}
	n, err := d.out.Write(p)
	if err != nil {
		return n, err
	}
	// A terminal clear can evict image data as well as placements.
	if bytes.Contains(p, []byte("\x1b[2J")) {
		d.hasUpload = false
		d.dirty = true
	}
	if d.closed || !d.frame.Active || len(d.frame.PNG) == 0 || !d.native() || !d.ready {
		return inputLength, nil
	}
	if d.backend == GraphicsKitty {
		err = d.drawKitty()
	} else {
		err = d.drawITerm()
	}
	if err != nil {
		d.err = err
		return n, err
	}
	d.dirty = false
	d.visible = true
	d.painted = d.frame.Layout
	return inputLength, nil
}
func (d *Display) drawKitty() error {
	var b strings.Builder
	b.WriteString("\x1b7")
	if !d.hasUpload || d.uploaded != d.frame.Hash {
		b.WriteString(d.deleteImage())
		b.WriteString(kittyChunks(d.frame.PNG, fmt.Sprintf("a=t,f=100,t=d,i=%d,q=2", d.imageID), d.control))
		d.uploaded = d.frame.Hash
		d.hasUpload = true
	}
	l := d.frame.Layout
	b.WriteString(fmt.Sprintf("\x1b[%d;%dH", l.Row+1, l.Column+1))
	area := ""
	if l.Scale != 1 {
		area = fmt.Sprintf(",c=%d,r=%d", l.Columns, l.Rows)
	}
	b.WriteString(d.control(fmt.Sprintf("\x1b_Ga=p,i=%d,p=1,q=2,C=1,x=%d,y=%d,w=%d,h=%d%s\x1b\\", d.imageID, l.Source.Min.X, l.Source.Min.Y, l.Source.Dx(), l.Source.Dy(), area)))
	b.WriteString("\x1b8")
	_, err := io.WriteString(d.out, b.String())
	return err
}
func kittyChunks(data []byte, params string, wrap func(string) string) string {
	encoded := base64.StdEncoding.EncodeToString(data)
	var b strings.Builder
	for i := 0; i < len(encoded); i += 4096 {
		end := min(len(encoded), i+4096)
		more := 0
		if end < len(encoded) {
			more = 1
		}
		header := ""
		if i == 0 {
			header = params + ","
		}
		b.WriteString(wrap(fmt.Sprintf("\x1b_G%sm=%d;%s\x1b\\", header, more, encoded[i:end])))
	}
	return b.String()
}
func cropPNG(data []byte, rect image.Rectangle) ([]byte, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if rect == image.Rect(0, 0, cfg.Width, cfg.Height) {
		return data, nil
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	rect = rect.Intersect(img.Bounds())
	if rect.Empty() {
		return nil, fmt.Errorf("empty image viewport")
	}
	dst := image.NewNRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	draw.Draw(dst, dst.Bounds(), img, rect.Min, draw.Src)
	var b bytes.Buffer
	err = png.Encode(&b, dst)
	return b.Bytes(), err
}
func (d *Display) drawITerm() error {
	if d.visible {
		if _, err := io.WriteString(d.out, d.eraseCanvas()); err != nil {
			return err
		}
	}
	l := d.frame.Layout
	data, err := cropPNG(d.frame.PNG, l.Source)
	if err != nil {
		return err
	}
	width, height := fmt.Sprintf("%dpx", l.PixelWidth), fmt.Sprintf("%dpx", l.PixelHeight)
	if l.PixelWidth == 0 {
		width, height = strconv.Itoa(l.Columns), strconv.Itoa(l.Rows)
	}
	seq := fmt.Sprintf("\x1b]1337;File=inline=1;width=%s;height=%s;preserveAspectRatio=1:%s\x07", width, height, base64.StdEncoding.EncodeToString(data))
	_, err = io.WriteString(d.out, "\x1b7"+fmt.Sprintf("\x1b[%d;%dH", l.Row+1, l.Column+1)+d.control(seq)+"\x1b8")
	return err
}
func (d *Display) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil
	}
	d.closed = true
	err := d.clear()
	d.frame = Frame{}
	return err
}
func FrameHash(data []byte) [32]byte { return sha256.Sum256(data) }
func Thumbnail(data []byte, l Layout, width, height int) string {
	cropped, err := cropPNG(data, l.Source)
	if err != nil {
		return fmt.Sprintf("Invalid preview: %v", err)
	}
	return (&halfBlockProtocol{}).Render(cropped, width, height)
}

func (d *Display) eraseCanvas() string {
	var b strings.Builder
	b.WriteString("\x1b7")
	for row := d.painted.Row; row < d.painted.Row+d.painted.Rows; row++ {
		b.WriteString(fmt.Sprintf("\x1b[%d;%dH\x1b[%dX", row+1, d.painted.Column+1, d.painted.Columns))
	}
	b.WriteString("\x1b8")
	return b.String()
}
func (d *Display) clear() error {
	seq := d.deleteImage()
	if d.visible && d.backend == GraphicsITerm {
		seq += d.eraseCanvas()
	}
	d.visible = false
	_, err := io.WriteString(d.out, seq)
	return err
}

// Present flushes a changed frame even if its text labels were unchanged. The
// frame waits for the text renderer to establish the matching canvas.
func (d *Display) Present() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || !d.dirty {
		return
	}
	if !d.frame.Active || len(d.frame.PNG) == 0 {
		d.err = d.clear()
		d.dirty = false
		return
	}
	if !d.ready {
		return
	}
	if !d.native() {
		return
	}
	if d.backend == GraphicsKitty {
		d.err = d.drawKitty()
	} else {
		d.err = d.drawITerm()
	}
	if d.err == nil {
		d.dirty = false
		d.visible = true
		d.painted = d.frame.Layout
	}
}

func (d *Display) FinishProbe() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.probing = false
	if d.mode == GraphicsAuto && d.backend == GraphicsText && d.legacyConfirmed {
		d.backend = GraphicsITerm
	}
}
