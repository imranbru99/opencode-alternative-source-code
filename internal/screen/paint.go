package screen

import (
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/imranbru99/opencode-alternative-source-code/internal/plain"
)

// Color is 0xRRGGBB, or None for what the terminal uses anyway.
type Color int32

// None keeps the color of the terminal.
const None Color = -1

// Style is how a piece of text looks.
type Style struct {
	Ink, Paper             Color
	Bold, Under, Turn, Dim bool
}

// On returns the style on another paper.
func (s Style) On(c Color) Style { s.Paper = c; return s }

// Span is a piece of a line.
type Span struct {
	Text string
	Style
}

// Line is one row of the screen. Paper fills the rest of it.
type Line struct {
	Spans []Span
	Paper Color
}

// L makes a line of spans.
func L(paper Color, ss ...Span) Line { return Line{ss, paper} }

// Width is the number of columns the text takes.
func (l Line) Width() (n int) {
	for _, s := range l.Spans {
		n += plain.Width(s.Text)
	}
	return n
}

// Depth is how many colors a terminal can show.
type Depth int

// From none to all.
const (
	Mono Depth = iota
	C256
	Full
)

// DepthOf reads the surroundings. NO_COLOR is respected (https://no-color.org).
func DepthOf() Depth {
	if os.Getenv("NO_COLOR") != "" {
		return Mono
	}
	switch os.Getenv("COLORTERM") {
	case "truecolor", "24bit":
		return Full
	}
	return C256
}

// Painter writes only the rows that changed.
type Painter struct {
	w     io.Writer
	Depth Depth
	old   []string
	cols  int
}

// NewPainter paints to w.
func NewPainter(w io.Writer, d Depth) *Painter { return &Painter{w: w, Depth: d} }

// Forget makes the next Paint draw everything.
func (p *Painter) Forget() { p.old = nil }

// Paint shows rows and puts the cursor at a place, or hides it when x is negative.
func (p *Painter) Paint(rows []Line, cols, x, y int) error {
	var b strings.Builder
	b.WriteString("\x1b[?2026h\x1b[?25l")
	if cols != p.cols || len(rows) != len(p.old) {
		p.old, p.cols = make([]string, len(rows)), cols
		b.WriteString("\x1b[0m\x1b[2J")
	}
	for i, r := range rows {
		s := p.row(r, cols)
		if s == p.old[i] {
			continue
		}
		p.old[i] = s
		b.WriteString("\x1b[" + strconv.Itoa(i+1) + ";1H")
		b.WriteString(s)
	}
	if x >= 0 {
		b.WriteString("\x1b[" + strconv.Itoa(y+1) + ";" + strconv.Itoa(min(x, cols-1)+1) + "H\x1b[?25h")
	}
	b.WriteString("\x1b[?2026l")
	_, err := io.WriteString(p.w, b.String())
	return err
}

// row writes one line. This is the only place where text goes to the terminal,
// so whatever could steer it is made visible here, once more.
func (p *Painter) row(l Line, cols int) string {
	var b strings.Builder
	at := 0
	for _, s := range l.Spans {
		if at >= cols {
			break
		}
		t := plain.Line(s.Text)
		if at+plain.Width(t) > cols {
			t = plain.Cut(t, cols-at)
		}
		if t == "" {
			continue
		}
		st := s.Style
		if st.Paper == None {
			st.Paper = l.Paper
		}
		b.WriteString(p.sgr(st))
		b.WriteString(t)
		at += plain.Width(t)
	}
	b.WriteString(p.sgr(Style{Ink: None, Paper: l.Paper}))
	if at < cols {
		// go there by number, because terminals do not agree on the width of every sign
		b.WriteString("\x1b[" + strconv.Itoa(at+1) + "G\x1b[K")
	}
	return b.String()
}

func (p *Painter) sgr(s Style) string {
	b := "\x1b[0"
	if s.Bold {
		b += ";1"
	}
	if s.Dim && p.Depth == Mono {
		b += ";2"
	}
	if s.Under {
		b += ";4"
	}
	if s.Turn {
		b += ";7"
	}
	if p.Depth != Mono {
		if s.Ink != None {
			b += p.color(38, s.Ink)
		}
		if s.Paper != None {
			b += p.color(48, s.Paper)
		}
	}
	return b + "m"
}

func (p *Painter) color(what int, c Color) string {
	r, g, bl := int(c>>16&255), int(c>>8&255), int(c&255)
	if p.Depth == Full {
		return ";" + strconv.Itoa(what) + ";2;" + strconv.Itoa(r) + ";" + strconv.Itoa(g) + ";" + strconv.Itoa(bl)
	}
	return ";" + strconv.Itoa(what) + ";5;" + strconv.Itoa(near256(r, g, bl))
}

func near256(r, g, b int) int {
	step := []int{0, 95, 135, 175, 215, 255}
	near := func(v int) int {
		best := 0
		for i, s := range step {
			if abs(s-v) < abs(step[best]-v) {
				best = i
			}
		}
		return best
	}
	far := func(x, y, z int) int { return (x-r)*(x-r) + (y-g)*(y-g) + (z-b)*(z-b) }
	i, j, k := near(r), near(g), near(b)
	cube := 16 + 36*i + 6*j + k
	gray := min(23, max(0, ((r+g+b)/3-3)/10))
	if v := 8 + 10*gray; far(v, v, v) < far(step[i], step[j], step[k]) {
		return 232 + gray
	}
	return cube
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
