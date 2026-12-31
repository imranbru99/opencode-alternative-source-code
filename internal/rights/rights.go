// Package rights decides what the program may do: read, edit, run.
//
// Three hands can write rules. The developer writes them into the folder of the
// program at home, a project carries them in greenbar.json, and a team sends some
// from its server. Rules of a project count in full only after the developer has
// trusted that very text. Rules of a team can only make things stricter.
package rights

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"runtime"
	"slices"
	"strings"

	"github.com/imranbru99/opencode-alternative-source-code/internal/folder"
)

// Say is the answer of a rule. A larger one is stricter.
type Say int

// The three answers.
const (
	Always Say = iota + 1
	Ask
	Never
)

func (s Say) String() string { return [...]string{"?", "always", "ask", "never"}[s] }

// Kind of an action.
const (
	Read = "read"
	Edit = "edit"
	Run  = "run"
)

// Rule says what holds for paths or commands that look like Match.
type Rule struct {
	Tool  string `json:"tool"`
	Match string `json:"match"`
	Say   string `json:"say"`
	Note  string `json:"note,omitempty"`
}

func (r Rule) say() Say {
	switch r.Say {
	case "always":
		return Always
	case "never":
		return Never
	}
	return Ask
}

// Check reports what is wrong with a rule.
func (r Rule) Check() error {
	if !slices.Contains([]string{Read, Edit, Run}, r.Tool) {
		return fmt.Errorf("the tool must be read, edit or run, not %q", r.Tool)
	}
	if !slices.Contains([]string{"always", "ask", "never"}, r.Say) {
		return fmt.Errorf("a rule says always, ask or never, not %q", r.Say)
	}
	if strings.TrimSpace(r.Match) == "" || len(r.Match) > 300 {
		return errors.New("a rule needs a pattern of at most 300 characters")
	}
	if r.Tool != Run {
		for _, p := range strings.Split(r.Match, "/") {
			if _, err := path.Match(p, "x"); err != nil {
				return fmt.Errorf("the pattern %q cannot be read", r.Match)
			}
		}
	}
	return nil
}

// File is the content of greenbar.json.
type File struct {
	Rights []Rule   `json:"rights"`
	Notes  []string `json:"notes,omitempty"` // files with notes for the model, besides GREENBAR.md
}

// ParseFile reads greenbar.json strictly: a rule with a typing mistake must not be passed over in silence.
func ParseFile(b []byte) (File, error) {
	var f File
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&f); err != nil {
		return File{}, fmt.Errorf("greenbar.json cannot be read: %w", err)
	}
	if d.More() {
		return File{}, errors.New("greenbar.json holds more than one object")
	}
	if len(f.Rights) > 500 {
		return File{}, errors.New("greenbar.json holds more than 500 rules")
	}
	for i, r := range f.Rights {
		if err := r.Check(); err != nil {
			return File{}, fmt.Errorf("greenbar.json, rule %d: %w", i+1, err)
		}
	}
	return f, nil
}

// Loosens reports whether the file asks for something without a question.
func (f File) Loosens() bool {
	return slices.ContainsFunc(f.Rights, func(r Rule) bool { return r.say() == Always })
}

// Basic are the rules that hold when nobody wrote others.
var Basic = []Rule{
	{Read, "**", "always", "files of the project"},
	{Edit, "**", "ask", ""},
	{Run, "*", "ask", ""},
	{Read, ".env", "ask", "may hold secrets"},
	{Read, ".env.*", "ask", "may hold secrets"},
	{Read, "*.pem", "ask", "may hold a key"},
	{Read, "*.key", "ask", "may hold a key"},
	{Read, "*.p12", "ask", "may hold a key"},
	{Read, "*.pfx", "ask", "may hold a key"},
	{Read, "id_rsa*", "ask", "may hold a key"},
	{Read, "id_ed25519*", "ask", "may hold a key"},
	{Read, ".netrc", "ask", "may hold passwords"},
	{Read, ".npmrc", "ask", "may hold a token"},
	{Read, "credentials*", "ask", "may hold passwords"},
	{Read, "secrets.*", "ask", "may hold secrets"},
	{Read, ".env.example", "always", "an example"},
}

// floor holds whatever anybody writes: these files decide what the program may do.
var floor = []Rule{
	{Read, "**/.git/**", "never", "belongs to git; use a git command"},
	{Edit, "**/.git/**", "never", "belongs to git"},
	{Edit, "greenbar.json", "never", "decides about rights; change it by hand"},
}

// Book is the set of rules in force.
type Book struct {
	Own     []Rule // from the home of the developer
	Project []Rule // from greenbar.json
	Trusted bool   // the developer has agreed to exactly these project rules
	Team    []Rule // from the server; only ask and never count
}

// Answer is a decision with its reason.
type Answer struct {
	Say  Say
	From string // built in, own, project, team
	Rule Rule
	Note string
}

func (a Answer) String() string {
	s := a.Say.String()
	if a.Rule.Match != "" {
		s += fmt.Sprintf(" (%s rule: %s %s)", a.From, a.Rule.Tool, a.Rule.Match)
	}
	if a.Note != "" {
		s += ", " + a.Note
	}
	return s
}

// Path decides about reading or editing a file. The path must be the real one, relative to the project.
func (b Book) Path(tool, p string) Answer {
	return b.decide(tool, func(r Rule) bool {
		m := r.Match
		if strings.HasSuffix(m, "/") {
			m += "**"
		}
		m = strings.TrimPrefix(m, "./")
		if !strings.Contains(m, "/") && m != "**" {
			m = "**/" + m
		}
		// stricter rules hold for .ENV as well, because some systems see one file in both names
		return folder.Match(m, p, r.say() != Always)
	}, "")
}

// Command decides about a line for the shell.
func (b Book) Command(line string) Answer {
	l := Parse(line)
	if runtime.GOOS == "windows" {
		l.Plain = false // cmd.exe has other rules for quotes than those known here
	}
	hit := func(r Rule) bool {
		pat := strings.Fields(r.Match)
		if len(pat) == 0 {
			return false
		}
		if r.say() == Always {
			return l.Plain && wordsMatch(pat, l.Commands[0].Words, false)
		}
		if r.Match == "*" || strings.Join(strings.Fields(line), " ") == strings.Join(pat, " ") {
			return true
		}
		for _, c := range l.Commands {
			if wordsMatch(pat, c.Words, true) {
				return true
			}
		}
		return false
	}
	note := ""
	if !l.Plain {
		note = "more than one program, or parts that only the shell fills in"
	}
	return b.decide(Run, hit, note)
}

// wordsMatch compares words with a pattern. A star as the last word stands for any rest, also none.
// Strict rules see /bin/rm as rm, and find the words of a pattern when options stand between them.
func wordsMatch(pat, words []string, strict bool) bool {
	if len(words) == 0 {
		return false
	}
	if len(pat) == 1 && pat[0] == "*" {
		return true
	}
	name := words[0]
	if strict {
		name = strings.TrimSuffix(strings.ToLower(path.Base(strings.ReplaceAll(name, "\\", "/"))), ".exe")
		if !one(strings.ToLower(pat[0]), name) && !one(pat[0], words[0]) {
			return false
		}
	} else if !one(pat[0], name) {
		return false
	}
	pat, words = pat[1:], words[1:]
	if !strict {
		for i, p := range pat {
			if p == "*" && i == len(pat)-1 {
				return true
			}
			if i >= len(words) || !one(p, words[i]) {
				return false
			}
		}
		return len(words) == len(pat)
	}
	// git push must also be found in git -C . push --force
	for _, p := range pat {
		if p == "*" {
			continue
		}
		i := slices.IndexFunc(words, func(w string) bool { return one(p, w) })
		if i < 0 {
			return false
		}
		words = words[i+1:]
	}
	return true
}

func one(pat, w string) bool {
	if pat == w {
		return true
	}
	if !strings.Contains(pat, "*") {
		return false
	}
	parts := strings.Split(pat, "*")
	if !strings.HasPrefix(w, parts[0]) || !strings.HasSuffix(w, parts[len(parts)-1]) || len(w) < len(parts[0])+len(parts[len(parts)-1]) {
		return false
	}
	w = w[len(parts[0]) : len(w)-len(parts[len(parts)-1])]
	for _, m := range parts[1 : len(parts)-1] {
		i := strings.Index(w, m)
		if i < 0 {
			return false
		}
		w = w[i+len(m):]
	}
	return true
}

func (b Book) decide(tool string, hit func(Rule) bool, note string) Answer {
	for _, r := range floor {
		if r.Tool == tool && hit(r) {
			return Answer{Never, "built-in", r, r.Note}
		}
	}
	a := Answer{Say: Ask, Note: note}
	look := func(rs []Rule, from string, weak bool) bool {
		for _, r := range rs {
			if r.Tool != tool || !hit(r) {
				continue
			}
			x := Answer{r.say(), from, r, r.Note}
			if x.Say == Always && a.From == "built-in" && a.Say == Ask && from != "built-in" && tool != Run && (r.Match == "**" || r.Match == "*") && a.Rule.Match != "**" {
				continue // everything is allowed does not mean the keys: they must be named
			}
			if x.Say == Never {
				a = x
				return true // a never is never outvoted
			}
			if x.Say == Always && weak {
				x.Say, x.Note = max(Ask, a.Say), "greenbar.json is not trusted yet"
			}
			if x.Note == "" {
				x.Note = note
			}
			a = x
		}
		return false
	}
	if look(Basic, "built-in", false) || look(b.Own, "own", false) || look(b.Project, "project", !b.Trusted) {
		return a
	}
	for _, r := range b.Team {
		if r.Tool == tool && r.say() > a.Say && hit(r) {
			a = Answer{r.say(), "team", r, r.Note}
		}
	}
	return a
}
