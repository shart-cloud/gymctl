//go:build ghostty

package termemu

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/creack/pty"
	lg "go.mitchellh.com/libghostty"
)

// Available reports whether this gymctl binary was built with libghostty-vt.
func Available() bool { return true }

type ghosttyTerm struct {
	done        chan struct{}
	mu          sync.Mutex
	term        *lg.Terminal
	rs          *lg.RenderState
	ri          *lg.RenderStateRowIterator
	rc          *lg.RenderStateRowCells
	ptmx        *os.File
	cmd         *exec.Cmd
	cols        uint16
	rows        uint16
	closed      bool
	scrolledUp  bool
	onDirty     func()
	onEvent     func(Event)
	pending     []Event
	lastPWD     string
	group       string
	rcPath      string
	promptCount int
}

// Start spawns a real PTY wired into libghostty-vt.
func Start(opts Options) (Terminal, error) {
	cols := opts.Cols
	if cols < 10 {
		cols = 80
	}
	rows := opts.Rows
	if rows < 5 {
		rows = 24
	}
	shell := opts.Command
	if shell == "" {
		shell = os.Getenv("SHELL")
	}
	if shell == "" {
		shell = "/bin/bash"
	}

	gt := &ghosttyTerm{
		done:    make(chan struct{}),
		cols:    cols,
		rows:    rows,
		onDirty: opts.OnDirty,
		onEvent: opts.OnEvent,
	}

	var err error
	gt.term, err = lg.NewTerminal(
		lg.WithSize(cols, rows),
		lg.WithMaxScrollbackLines(5000),
		lg.WithWritePty(func(_ *lg.Terminal, data []byte) {
			if gt.ptmx != nil && len(data) > 0 {
				_, _ = gt.ptmx.Write(data)
			}
		}),
		lg.WithPwdChanged(func(t *lg.Terminal) {
			if pwd, err := t.Pwd(); err == nil {
				gt.lastPWD = pwd
			}
		}),
		lg.WithBell(func(_ *lg.Terminal) {
			gt.queueEventLocked(Event{Kind: EventBell})
		}),
		lg.WithDesktopNotification(func(_ *lg.Terminal, n lg.TerminalDesktopNotification) {
			gt.queueEventLocked(Event{Kind: EventNotification, Title: n.Title, Body: n.Body})
		}),
		lg.WithProgressReport(func(_ *lg.Terminal, r lg.TerminalProgressReport) {
			gt.queueEventLocked(Event{
				Kind:          EventProgress,
				ProgressState: progressStateName(r.State),
				Progress:      int(r.Progress),
			})
		}),
		lg.WithSemanticPrompt(func(_ *lg.Terminal, p lg.TerminalSemanticPrompt) {
			gt.promptCount++
			switch p.Kind {
			case lg.SemanticPromptOutputStart:
				if opts.Observe {
					gt.group = observedGroup(p.Command)
				}
			case lg.SemanticPromptCommandEnd:
				gt.queueEventLocked(Event{
					Kind:        EventCommandEnd,
					Group:       gt.group,
					HasExitCode: p.HasExitCode,
					ExitCode:    p.ExitCode,
				})
				gt.group = ""
			}
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("create libghostty terminal: %w", err)
	}

	if gt.rs, err = lg.NewRenderState(); err != nil {
		gt.Close()
		return nil, fmt.Errorf("create render state: %w", err)
	}
	if gt.ri, err = lg.NewRenderStateRowIterator(); err != nil {
		gt.Close()
		return nil, fmt.Errorf("create row iterator: %w", err)
	}
	if gt.rc, err = lg.NewRenderStateRowCells(); err != nil {
		gt.Close()
		return nil, fmt.Errorf("create row cells: %w", err)
	}

	if opts.Observe {
		rc, err := os.CreateTemp("", "gymctl-observe-*.bash")
		if err != nil {
			gt.Close()
			return nil, fmt.Errorf("create observation hook: %w", err)
		}
		gt.rcPath = rc.Name()
		script := observedBashRC
		if opts.Hooks != nil {
			script = suggestionRC + script
			opts.Env = append(opts.Env, "GYMCTL_PROPOSAL="+opts.Hooks.Path())
		}
		_, writeErr := rc.WriteString(script)
		if err := errors.Join(writeErr, rc.Close()); err != nil {
			gt.Close()
			return nil, fmt.Errorf("write observation hook: %w", err)
		}
		shell = "bash"
		opts.Args = []string{"--noprofile", "--rcfile", gt.rcPath, "-i"}
		opts.Env = append(opts.Env, "HISTFILE=/dev/null", "PROMPT_COMMAND=")
	}
	cmd := exec.Command(shell, opts.Args...)
	cmd.Dir = opts.Dir
	if !opts.CleanEnv {
		cmd.Env = os.Environ()
	}
	cmd.Env = append(cmd.Env, "TERM=xterm-256color", "COLORTERM=truecolor")
	cmd.Env = append(cmd.Env, opts.Env...)

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: rows, Cols: cols})
	if err != nil {
		gt.Close()
		return nil, fmt.Errorf("start pty: %w", err)
	}
	gt.cmd = cmd
	gt.ptmx = ptmx

	go gt.readLoop()
	return gt, nil
}

func (gt *ghosttyTerm) Done() <-chan struct{} { return gt.done }

func (gt *ghosttyTerm) readLoop() {
	defer close(gt.done)
	buf := make([]byte, 32*1024)
	for {
		n, err := gt.ptmx.Read(buf)
		if n > 0 {
			gt.mu.Lock()
			if !gt.closed && gt.term != nil {
				gt.term.VTWrite(buf[:n])
			}
			gt.mu.Unlock()
			gt.flushEvents()
			if gt.onDirty != nil {
				gt.onDirty()
			}
		}
		if err != nil {
			return
		}
	}
}

// queueEventLocked appends an effect event while gt.mu is already held (all
// libghostty effect callbacks run synchronously inside VTWrite).
func (gt *ghosttyTerm) queueEventLocked(ev Event) {
	if gt.onEvent == nil {
		return
	}
	gt.pending = append(gt.pending, ev)
}

// flushEvents delivers queued events after the terminal lock is released so a
// callback can safely send into Bubble Tea without deadlocking on the VT.
func (gt *ghosttyTerm) flushEvents() {
	gt.mu.Lock()
	if len(gt.pending) == 0 || gt.onEvent == nil {
		gt.pending = nil
		gt.mu.Unlock()
		return
	}
	evs := append([]Event(nil), gt.pending...)
	gt.pending = nil
	cb := gt.onEvent
	gt.mu.Unlock()
	for _, ev := range evs {
		cb(ev)
	}
}

func progressStateName(s lg.TerminalProgressState) string {
	switch s {
	case lg.TerminalProgressStateRemove:
		return "remove"
	case lg.TerminalProgressStateSet:
		return "set"
	case lg.TerminalProgressStateError:
		return "error"
	case lg.TerminalProgressStateIndeterminate:
		return "indeterminate"
	case lg.TerminalProgressStatePause:
		return "pause"
	default:
		return "set"
	}
}

func (gt *ghosttyTerm) WriteInput(p []byte) (int, error) {
	if gt.ptmx == nil {
		return 0, io.ErrClosedPipe
	}
	return gt.ptmx.Write(p)
}

// Paste follows xterm: line breaks become carriage returns, and the text is
// bracketed when the program enabled bracketed paste so a shell does not run
// each pasted line as it arrives.
func (gt *ghosttyTerm) Paste(p []byte) (int, error) {
	gt.mu.Lock()
	bracketed := false
	if !gt.closed && gt.term != nil {
		bracketed, _ = gt.term.Mode(lg.ModeBracketedPaste)
	}
	gt.mu.Unlock()
	return gt.WriteInput(encodePaste(p, bracketed))
}

func (gt *ghosttyTerm) AltScreen() bool {
	gt.mu.Lock()
	defer gt.mu.Unlock()
	if gt.closed || gt.term == nil {
		return false
	}
	screen, err := gt.term.ActiveScreen()
	return err == nil && screen == lg.ScreenAlternate
}

func (gt *ghosttyTerm) Resize(cols, rows uint16) error {
	if cols < 10 {
		cols = 10
	}
	if rows < 3 {
		rows = 3
	}
	gt.mu.Lock()
	defer gt.mu.Unlock()
	if gt.closed || (cols == gt.cols && rows == gt.rows) {
		return nil
	}
	gt.cols = cols
	gt.rows = rows
	if err := gt.term.Resize(cols, rows, 8, 16); err != nil {
		return err
	}
	if gt.ptmx != nil {
		_ = pty.Setsize(gt.ptmx, &pty.Winsize{Rows: rows, Cols: cols})
	}
	return nil
}

func (gt *ghosttyTerm) ScrollDelta(delta int) error {
	gt.mu.Lock()
	defer gt.mu.Unlock()
	if gt.closed || gt.term == nil {
		return nil
	}
	if err := gt.term.ScrollViewportDelta(delta); err != nil {
		return err
	}
	gt.refreshScrolledFlagLocked()
	return nil
}

func (gt *ghosttyTerm) ScrollTop() error {
	gt.mu.Lock()
	defer gt.mu.Unlock()
	if gt.closed || gt.term == nil {
		return nil
	}
	if err := gt.term.ScrollViewportTop(); err != nil {
		return err
	}
	gt.refreshScrolledFlagLocked()
	return nil
}

func (gt *ghosttyTerm) ScrollBottom() error {
	gt.mu.Lock()
	defer gt.mu.Unlock()
	if gt.closed || gt.term == nil {
		return nil
	}
	if err := gt.term.ScrollViewportBottom(); err != nil {
		return err
	}
	gt.scrolledUp = false
	return nil
}

func (gt *ghosttyTerm) IsScrolledUp() bool {
	gt.mu.Lock()
	defer gt.mu.Unlock()
	return gt.scrolledUp
}

func (gt *ghosttyTerm) refreshScrolledFlagLocked() {
	if sb, err := gt.term.Scrollbar(); err == nil {
		gt.scrolledUp = sb.Offset+sb.Len < sb.Total
	}
}

func (gt *ghosttyTerm) RenderANSI(focused bool) (string, error) {
	gt.mu.Lock()
	defer gt.mu.Unlock()
	if gt.closed {
		return "", nil
	}

	if err := gt.rs.Update(gt.term); err != nil {
		return "", err
	}
	colors, err := gt.rs.Colors()
	if err != nil {
		return "", err
	}

	cursorVisible, _ := gt.rs.CursorVisible()
	cursorHasVal, _ := gt.rs.CursorViewportHasValue()
	var cx, cy uint16
	showCursor := focused && cursorVisible && cursorHasVal
	if showCursor {
		cx, _ = gt.rs.CursorViewportX()
		cy, _ = gt.rs.CursorViewportY()
	}

	if err := gt.rs.RowIterator(gt.ri); err != nil {
		return "", err
	}

	var out bytes.Buffer
	var graphemeBuf []uint32
	rowIdx := uint16(0)

	for gt.ri.Next() {
		if rowIdx > 0 {
			out.WriteByte('\n')
		}
		if err := gt.ri.Cells(gt.rc); err != nil {
			return "", err
		}
		colIdx := uint16(0)
		for gt.rc.Next() {
			graphemes, err := gt.rc.GraphemesInto(graphemeBuf[:0])
			if err != nil {
				return "", err
			}
			graphemeBuf = graphemes

			style, err := gt.rc.Style()
			if err != nil {
				return "", err
			}

			isCursor := showCursor && rowIdx == cy && colIdx == cx
			hasStyle := isCursor || !style.IsDefault()
			if hasStyle {
				if isCursor {
					out.WriteString("\x1b[7m")
				} else {
					if style.Bold() {
						out.WriteString("\x1b[1m")
					}
					if style.Faint() {
						out.WriteString("\x1b[2m")
					}
					if style.Italic() {
						out.WriteString("\x1b[3m")
					}
					if style.Underline() != lg.UnderlineNone {
						out.WriteString("\x1b[4m")
					}
					if style.Inverse() {
						out.WriteString("\x1b[7m")
					}
					if fg := style.FgColor(); fg.Tag != lg.StyleColorNone {
						rgb := resolveColor(fg, colors, colors.Foreground)
						fmt.Fprintf(&out, "\x1b[38;2;%d;%d;%dm", rgb.R, rgb.G, rgb.B)
					}
					if bg := style.BgColor(); bg.Tag != lg.StyleColorNone {
						rgb := resolveColor(bg, colors, colors.Background)
						fmt.Fprintf(&out, "\x1b[48;2;%d;%d;%dm", rgb.R, rgb.G, rgb.B)
					}
				}
			}

			if len(graphemes) == 0 {
				out.WriteByte(' ')
			} else {
				for _, cp := range graphemes {
					out.WriteRune(rune(cp))
				}
			}

			if hasStyle {
				out.WriteString("\x1b[0m")
			}
			colIdx++
		}
		_ = gt.ri.SetDirty(false)
		rowIdx++
	}
	_ = gt.rs.SetDirty(lg.RenderStateDirtyFalse)
	return out.String(), nil
}

func (gt *ghosttyTerm) PlainSnapshot(maxLines int) (string, error) {
	gt.mu.Lock()
	defer gt.mu.Unlock()
	if gt.closed {
		return "", nil
	}
	return gt.plainSnapshotLocked(maxLines)
}

func (gt *ghosttyTerm) plainSnapshotLocked(maxLines int) (string, error) {
	f, err := lg.NewFormatter(gt.term,
		lg.WithFormatterFormat(lg.FormatterFormatPlain),
		lg.WithFormatterUnwrap(true),
		lg.WithFormatterTrim(true),
	)
	if err != nil {
		return "", err
	}
	defer f.Close()

	raw, err := f.Format()
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(string(raw))
	if maxLines <= 0 {
		return text, nil
	}
	lines := strings.Split(text, "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n"), nil
}

func (gt *ghosttyTerm) HTMLSnapshot() (string, error) {
	gt.mu.Lock()
	defer gt.mu.Unlock()
	if gt.closed {
		return "", nil
	}
	f, err := lg.NewFormatter(gt.term,
		lg.WithFormatterFormat(lg.FormatterFormatHTML),
		lg.WithFormatterTrim(true),
	)
	if err != nil {
		return "", err
	}
	defer f.Close()

	raw, err := f.Format()
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (gt *ghosttyTerm) Snapshot(maxLines int) (Snapshot, error) {
	gt.mu.Lock()
	defer gt.mu.Unlock()
	if gt.closed {
		return Snapshot{Active: false}, nil
	}
	text, err := gt.plainSnapshotLocked(maxLines)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{
		Active:      true,
		Text:        text,
		PWD:         gt.lastPWD,
		PromptCount: gt.promptCount,
		Cols:        gt.cols,
		Rows:        gt.rows,
	}, nil
}

func (gt *ghosttyTerm) Close() {
	gt.mu.Lock()
	defer gt.mu.Unlock()
	if gt.closed {
		return
	}
	gt.closed = true
	if gt.rcPath != "" {
		_ = os.Remove(gt.rcPath)
	}
	if gt.ptmx != nil {
		_ = gt.ptmx.Close()
	}
	if gt.cmd != nil && gt.cmd.Process != nil {
		_ = gt.cmd.Process.Kill()
		_, _ = gt.cmd.Process.Wait()
	}
	if gt.rc != nil {
		gt.rc.Close()
	}
	if gt.ri != nil {
		gt.ri.Close()
	}
	if gt.rs != nil {
		gt.rs.Close()
	}
	if gt.term != nil {
		gt.term.Close()
	}
}

func resolveColor(sc lg.StyleColor, colors *lg.RenderStateColors, fallback lg.ColorRGB) lg.ColorRGB {
	switch sc.Tag {
	case lg.StyleColorRGB:
		return sc.RGB
	case lg.StyleColorPalette:
		return colors.Palette[sc.Palette]
	default:
		return fallback
	}
}
