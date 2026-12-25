package termemu

// Options configures an embedded PTY + virtual terminal instance.
type Options struct {
	Cols     uint16
	Rows     uint16
	Command  string
	Args     []string
	Env      []string
	Dir      string
	CleanEnv bool
	Observe  bool
	Hooks    *Hooks
	OnDirty  func()
	OnEvent  func(Event)
}

// EventKind identifies a terminal effect reported by the running program.
type EventKind string

const (
	EventBell         EventKind = "bell"
	EventNotification EventKind = "notification"
	EventProgress     EventKind = "progress"
	EventCommandEnd   EventKind = "command_end"
)

// Event is a structured terminal effect emitted by the embedded VT (BEL,
// desktop notifications, OSC 9;4 progress reports, or semantic prompt command
// completion). The cockpit hooks these to animate its chrome around the PTY.
type Event struct {
	Kind          EventKind `json:"kind"`
	Title         string    `json:"title,omitempty"`
	Body          string    `json:"body,omitempty"`
	ProgressState string    `json:"progressState,omitempty"` // remove, set, error, indeterminate, pause
	Progress      int       `json:"progress,omitempty"`      // -1..100
	Group         string    `json:"group,omitempty"`
	ExitCode      int       `json:"exitCode,omitempty"`
	HasExitCode   bool      `json:"hasExitCode,omitempty"`
}

// Snapshot is the ANSI-stripped screen/scrollback payload exposed over the
// terminal bridge socket to `gymctl mcp` and the Socratic Coach.
type Snapshot struct {
	Hooks  *HookState `json:"hooks,omitempty"`
	Active bool       `json:"active"`
	// Source names the surface the screen belongs to ("cockpit" or "coach").
	// It is set by the bridge that served the snapshot.
	Source      string `json:"source,omitempty"`
	Text        string `json:"text"`
	PWD         string `json:"pwd,omitempty"`
	PromptCount int    `json:"promptCount,omitempty"`
	Cols        uint16 `json:"cols,omitempty"`
	Rows        uint16 `json:"rows,omitempty"`
}

// Terminal abstracts an embedded PTY-backed terminal emulator.
// When gymctl is built with `-tags ghostty`, this is backed by libghostty-vt;
// pure-Go builds compile cleanly with Available() == false.
type Terminal interface {
	Done() <-chan struct{}
	WriteInput(p []byte) (int, error)
	// Paste writes pasted text, bracketed when the running program asked for it.
	Paste(p []byte) (int, error)
	// AltScreen reports a full-screen program such as vim or less.
	AltScreen() bool
	Resize(cols, rows uint16) error
	ScrollDelta(delta int) error
	ScrollTop() error
	ScrollBottom() error
	IsScrolledUp() bool
	RenderANSI(focused bool) (string, error)
	PlainSnapshot(maxLines int) (string, error)
	HTMLSnapshot() (string, error)
	Snapshot(maxLines int) (Snapshot, error)
	Close()
}
