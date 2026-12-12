package imgrender

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/muesli/cancelreader"
)

// InputBridge is the sole reader of the terminal. It removes graphics/geometry
// replies before forwarding normal VT keyboard input to Bubble Tea. A pipe lets
// cancellation and a lone Escape key work independently of terminal replies.
type InputBridge struct {
	Input    *os.File
	file     *os.File
	writer   *os.File
	reader   cancelreader.CancelReader
	state    *term.State
	stop     chan struct{}
	done     chan struct{}
	readDone chan struct{}
	once     sync.Once
}

func NewInputBridge(file *os.File, report func(TerminalReply)) (*InputBridge, error) {
	state, err := term.MakeRaw(file.Fd())
	if err != nil {
		return nil, err
	}
	reader, err := cancelreader.NewReader(file)
	if err != nil {
		_ = term.Restore(file.Fd(), state)
		return nil, err
	}
	if err := prepareTerminalInput(file.Fd()); err != nil {
		reader.Close()
		term.Restore(file.Fd(), state)
		return nil, err
	}
	input, writer, err := os.Pipe()
	if err != nil {
		reader.Close()
		term.Restore(file.Fd(), state)
		return nil, err
	}
	b := &InputBridge{Input: input, file: file, writer: writer, reader: reader, state: state, stop: make(chan struct{}), done: make(chan struct{}), readDone: make(chan struct{})}
	go b.run(report)
	return b, nil
}
func (b *InputBridge) run(report func(TerminalReply)) {
	defer close(b.done)
	defer b.writer.Close()
	type packet struct {
		data []byte
		err  error
	}
	packets := make(chan packet, 1)
	go func() {
		defer close(b.readDone)
		for {
			data := make([]byte, 4096)
			n, err := b.reader.Read(data)
			select {
			case packets <- packet{data[:n], err}:
			case <-b.stop:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	var parser replyParser
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	write := func(data []byte) bool {
		if len(data) == 0 {
			return true
		}
		_, err := b.writer.Write(data)
		return err == nil
	}
	for {
		select {
		case <-b.stop:
			return
		case p := <-packets:
			clean, replies := parser.Feed(p.data)
			for _, r := range replies {
				if report != nil {
					report(TerminalReply{Sequence: r})
				}
			}
			if !write(clean) {
				return
			}
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			if len(parser.pending) > 0 {
				timer.Reset(30 * time.Millisecond)
			}
			if p.err != nil {
				write(parser.Flush())
				return
			}
		case <-timer.C:
			if !write(parser.Flush()) {
				return
			}
		}
	}
}
func (b *InputBridge) Close() {
	b.once.Do(func() {
		close(b.stop)
		b.Input.Close()
		b.writer.Close()
		b.reader.Cancel()
		select {
		case <-b.readDone:
			b.reader.Close()
		case <-time.After(300 * time.Millisecond):
			// Some Windows consoles cannot cancel an overlapped read. Do not
			// close the cancellation handles underneath an active read. Restore
			// the console now and finish cleanup once that reader has stopped.
			go func() { <-b.readDone; b.reader.Close(); _ = term.Restore(b.file.Fd(), b.state) }()
		}
		_ = term.Restore(b.file.Fd(), b.state)
	})
}

var geometryResponse = regexp.MustCompile(`^\x1b\[(?:4|6|8);[0-9]+;[0-9]+t$`)

type replyParser struct {
	pending []byte
	paste   bool
}

func (p *replyParser) Flush() []byte { data := p.pending; p.pending = nil; return data }
func (p *replyParser) Feed(data []byte) ([]byte, []string) {
	p.pending = append(p.pending, data...)
	var out []byte
	var replies []string
	for len(p.pending) > 0 {
		b := p.pending
		if b[0] != 0x1b {
			out = append(out, b[0])
			p.pending = b[1:]
			continue
		}
		if len(b) == 1 {
			break
		}
		end := 0
		switch b[1] {
		case '[':
			for i := 2; i < len(b); i++ {
				if b[i] >= 0x40 && b[i] <= 0x7e {
					end = i + 1
					break
				}
			}
		case '_', ']':
			for i := 2; i < len(b); i++ {
				if b[1] == ']' && b[i] == 7 {
					end = i + 1
					break
				}
				if b[i] == 0x1b && i+1 < len(b) && b[i+1] == '\\' {
					end = i + 2
					break
				}
			}
		default:
			end = 2
		}
		if end == 0 {
			if len(b) > 4096 {
				out = append(out, b...)
				p.pending = nil
			}
			break
		}
		seq := string(b[:end])
		p.pending = b[end:]
		if seq == "\x1b[200~" {
			p.paste = true
			out = append(out, seq...)
			continue
		}
		if seq == "\x1b[201~" {
			p.paste = false
			out = append(out, seq...)
			continue
		}
		reply := !p.paste && (geometryResponse.MatchString(seq) || strings.HasPrefix(seq, "\x1b_G") || strings.HasPrefix(seq, "\x1b]1337;ReportCellSize=") || strings.HasPrefix(seq, "\x1b]1337;Capabilities=") || (strings.HasPrefix(seq, "\x1b[?") && strings.HasSuffix(seq, "c")))
		if reply {
			replies = append(replies, seq)
		} else {
			out = append(out, []byte(seq)...)
		}
	}
	return bytes.Clone(out), replies
}
