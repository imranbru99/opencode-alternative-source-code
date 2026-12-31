package tui

import (
	"fmt"
	"strings"

	"github.com/imranbru99/opencode-alternative-source-code/internal/change"
	"github.com/imranbru99/opencode-alternative-source-code/internal/chat"
	"github.com/imranbru99/opencode-alternative-source-code/internal/plain"
	"github.com/imranbru99/opencode-alternative-source-code/internal/screen"
)

const gutter = 2 // blank columns on both sides of the talk

// wrapped puts a text into rows, with a sign in front of the first and blanks before the others.
func (t theme) wrapped(front screen.Span, text string, w int, style func(string) []screen.Span) (out []screen.Line) {
	in := plain.Width(front.Text)
	first := true
	for _, l := range strings.Split(plain.Text(text), "\n") {
		for _, p := range plain.Wrap(l, max(8, w-in)) {
			f := front
			if !first {
				f = screen.Span{Text: strings.Repeat(" ", in), Style: screen.Style{Ink: screen.None, Paper: screen.None}}
			}
			first = false
			out = append(out, screen.L(screen.None, append([]screen.Span{f}, style(p)...)...))
		}
	}
	return out
}

func (t theme) flat(c screen.Color) func(string) []screen.Span {
	return func(s string) []screen.Span { return []screen.Span{t.in(c, s)} }
}

// prose shows an answer: code blocks, headings, and words in backticks or stars.
func (t theme) prose(front screen.Span, text string, w int) (out []screen.Line) {
	code := false
	for _, l := range strings.Split(strings.TrimRight(plain.Text(text), "\n "), "\n") {
		f := front
		if len(out) > 0 {
			f = t.say(strings.Repeat(" ", plain.Width(front.Text)))
		}
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			code = !code
			continue
		}
		switch {
		case code:
			f.Text = plain.Cut(f.Text, max(0, plain.Width(front.Text))) + "│ "
			f.Ink = t.dim
			out = append(out, t.wrapped(f, l, w, t.flat(t.blue))...)
		case strings.HasPrefix(l, "#"):
			out = append(out, t.wrapped(f, strings.TrimSpace(strings.TrimLeft(l, "#")), w, func(s string) []screen.Span { return []screen.Span{t.bold(t.ink, s)} })...)
		default:
			out = append(out, t.wrapped(f, l, w, t.inline)...)
		}
	}
	return out
}

func (t theme) inline(s string) (out []screen.Span) {
	for s != "" {
		a := strings.IndexByte(s, '`')
		b := strings.Index(s, "**")
		switch {
		case a >= 0 && (b < 0 || a < b):
			if e := strings.IndexByte(s[a+1:], '`'); e > 0 {
				out = append(out, t.say(s[:a]), t.in(t.blue, s[a+1:a+1+e]))
				s = s[a+e+2:]
				continue
			}
		case b >= 0:
			if e := strings.Index(s[b+2:], "**"); e > 0 {
				out = append(out, t.say(s[:b]), t.bold(t.ink, s[b+2:b+2+e]))
				s = s[b+e+4:]
				continue
			}
		}
		return append(out, t.say(s))
	}
	return out
}

// diff shows a patch with colors, numbers and the changed part of each line.
func (t theme) diff(patch string, w int) (out []screen.Line) {
	ps, err := change.Read(patch)
	if err != nil {
		return t.wrapped(t.say(""), patch, w, t.flat(t.ink))
	}
	for n, p := range ps {
		if n > 0 {
			out = append(out, screen.L(screen.None, t.say("")))
		}
		var ls []change.Place
		add, del := 0, 0
		for _, h := range p.Hunks {
			a, b := strings.Join(h.Old, "\n"), strings.Join(h.New, "\n")
			if len(h.Old) > 0 && h.OldEnds {
				a += "\n"
			}
			if len(h.New) > 0 && h.NewEnds {
				b += "\n"
			}
			for _, x := range change.Diff(a, b, 3) {
				for i := range x.Lines {
					l := &x.Lines[i]
					if l.A > 0 {
						l.A += max(h.At, 1) - 1
					}
					if l.B > 0 {
						l.B += h.To - 1
					}
				}
				ls = append(ls, x)
			}
		}
		add, del = change.Count(ls)
		what := ""
		if p.Old == "" {
			what = " new file"
		} else if p.New == "" {
			what = " deleted"
		}
		out = append(out, screen.L(screen.None, t.bold(t.ink, plain.CutLeft(plain.Line(p.Path()), max(10, w-22))), t.soft(what), t.in(t.green, fmt.Sprintf("  +%d", add)), t.in(t.red, fmt.Sprintf(" -%d", del))))
		out = append(out, t.places(ls, w)...)
	}
	return out
}

func (t theme) places(ps []change.Place, w int) (out []screen.Line) {
	big := 0
	for _, p := range ps {
		for _, l := range p.Lines {
			big = max(big, l.A, l.B)
		}
	}
	nw := len(fmt.Sprint(big))
	for n, p := range ps {
		if n > 0 {
			out = append(out, screen.L(screen.None, t.soft(strings.Repeat(" ", nw)+" ⋯")))
		}
		for _, l := range p.Lines {
			paper, mark, no, c := screen.None, screen.None, l.B, t.ink
			switch l.Op {
			case change.Add:
				paper, mark = t.add, t.addMark
			case change.Del:
				paper, mark, no = t.del, t.delMark, l.A
			default:
				c = t.dim
			}
			text, rest, _ := strings.Cut(l.Text, "\n") // rest: the last line has no end
			text = strings.TrimRight(text, "\r")
			from, to := min(l.From, len(text)), min(l.To, len(text))
			front := fmt.Sprintf("%*d %c ", nw, no, l.Op)
			safe := [3]string{plain.Line(text[:from]), plain.Line(text[from:to]), plain.Line(text[to:])}
			a, b := len(safe[0]), len(safe[0])+len(safe[1])
			at := 0
			for i, part := range plain.Wrap(safe[0]+safe[1]+safe[2], max(8, w-len(front))) {
				f := front
				if i > 0 {
					f = strings.Repeat(" ", len(front))
				}
				line := screen.L(paper, t.soft(f))
				for _, cut := range [][2]int{{0, a}, {a, b}, {b, 1 << 30}} {
					x, y := max(cut[0], at)-at, min(cut[1], at+len(part))-at
					if x < y {
						s := t.in(c, part[x:y])
						if cut[0] == a && b > a {
							s.Paper = mark
							s.Under = mark == screen.None
						}
						line.Spans = append(line.Spans, s)
					}
				}
				at += len(part)
				out = append(out, line)
			}
			if rest != "" {
				out = append(out, screen.L(paper, t.soft(strings.Repeat(" ", nw+3)+"(no line end)")))
			}
		}
	}
	return out
}

// edits shows proposals before they are made.
func (t theme) edits(es []change.Edit, w int) (out []screen.Line) {
	return t.diff(chat.Difference(es...), w)
}

func isDiff(s string) bool { return strings.HasPrefix(s, "--- ") }

// item shows one entry of the talk. Long results are shortened unless wide open.
func (t theme) item(i chat.Item, w int, open bool) (out []screen.Line) {
	blank := screen.L(screen.None, t.say(""))
	short := func(ls []screen.Line, most int, tail bool) []screen.Line {
		if open || len(ls) <= most+1 {
			return ls
		}
		more := screen.L(screen.None, t.soft(fmt.Sprintf("  … %d more rows, Ctrl-O shows everything", len(ls)-most)))
		if tail {
			return append([]screen.Line{more}, ls[len(ls)-most:]...)
		}
		return append(ls[:most:most], more)
	}
	under := func(ls []screen.Line) (o []screen.Line) {
		for _, l := range ls {
			l.Spans = append([]screen.Span{t.say("  ")}, l.Spans...)
			o = append(o, l)
		}
		return o
	}
	switch i.Kind {
	case chat.You:
		out = append(out, blank)
		out = append(out, t.wrapped(t.bold(t.amber, "› "), i.Text, w, func(s string) []screen.Span { return []screen.Span{t.bold(t.ink, s)} })...)
		return append(out, blank)
	case chat.Answer:
		if strings.TrimSpace(i.Text) != "" {
			out = append(out, t.prose(t.say("  "), i.Text, w)...)
			if i.State == "stopped" {
				out = append(out, screen.L(screen.None, t.in(t.red, "  (stopped here)")))
			}
			out = append(out, blank)
		}
	case chat.Summary:
		out = append(out, blank, screen.L(screen.None, t.bold(t.blue, "Σ Summary, "+i.Title), t.soft("  the model now works with this instead of everything above")))
		out = append(out, t.prose(t.in(t.blue, "│ "), i.Text, w)...)
		out = append(out, blank)
	case chat.Done, chat.Shell:
		sign, c := "✓ ", t.green
		switch i.State {
		case "refused":
			sign, c = "✕ ", t.amber
		case "failed", "stopped":
			sign, c = "! ", t.red
		}
		title := i.Title
		if i.Kind == chat.Shell && strings.HasPrefix(i.Text, "$ ") {
			title = "$ " + title
		}
		if i.State == "refused" {
			title += ": refused"
		}
		out = append(out, t.wrapped(t.bold(c, "  "+sign), title, w, t.flat(t.dim))...)
		switch {
		case i.Detail != "" && isDiff(i.Detail):
			out = append(out, under(short(t.diff(i.Detail, w-4), 24, false))...)
			out = append(out, blank)
		case i.Detail != "":
			out = append(out, under(short(t.wrapped(t.soft("│ "), i.Detail, w-2, t.flat(t.ink)), 10, true))...)
			out = append(out, blank)
		case i.State != "done" || open:
			out = append(out, t.wrapped(t.say("    "), i.Text, w, t.flat(t.dim))...)
		}
	case chat.Remark:
		if i.Text != "" {
			out = append(out, t.wrapped(t.in(t.blue, "• "), i.Text, w, t.flat(t.ink))...)
		}
		if i.Detail != "" {
			ls := t.wrapped(t.say("  "), i.Detail, w, t.flat(t.ink))
			if isDiff(i.Detail) {
				ls = under(t.diff(i.Detail, w-2))
			}
			out = append(out, short(ls, 60, false)...)
		}
		out = append(out, blank)
	}
	return out
}

// bar draws how full something is.
func bar(percent, w int) string {
	n := min(w, max(0, (percent*w+50)/100))
	if percent > 0 && n == 0 {
		n = 1
	}
	return strings.Repeat("█", n) + strings.Repeat("░", w-n)
}
