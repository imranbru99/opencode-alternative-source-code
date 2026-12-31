package tui

import (
	"strings"

	"github.com/imranbru99/opencode-alternative-source-code/internal/plain"
	"github.com/imranbru99/opencode-alternative-source-code/internal/screen"
)

// editor is the field for typing, with a memory of earlier lines.
type editor struct {
	text  []rune
	at    int
	hist  []string
	pos   int // how far back in hist, 0 for the text being typed
	typed string
}

func (e *editor) set(s string) { e.text = []rune(s); e.at = len(e.text); e.pos = 0 }

func (e *editor) insert(s string) {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	r := []rune(s)
	if len(e.text)+len(r) > 200000 {
		return
	}
	e.text = append(e.text[:e.at:e.at], append(r, e.text[e.at:]...)...)
	e.at += len(r)
	e.pos = 0
}

func (e *editor) keep(l string) {
	if n := len(e.hist); n == 0 || e.hist[n-1] != l {
		e.hist = append(e.hist, l)
	}
	e.pos = 0
}

func (e *editor) back(n int) {
	if n <= 0 || n > len(e.hist) {
		if n == 0 && e.pos > 0 {
			e.text, e.pos = []rune(e.typed), 0
			e.at = len(e.text)
		}
		return
	}
	if e.pos == 0 {
		e.typed = string(e.text)
	}
	e.text = []rune(e.hist[len(e.hist)-n])
	e.at, e.pos = len(e.text), n
}

func isBlank(r rune) bool { return r == ' ' || r == '\n' || r == '\t' }

func (e *editor) wordLeft() int {
	i := e.at
	for i > 0 && isBlank(e.text[i-1]) {
		i--
	}
	for i > 0 && !isBlank(e.text[i-1]) {
		i--
	}
	return i
}

func (e *editor) wordRight() int {
	i := e.at
	for i < len(e.text) && isBlank(e.text[i]) {
		i++
	}
	for i < len(e.text) && !isBlank(e.text[i]) {
		i++
	}
	return i
}

func (e *editor) cut(from, to int) {
	e.text = append(e.text[:from:from], e.text[to:]...)
	e.at, e.pos = from, 0
}

// left goes one sign back, over marks that belong to it.
func (e *editor) left(i int) int {
	if i > 0 {
		i--
	}
	for i > 0 && plain.Cells(e.text[i]) == 0 {
		i--
	}
	return i
}

func (e *editor) right(i int) int {
	if i < len(e.text) {
		i++
	}
	for i < len(e.text) && plain.Cells(e.text[i]) == 0 {
		i++
	}
	return i
}

func (e *editor) key(k screen.Key, w int) {
	switch {
	case k.Code == screen.Paste:
		e.insert(k.Text)
	case k.Code == screen.Enter, k.Ctrl && k.Rune == 'j':
		e.insert("\n")
	case k.Code == screen.Back && k.Alt, k.Ctrl && k.Rune == 'w':
		e.cut(e.wordLeft(), e.at)
	case k.Code == screen.Back:
		e.cut(e.left(e.at), e.at)
	case k.Code == screen.Delete, k.Ctrl && k.Rune == 'd':
		at := e.at
		e.cut(at, e.right(at))
	case k.Code == screen.Left && (k.Ctrl || k.Alt), k.Alt && k.Rune == 'b':
		e.at = e.wordLeft()
	case k.Code == screen.Right && (k.Ctrl || k.Alt), k.Alt && k.Rune == 'f':
		e.at = e.wordRight()
	case k.Code == screen.Left, k.Ctrl && k.Rune == 'b':
		e.at = e.left(e.at)
	case k.Code == screen.Right, k.Ctrl && k.Rune == 'f':
		e.at = e.right(e.at)
	case k.Code == screen.Home, k.Ctrl && k.Rune == 'a':
		for e.at > 0 && e.text[e.at-1] != '\n' {
			e.at--
		}
	case k.Code == screen.End, k.Ctrl && k.Rune == 'e':
		for e.at < len(e.text) && e.text[e.at] != '\n' {
			e.at++
		}
	case k.Ctrl && k.Rune == 'u':
		from := e.at
		for from > 0 && e.text[from-1] != '\n' {
			from--
		}
		e.cut(from, e.at)
	case k.Ctrl && k.Rune == 'k':
		to := e.at
		for to < len(e.text) && e.text[to] != '\n' {
			to++
		}
		e.cut(e.at, to)
	case k.Code == screen.Up, k.Code == screen.Down:
		pl, _ := e.layout(w)
		x, y := pl[e.at][0], pl[e.at][1]
		d := 1
		if k.Code == screen.Up {
			d = -1
		}
		best := -1
		for i, p := range pl {
			if p[1] == y+d && (best < 0 || p[0] <= x) {
				best = i
			}
		}
		if best >= 0 {
			e.at = best
		} else {
			e.back(e.pos - d)
		}
	case k.Code == screen.Rune && !k.Ctrl && !k.Alt:
		e.insert(string(k.Rune))
	}
}

// layout gives every place in the text its column and row, and the rows themselves.
func (e *editor) layout(w int) ([][2]int, []string) {
	pl := make([][2]int, 0, len(e.text)+1)
	rows := []string{""}
	x, y := 0, 0
	for _, r := range e.text {
		s := string(r)
		if r != '\n' {
			s = plain.Line(s)
		}
		n := plain.Width(s)
		if r != '\n' && x+n > w {
			x, y = 0, y+1
			rows = append(rows, "")
		}
		pl = append(pl, [2]int{x, y})
		if r == '\n' {
			x, y = 0, y+1
			rows = append(rows, "")
			continue
		}
		rows[y] += s
		x += n
	}
	if x >= w {
		x, y = 0, y+1
		rows = append(rows, "")
	}
	return append(pl, [2]int{x, y}), rows
}

// rows shows at most n rows around the cursor.
func (e *editor) rows(th theme, w, n int) (out []screen.Line, x, y int) {
	w = max(w, 4)
	pl, rs := e.layout(w)
	x, y = pl[e.at][0], pl[e.at][1]
	from := max(0, min(y-n+1, len(rs)-n))
	if len(rs)-n > 0 && y < from {
		from = y
	}
	for _, r := range rs[from:min(len(rs), from+n)] {
		out = append(out, screen.L(screen.None, th.say(r)))
	}
	return out, x, y - from
}
