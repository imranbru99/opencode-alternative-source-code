package rights

import (
	"path"
	"slices"
	"strings"
)

// Command is one program call inside a line for the shell.
type Command struct {
	Words []string
	Vague bool // the name of the program is only known when the shell runs it
}

// Line is what can be said about a line for the shell without running it.
type Line struct {
	Commands []Command
	Plain    bool // exactly one program with fixed words: no joining, no variables, no redirection
}

// Parse splits a line for the shell into the programs it would start. It is
// careful in one direction only: whatever it does not understand is not Plain,
// and programs inside of $( ), backticks, brackets and sh -c are listed as well.
func Parse(s string) Line {
	p := parser{rs: []rune(s), plain: true}
	p.run(0)
	return Line{Commands: p.out, Plain: p.plain && len(p.out) == 1 && !p.out[0].Vague}
}

type parser struct {
	rs    []rune
	i     int
	out   []Command
	plain bool
	deep  int
}

func (p *parser) run(end rune) {
	var words []string
	var w strings.Builder
	in, vague, first := false, false, false
	word := func() {
		if in {
			words = append(words, w.String())
			if first = first || vague; len(words) > 0 && vague && lead(words) {
				first = true
			}
			w.Reset()
			in, vague = false, false
		}
	}
	flush := func() {
		word()
		if len(words) > 0 {
			p.add(words, first && startsVague(words))
		}
		words, first = nil, false
	}
	for ; p.i < len(p.rs); p.i++ {
		c := p.rs[p.i]
		if end != 0 && c == end {
			flush()
			return
		}
		switch c {
		case ' ', '\t':
			word()
		case '\n', '\r', ';', '&', '|':
			p.plain = false
			flush()
		case '(', ')', '{', '}':
			p.plain = false
			if c == '{' || c == '}' {
				if in || p.i+1 < len(p.rs) && p.rs[p.i+1] != ' ' && p.rs[p.i+1] != ';' && p.rs[p.i+1] != '\n' {
					w.WriteRune(c) // {a,b}
					in = true
					continue
				}
			}
			flush()
		case '<', '>':
			p.plain = false
			if p.i+1 < len(p.rs) && p.rs[p.i+1] == '(' {
				p.i += 2
				p.nested(')')
				in = true
				w.WriteString("…")
				continue
			}
			word()
			words = append(words, string(c))
		case '#':
			if !in {
				p.plain = false
				for p.i+1 < len(p.rs) && p.rs[p.i+1] != '\n' {
					p.i++
				}
				continue
			}
			w.WriteRune(c)
		case '\\':
			if p.i+1 >= len(p.rs) {
				p.plain = false
				continue
			}
			p.i++
			if p.rs[p.i] != '\n' {
				w.WriteRune(p.rs[p.i])
				in = true
			} else {
				p.plain = false
			}
		case '\'':
			in = true
			p.i++
			for p.i < len(p.rs) && p.rs[p.i] != '\'' {
				w.WriteRune(p.rs[p.i])
				p.i++
			}
			if p.i >= len(p.rs) {
				p.plain = false
			}
		case '"':
			in = true
			if p.quoted(&w) {
				vague = true
			}
		case '`':
			p.i++
			p.nested('`')
			in, vague = true, true
			w.WriteString("…")
		case '$':
			in = true
			p.dollar(&w)
			vague = true
		case '*', '?', '[', ']', '~', '!':
			// the shell replaces these by names of files; the words are not the ones that run
			p.plain = false
			w.WriteRune(c)
			in = true
			if len(words) == 0 {
				vague = true
			}
		default:
			if c < 0x20 || c == 0x7f || c >= 0x80 && c < 0xa0 {
				p.plain = false
			}
			w.WriteRune(c)
			in = true
		}
	}
	if end != 0 {
		p.plain = false // not closed
	}
	flush()
}

func (p *parser) nested(end rune) {
	p.plain = false
	if p.deep++; p.deep < 20 {
		p.run(end)
	} else {
		p.i = len(p.rs)
	}
	p.deep--
}

// quoted reads up to the closing double quote and reports whether the text is not fixed.
func (p *parser) quoted(w *strings.Builder) (vague bool) {
	for p.i++; p.i < len(p.rs); p.i++ {
		switch c := p.rs[p.i]; c {
		case '"':
			return vague
		case '\\':
			if p.i+1 < len(p.rs) {
				p.i++
				if !strings.ContainsRune("\"\\$`\n", p.rs[p.i]) {
					w.WriteByte('\\')
				}
				w.WriteRune(p.rs[p.i])
			}
		case '`':
			p.i++
			p.nested('`')
			w.WriteString("…")
			vague = true
		case '$':
			p.dollar(w)
			vague = true
		default:
			w.WriteRune(c)
		}
	}
	p.plain = false
	return vague
}

// dollar reads what follows a dollar sign.
func (p *parser) dollar(w *strings.Builder) {
	p.plain = false
	w.WriteString("$")
	if p.i+1 >= len(p.rs) {
		return
	}
	switch n := p.rs[p.i+1]; n {
	case '(':
		p.i += 2
		p.nested(')')
		w.WriteString("…")
	case '{':
		p.i += 2
		for p.i < len(p.rs) && p.rs[p.i] != '}' {
			if p.rs[p.i] == '$' {
				p.dollar(w) // ${x:-$(…)}
			} else if p.rs[p.i] == '`' {
				p.i++
				p.nested('`')
			}
			p.i++
		}
	}
}

func isSetting(w string) bool {
	n, _, ok := strings.Cut(w, "=")
	if !ok || n == "" {
		return false
	}
	for i, r := range n {
		if r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}

func lead(words []string) bool {
	for _, w := range words[:len(words)-1] {
		if !isSetting(w) {
			return false
		}
	}
	return true
}

func startsVague(words []string) bool {
	for _, w := range words {
		if !isSetting(w) {
			return strings.ContainsAny(w, "$…*?[~{")
		}
	}
	return true
}

// carriers start the program that is named in their own words.
var carriers = []string{"sudo", "doas", "env", "nohup", "time", "nice", "ionice", "timeout", "xargs", "command", "exec", "builtin", "stdbuf", "setsid", "watch", "find", "busybox", "chroot", "flock", "parallel", "eval", "then", "do", "else", "if", "while", "until", "!", "strace", "unbuffer"}
var shells = []string{"sh", "bash", "zsh", "dash", "ash", "ksh", "fish", "eval"}

func (p *parser) add(words []string, vague bool) {
	for len(words) > 0 && isSetting(words[0]) {
		words = words[1:]
		p.plain = false // a setting such as PATH= or LD_PRELOAD= changes what runs
	}
	if len(words) == 0 {
		return
	}
	p.out = append(p.out, Command{Words: words, Vague: vague})
	name := path.Base(strings.ReplaceAll(words[0], "\\", "/"))
	if len(p.out) > 200 {
		p.plain = false
		return
	}
	if slices.Contains(shells, name) {
		p.plain = p.plain && len(words) == 2 && !strings.HasPrefix(words[1], "-")
		for _, w := range words[1:] {
			if strings.ContainsAny(w, " \t\n;|&$`") || name == "eval" || strings.HasPrefix(words[1], "-") {
				q := parser{rs: []rune(w), deep: p.deep + 1}
				if q.deep < 6 {
					q.run(0)
					p.out = append(p.out, q.out...)
				}
			}
		}
		if name == "eval" && len(words) > 1 {
			q := parser{rs: []rune(strings.Join(words[1:], " ")), deep: p.deep + 1}
			if q.deep < 6 {
				q.run(0)
				p.out = append(p.out, q.out...)
			}
		}
		return
	}
	if slices.Contains(carriers, name) {
		p.plain = false
		for i := 1; i < len(words); i++ {
			p.out = append(p.out, Command{Words: words[i:], Vague: vague})
		}
	}
}
