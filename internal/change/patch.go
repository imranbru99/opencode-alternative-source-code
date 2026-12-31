package change

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Patch is what a unified difference says about one file. An empty Old means a new file, an empty New a deleted one.
type Patch struct {
	Old, New string
	Hunks    []Hunk
}

// Hunk is one place of a patch.
type Hunk struct {
	At, To   int // first line before and after, as the patch says
	Old, New []string
	OldEnds  bool // the last line has a line end
	NewEnds  bool
}

// Read reads a patch as git diff and diff -u write it.
func Read(s string) ([]Patch, error) {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	var out []Patch
	var from string
	var created, deleted, seen bool
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		switch {
		case strings.HasPrefix(l, "diff --git "):
			created, deleted, from, seen = false, false, "", true
		case strings.HasPrefix(l, "new file mode"):
			created = true
		case strings.HasPrefix(l, "deleted file mode"):
			deleted = true
		case strings.HasPrefix(l, "GIT binary patch"), strings.HasPrefix(l, "Binary files "):
			return nil, errors.New("this patch changes a file that is not text")
		case strings.HasPrefix(l, "rename from "), strings.HasPrefix(l, "copy from "):
			return nil, errors.New("this patch renames a file; write it with git diff --no-renames")
		case strings.HasPrefix(l, "--- "):
			if i+1 >= len(lines) || !strings.HasPrefix(lines[i+1], "+++ ") {
				return nil, fmt.Errorf("line %d: the line with +++ is missing", i+2)
			}
			from = name(l[4:])
			p := Patch{Old: from, New: name(lines[i+1][4:])}
			p.Old, p.New = strip(p.Old, p.New)
			if created {
				p.Old = ""
			}
			if deleted {
				p.New = ""
			}
			if p.Old == "" && p.New == "" {
				return nil, fmt.Errorf("line %d: the patch names no file", i+1)
			}
			if p.Old != "" && p.New != "" && p.Old != p.New {
				return nil, errors.New("this patch renames a file; write it with git diff --no-renames")
			}
			n, err := p.hunks(lines, i+2)
			if err != nil {
				return nil, err
			}
			if len(p.Hunks) == 0 {
				return nil, fmt.Errorf("line %d: no changes for %s", i+1, p.Path())
			}
			for _, o := range out {
				if o.Path() == p.Path() {
					return nil, fmt.Errorf("the patch changes %s twice", p.Path())
				}
			}
			out = append(out, p)
			i = n - 1
		}
	}
	if len(out) == 0 {
		if seen {
			return nil, errors.New("this patch changes no text")
		}
		return nil, errors.New("this is not a patch: no lines with --- and +++")
	}
	return out, nil
}

// Path is the file a patch is about.
func (p Patch) Path() string {
	if p.New != "" {
		return p.New
	}
	return p.Old
}

func name(s string) string {
	s, _, _ = strings.Cut(s, "\t") // diff -u adds the time
	s = strings.TrimSpace(s)
	if u, err := strconv.Unquote(s); err == nil && strings.HasPrefix(s, `"`) {
		s = u
	}
	if s == "/dev/null" {
		return ""
	}
	return s
}

// strip takes a/ and b/ away when both sides have them.
func strip(a, b string) (string, string) {
	if (a == "" || strings.HasPrefix(a, "a/")) && (b == "" || strings.HasPrefix(b, "b/")) {
		return strings.TrimPrefix(a, "a/"), strings.TrimPrefix(b, "b/")
	}
	return a, b
}

func (p *Patch) hunks(lines []string, i int) (int, error) {
	for i < len(lines) && strings.HasPrefix(lines[i], "@@ ") {
		at, an, to, bn, err := numbers(lines[i])
		if err != nil {
			return 0, fmt.Errorf("line %d: %w", i+1, err)
		}
		h := Hunk{At: at, To: to, OldEnds: true, NewEnds: true}
		first := i + 1
		last := byte(' ')
		for i++; len(h.Old) < an || len(h.New) < bn || i < len(lines) && strings.HasPrefix(lines[i], `\`); i++ {
			if i >= len(lines) {
				return 0, fmt.Errorf("line %d: the patch ends in the middle of a place", i)
			}
			l := lines[i]
			if l == "" { // some programs drop the blank of empty lines
				l = " "
			}
			switch l[0] {
			case ' ':
				h.Old, h.New = append(h.Old, l[1:]), append(h.New, l[1:])
			case '-':
				h.Old = append(h.Old, l[1:])
			case '+':
				h.New = append(h.New, l[1:])
			case '\\':
				if last != '+' {
					h.OldEnds = false
				}
				if last != '-' {
					h.NewEnds = false
				}
			default:
				return 0, fmt.Errorf("line %d: a line of a patch begins with a blank, + or -", i+1)
			}
			last = l[0]
		}
		if len(h.Old) != an || len(h.New) != bn {
			return 0, fmt.Errorf("line %d: the numbers of this place do not fit its lines", first)
		}
		p.Hunks = append(p.Hunks, h)
	}
	return i, nil
}

func numbers(l string) (at, an, to, bn int, err error) {
	f := strings.Fields(l)
	bad := errors.New("this line should look like @@ -1,4 +1,5 @@")
	if len(f) < 4 || f[0] != "@@" || f[3] != "@@" {
		return 0, 0, 0, 0, bad
	}
	one := func(s, sign string) (int, int, bool) {
		s, ok := strings.CutPrefix(s, sign)
		a, b, two := strings.Cut(s, ",")
		x, e1 := strconv.Atoi(a)
		y := 1
		var e2 error
		if two {
			y, e2 = strconv.Atoi(b)
		}
		return x, y, ok && e1 == nil && e2 == nil && x >= 0 && y >= 0 && y < 1e6
	}
	a, an, ok1 := one(f[1], "-")
	to, bn, ok2 := one(f[2], "+")
	if !ok1 || !ok2 {
		return 0, 0, 0, 0, bad
	}
	return a, an, to, bn, nil
}

// Apply returns the text of a file after the patch. Every line that the patch
// shows must be there. When lines have moved, a place is only used if it is the only one that fits.
func (p Patch) Apply(text string) (string, error) {
	crlf := strings.Contains(text, "\r\n") && !strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\n")
	if crlf {
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	lines, ended := split(text)
	var out []string
	pos := 0
	for n, h := range p.Hunks {
		fits := func(at int) bool {
			if at < pos || at+len(h.Old) > len(lines) || !h.OldEnds && (at+len(h.Old) != len(lines) || ended) {
				return false
			}
			for i, l := range h.Old {
				if lines[at+i] != l {
					return false
				}
			}
			return true
		}
		at := h.At - 1
		if len(h.Old) == 0 {
			at = h.At // the lines come after this one
			if at > len(lines) || at < pos {
				return "", fmt.Errorf("place %d of %s: the file has only %d lines", n+1, p.Path(), len(lines))
			}
		} else if !fits(at) {
			at = -1
			for i := pos; i+len(h.Old) <= len(lines); i++ {
				if fits(i) {
					if at >= 0 {
						return "", fmt.Errorf("place %d of %s fits at lines %d and %d; the patch does not say which one it means", n+1, p.Path(), at+1, i+1)
					}
					at = i
				}
			}
			if at < 0 {
				return "", fmt.Errorf("place %d of %s does not fit: the lines it wants to change are not there", n+1, p.Path())
			}
		}
		out = append(append(out, lines[pos:at]...), h.New...)
		pos = at + len(h.Old)
		if pos == len(lines) && len(h.New) > 0 {
			ended = h.NewEnds
		}
	}
	if pos < len(lines) {
		out = append(out, lines[pos:]...)
	}
	s := strings.Join(out, "\n")
	if len(out) > 0 && ended {
		s += "\n"
	}
	if crlf {
		s = strings.ReplaceAll(s, "\n", "\r\n")
	}
	return s, nil
}

// Swap replaces one passage of a text. The passage must stand there exactly once.
func Swap(text, old, new string) (string, error) {
	if old == "" {
		return "", errors.New("the passage to replace is empty")
	}
	if old == new {
		return "", errors.New("the new passage is the same as the old one")
	}
	if strings.Contains(text, "\r\n") && !strings.Contains(old, "\r") {
		o := strings.ReplaceAll(old, "\n", "\r\n")
		if strings.Contains(text, o) {
			old, new = o, strings.ReplaceAll(strings.ReplaceAll(new, "\r\n", "\n"), "\n", "\r\n")
		}
	}
	switch n := strings.Count(text, old); n {
	case 0:
		return "", errors.New("the passage to replace is not in the file; it must be the same to the last blank")
	case 1:
		i := strings.Index(text, old)
		if strings.Contains(text[i+1:], old) { // it overlaps itself
			return "", errors.New("the passage to replace is in the file more than once; take more lines around it")
		}
		return strings.Replace(text, old, new, 1), nil
	default:
		return "", fmt.Errorf("the passage to replace is in the file %d times; take more lines around it", n)
	}
}
