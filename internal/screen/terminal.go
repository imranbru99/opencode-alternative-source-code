package screen

import (
	"io"
	"os"
	"sync"

	"golang.org/x/term"
)

const (
	enter = "\x1b[?1049h\x1b[?2004h\x1b[0m\x1b[2J\x1b[H"
	leave = "\x1b[?2026l\x1b[0m\x1b[?2004l\x1b[?25h\x1b[?1049l"
)

// Terminal is the terminal in the state for a full screen.
type Terminal struct {
	in, out *os.File
	mu      sync.Mutex
	old     *term.State
}

// IsTerminal reports whether a person sits at both ends.
func IsTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// Take switches to the full screen.
func Take() (*Terminal, error) {
	t := &Terminal{in: os.Stdin, out: os.Stdout}
	return t, t.Again()
}

// Again switches back to the full screen after Release.
func (t *Terminal) Again() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.old != nil {
		return nil
	}
	old, err := term.MakeRaw(int(t.in.Fd()))
	if err != nil {
		return err
	}
	t.old = old
	_, err = io.WriteString(t.out, enter)
	return err
}

// Release gives the terminal back as it was. It may be called more than once and from anywhere.
func (t *Terminal) Release() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.old == nil {
		return
	}
	_, _ = io.WriteString(t.out, leave)
	_ = term.Restore(int(t.in.Fd()), t.old)
	t.old = nil
}

// Size returns columns and rows.
func (t *Terminal) Size() (int, int) {
	w, h, err := term.GetSize(int(t.out.Fd()))
	if err != nil || w <= 0 || h <= 0 {
		return 80, 24
	}
	return w, h
}

// Write writes to the terminal.
func (t *Terminal) Write(b []byte) (int, error) { return t.out.Write(b) }

// In is where the keys come from.
func (t *Terminal) In() io.Reader { return t.in }
