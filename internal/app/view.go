package app

import (
	"strings"

	"github.com/imranbru99/opencode-alternative-source-code/internal/change"
)

// row is one line of a difference as a page shows it.
type row struct {
	Op             string // "+", "-", " ", or "~" where lines are left out
	Old, New       int
	Pre, Mid, Post string
}

type part struct {
	Path, Say string
	Lines     []row
}

type shown struct {
	N                                int64
	Kind, Title, Text, Detail, State string
	At                               int64
	Parts                            []part
	Notes                            []Row
}

func lines(ps []change.Place, a, b int) (out []row) {
	for i, p := range ps {
		if i > 0 {
			out = append(out, row{Op: "~"})
		}
		for _, l := range p.Lines {
			r := row{Op: string(rune(l.Op)), Pre: l.Text}
			if l.From < l.To && l.To <= len(l.Text) {
				r.Pre, r.Mid, r.Post = l.Text[:l.From], l.Text[l.From:l.To], l.Text[l.To:]
			}
			if l.Op != change.Add {
				r.Old = l.A + a
			}
			if l.Op != change.Del {
				r.New = l.B + b
			}
			out = append(out, r)
		}
	}
	return out
}

func text(ls []string) string {
	if len(ls) == 0 {
		return ""
	}
	return strings.Join(ls, "\n") + "\n"
}

// show prepares the entries of a talk for a page.
func show(es, notes []Row) []shown {
	out := []shown{}
	for _, e := range es {
		x := shown{N: e.I("n"), Kind: e.S("kind"), Title: e.S("title"), Text: e.S("text"), Detail: e.S("detail"), State: e.S("state"), At: e.I("at")}
		if strings.HasPrefix(x.Detail, "--- ") {
			ps, err := change.Read(x.Detail)
			for _, p := range ps {
				if err != nil {
					break
				}
				q := part{Path: p.Path()}
				switch {
				case p.Old == "":
					q.Say = "new file"
				case p.New == "":
					q.Say = "deleted"
				}
				for i, h := range p.Hunks {
					if i > 0 {
						q.Lines = append(q.Lines, row{Op: "~"})
					}
					q.Lines = append(q.Lines, lines(change.Diff(text(h.Old), text(h.New), 1<<20), max(0, h.At-1), max(0, h.To-1))...)
				}
				x.Parts = append(x.Parts, q)
			}
		}
		for _, n := range notes {
			if n.I("n") == x.N {
				x.Notes = append(x.Notes, n)
			}
		}
		out = append(out, x)
	}
	return out
}
