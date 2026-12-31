//go:build linux

package tui

import (
	"fmt"
	"html"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/imranbru99/opencode-alternative-source-code/internal/plain"
	"golang.org/x/sys/unix"
)

// cell is one place on the screen of the stand-in terminal.
type cell struct {
	s                 string
	ink, paper        string
	bold, under, turn bool
}

// vt is a small terminal. It understands exactly the sequences this program is
// meant to send; everything else is noted as strange, so that a test fails when
// something slips through.
type vt struct {
	mu      sync.Mutex
	w, h    int
	x, y    int
	cells   [][]cell
	pen     cell
	modes   map[string]bool
	strange []string
	buf     []byte
	raw     []byte
}

func newVT(w, h int) *vt {
	v := &vt{modes: map[string]bool{"?25": true}}
	v.size(w, h)
	return v
}

func (v *vt) size(w, h int) {
	v.w, v.h = w, h
	v.cells = make([][]cell, h)
	for i := range v.cells {
		v.cells[i] = make([]cell, w)
	}
	v.x, v.y = min(v.x, w-1), min(v.y, h-1)
}

func (v *vt) Write(b []byte) (int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.raw = append(v.raw, b...)
	v.buf = append(v.buf, b...)
	for len(v.buf) > 0 {
		n := v.step(v.buf)
		if n == 0 {
			break
		}
		v.buf = v.buf[n:]
	}
	return len(b), nil
}

func (v *vt) step(b []byte) int {
	if b[0] != 0x1b {
		if !utf8.FullRune(b) {
			return 0
		}
		r, n := utf8.DecodeRune(b)
		switch {
		case r == '\r':
			v.x = 0
		case r == '\n':
			v.y = min(v.y+1, v.h-1)
		case r < 0x20 || r >= 0x7f && r < 0xa0 || r == utf8.RuneError && n == 1 || plain.Hidden(r):
			v.strange = append(v.strange, fmt.Sprintf("%q", b[:n]))
		default:
			w := plain.Cells(r)
			if w == 0 {
				if v.x > 0 && v.x <= v.w {
					v.cells[v.y][v.x-1].s += string(r)
				}
				return n
			}
			if v.x+w > v.w {
				v.strange = append(v.strange, "text past the edge")
				return n
			}
			c := v.pen
			c.s = string(r)
			v.cells[v.y][v.x] = c
			if w == 2 {
				d := v.pen
				d.s = "\x00"
				v.cells[v.y][v.x+1] = d
			}
			v.x += w
		}
		return n
	}
	if len(b) < 2 {
		return 0
	}
	if b[1] != '[' {
		v.strange = append(v.strange, fmt.Sprintf("%q", b[:2]))
		return 2
	}
	i := 2
	for i < len(b) && b[i] < 0x40 {
		i++
	}
	if i >= len(b) {
		return 0
	}
	arg := string(b[2:i])
	num := func(s string) int { n, _ := strconv.Atoi(s); return max(n, 1) }
	switch b[i] {
	case 'H':
		r, c, _ := strings.Cut(arg, ";")
		v.y, v.x = min(num(r), v.h)-1, min(num(c), v.w)-1
	case 'G':
		v.x = min(num(arg), v.w) - 1
	case 'K':
		for x := v.x; x < v.w; x++ {
			c := v.pen
			c.s = ""
			v.cells[v.y][x] = c
		}
	case 'J':
		for y := range v.cells {
			for x := range v.cells[y] {
				v.cells[y][x] = cell{}
			}
		}
	case 'm':
		v.sgr(arg)
	case 'h', 'l':
		switch arg {
		case "?25", "?1049", "?2004", "?2026":
			v.modes[arg] = b[i] == 'h'
		default:
			v.strange = append(v.strange, "mode "+arg)
		}
	default:
		v.strange = append(v.strange, fmt.Sprintf("%q", b[:i+1]))
	}
	return i + 1
}

func (v *vt) sgr(arg string) {
	ps := strings.Split(arg, ";")
	for i := 0; i < len(ps); i++ {
		switch ps[i] {
		case "", "0":
			v.pen = cell{}
		case "1":
			v.pen.bold = true
		case "2":
		case "4":
			v.pen.under = true
		case "7":
			v.pen.turn = true
		case "38", "48":
			c := ""
			if i+4 < len(ps) && ps[i+1] == "2" {
				a, _ := strconv.Atoi(ps[i+2])
				b, _ := strconv.Atoi(ps[i+3])
				d, _ := strconv.Atoi(ps[i+4])
				c = fmt.Sprintf("#%02x%02x%02x", a, b, d)
			} else if i+2 < len(ps) && ps[i+1] == "5" {
				c = "c" + ps[i+2]
			}
			if ps[i] == "38" {
				v.pen.ink = c
			} else {
				v.pen.paper = c
			}
			if len(ps) > i+1 && ps[i+1] == "2" {
				i += 4
			} else {
				i += 2
			}
		default:
			v.strange = append(v.strange, "color "+ps[i])
		}
	}
}

func (v *vt) text() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	var b strings.Builder
	for _, r := range v.cells {
		l := ""
		for _, c := range r {
			switch c.s {
			case "":
				l += " "
			case "\x00":
			default:
				l += c.s
			}
		}
		b.WriteString(strings.TrimRight(l, " ") + "\n")
	}
	return b.String()
}

// svg draws the screen as it is.
func (v *vt) svg() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	const cw, ch, pad = 9.0, 20.0, 14.0
	var b strings.Builder
	W, H := float64(v.w)*cw+2*pad, float64(v.h)*ch+2*pad
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%.0f" height="%.0f" viewBox="0 0 %.0f %.0f"><rect width="100%%" height="100%%" rx="8" fill="%s"/><g font-family="DejaVu Sans Mono, Noto Sans Mono CJK SC, Noto Sans CJK SC, monospace" font-size="14.6" xml:space="preserve">`, W, H, W, H, or(v.cells[1][0].paper, "#111"))
	for y, r := range v.cells {
		for x := 0; x < len(r); {
			c := r[x]
			n := x + 1
			same := func(d cell) bool {
				return d.ink == c.ink && d.paper == c.paper && d.bold == c.bold && d.under == c.under && d.turn == c.turn
			}
			for n < len(r) && same(r[n]) {
				n++
			}
			ink, paper := or(c.ink, "#ddd"), or(c.paper, "#111")
			if c.turn {
				ink, paper = paper, ink
			}
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s"/>`, pad+float64(x)*cw, pad+float64(y)*ch, float64(n-x)*cw+.6, ch+.6, paper)
			for i := x; i < n; i++ {
				s := r[i].s
				if strings.TrimSpace(strings.Trim(s, "\x00")) == "" {
					continue
				}
				e := i + 1
				w := 1
				if e < len(r) && r[e].s == "\x00" {
					w = 2
				}
				for w == 1 && e < n && len(r[e].s) == 1 && r[e].s != "\x00" && len(s) == e-i && r[e].s != "" {
					s += r[e].s
					e++
				}
				st := ""
				if c.bold {
					st += ` font-weight="700"`
				}
				if c.under {
					st += ` text-decoration="underline"`
				}
				fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" fill="%s" textLength="%.1f" lengthAdjust="spacingAndGlyphs"%s>%s</text>`, pad+float64(i)*cw, pad+float64(y)*ch+15, ink, float64(max(w, e-i))*cw, st, html.EscapeString(strings.ReplaceAll(s, " ", "\u00a0")))
				i = max(i, e-1)
			}
			x = n
		}
	}
	if v.modes["?25"] {
		fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="2" height="%.0f" fill="#e6c26c"/>`, pad+float64(v.x)*cw, pad+float64(v.y)*ch+1, ch-2)
	}
	b.WriteString("</g></svg>")
	return b.String()
}

func or(a, b string) string {
	if a == "" || strings.HasPrefix(a, "c") {
		return b
	}
	return a
}

// session is the real program in a pseudo terminal.
type session struct {
	t    *testing.T
	pty  *os.File
	tty  *os.File
	cmd  *exec.Cmd
	vt   *vt
	old  *unix.Termios
	done chan error
}

func openPTY(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no pseudo terminal here: ", err)
	}
	if err := unix.IoctlSetPointerInt(int(m.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(m.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	s, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	return m, s
}

func start(t *testing.T, w, h int, dir string, env []string, args ...string) *session {
	t.Helper()
	m, tty := openPTY(t)
	s := &session{t: t, pty: m, tty: tty, vt: newVT(w, h), done: make(chan error, 1)}
	s.resize(w, h)
	var err error
	if s.old, err = unix.IoctlGetTermios(int(tty.Fd()), unix.TCGETS); err != nil {
		t.Fatal(err)
	}
	s.cmd = exec.Command(binary, args...)
	s.cmd.Dir = dir
	s.cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "TERM=xterm-256color", "COLORTERM=truecolor", "TZ=UTC", "LANG=C.UTF-8", "GORACE=halt_on_error=1 " + os.Getenv("GORACE")}, env...)
	s.cmd.Stdin, s.cmd.Stdout, s.cmd.Stderr = tty, tty, tty
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		b := make([]byte, 32<<10)
		for {
			n, err := m.Read(b)
			_, _ = s.vt.Write(b[:n])
			if err != nil {
				return
			}
		}
	}()
	go func() { s.done <- s.cmd.Wait() }()
	t.Cleanup(func() {
		_ = s.cmd.Process.Kill()
		_ = tty.Close()
		_ = m.Close()
	})
	return s
}

func (s *session) resize(w, h int) {
	s.vt.mu.Lock()
	s.vt.size(w, h)
	s.vt.mu.Unlock()
	if err := unix.IoctlSetWinsize(int(s.pty.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(h), Col: uint16(w)}); err != nil {
		s.t.Fatal(err)
	}
}

func (s *session) keys(k string) {
	s.t.Helper()
	if _, err := s.pty.Write([]byte(k)); err != nil {
		s.t.Fatal(err)
	}
}

// see waits until a text is on the screen.
func (s *session) see(want string) string {
	s.t.Helper()
	return s.until("shows "+want, func(x string) bool { return strings.Contains(x, want) })
}

func (s *session) gone(what string) string {
	s.t.Helper()
	return s.until("no longer shows "+what, func(x string) bool { return !strings.Contains(x, what) })
}

func (s *session) until(what string, ok func(string) bool) string {
	s.t.Helper()
	for end := time.Now().Add(12 * time.Second); time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
		if x := s.vt.text(); ok(x) {
			return x
		}
	}
	s.t.Fatalf("the screen never %s:\n%s\nstrange: %v", what, s.vt.text(), s.vt.strange)
	return ""
}

// question waits for a question and until it listens.
func (s *session) question(title string) string {
	s.t.Helper()
	x := s.see(title)
	time.Sleep(settle + 50*time.Millisecond)
	return x
}

// end waits for the program to leave and checks that the terminal is as it was.
func (s *session) end() {
	s.t.Helper()
	select {
	case <-s.done:
	case <-time.After(12 * time.Second):
		s.t.Fatalf("the program did not leave:\n%s", s.vt.text())
	}
	time.Sleep(50 * time.Millisecond)
	now, err := unix.IoctlGetTermios(int(s.tty.Fd()), unix.TCGETS)
	if err != nil {
		s.t.Fatal(err)
	}
	s.vt.mu.Lock()
	defer s.vt.mu.Unlock()
	if *now != *s.old || s.vt.modes["?1049"] || s.vt.modes["?2004"] || !s.vt.modes["?25"] {
		s.t.Errorf("the terminal was not restored: %v, same settings %v", s.vt.modes, *now == *s.old)
	}
	if len(s.vt.strange) > 0 {
		s.t.Errorf("strange output: %v", s.vt.strange)
	}
}
