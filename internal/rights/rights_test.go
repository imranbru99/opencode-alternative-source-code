package rights

import (
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestCommandsAreTakenApart(t *testing.T) {
	for in, want := range map[string]string{
		"go test ./...":              "go test ./... | plain",
		`go test -run 'A|B; rm' ./x`: "go test -run A|B; rm ./x | plain",
		"go test ./...; rm -rf /":    "go test ./... | rm -rf /",
		"go test && rm x":            "go test | rm x",
		"go test\nrm x":              "go test | rm x",
		"go test\rrm x":              "go test | rm x",
		"go test & rm x":             "go test | rm x",
		"go test | tee x":            "go test | tee x",
		"echo $(rm x)":               "rm x | echo $…",
		"echo `rm x`":                "rm x | echo …",
		`echo "a $(rm x) b"`:         "rm x | echo a $… b",
		"echo ${A:-$(rm x)}":         "rm x | echo $$…",
		"cat <(rm x)":                "rm x | cat …",
		"(cd a; rm x)":               "cd a | rm x",
		"{ rm x; }":                  "rm x",
		"PATH=. go test":             "go test",
		`sh -c "rm x"`:               "sh -c rm x | -c | rm x",
		`bash -lc 'cd a && rm x'`:    "bash -lc cd a && rm x | -lc | cd a | rm x",
		"env A=1 rm x":               "env A=1 rm x | A=1 rm x | rm x | x",
		"find . -exec rm {} \\;":     "find . -exec rm {} ; | . -exec rm {} ; | -exec rm {} ; | rm {} ; | {} ; | ;",
		"go test > /etc/x":           "go test > /etc/x",
		"r\\m x":                     "rm x | plain",
		`r"m" x`:                     "rm x | plain",
		"go test # rm":               "go test",
		"$X y":                       "$X y",
		"":                           "",
	} {
		l := Parse(in)
		got := []string{}
		for _, c := range l.Commands {
			got = append(got, strings.Join(c.Words, " "))
		}
		if l.Plain {
			got = append(got, "plain")
		}
		if g := strings.Join(got, " | "); g != want {
			t.Errorf("Parse(%q)\n  got %s\n want %s", in, g, want)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"a $(b `c`)", "'", `"${`, "((((", "sh -c 'sh -c \"a;b\"'"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		l := Parse(s)
		if !l.Plain {
			return
		}
		out, quote := strings.Builder{}, rune(0) // outside of quotes a plain line has nothing the shell acts on
		for i, r := range s {
			switch {
			case quote == 0 && i > 0 && s[i-1] == '\\':
			case quote == 0 && (r == '"' || r == '\''):
				quote = r
			case r == quote:
				quote = 0
			case quote == 0:
				out.WriteRune(r)
			}
		}
		if !strings.Contains(s, "\\") && strings.ContainsAny(out.String(), ";&|<>()$`\n\r*?") {
			t.Fatalf("%q was called plain", s)
		}
	})
}

func book(rules ...Rule) Book { return Book{Project: rules, Trusted: true} }

func TestCommandRights(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("there every command is asked about")
	}
	b := book(Rule{Run, "go test *", "always", ""}, Rule{Run, "git status", "always", ""}, Rule{Run, "rm *", "never", ""}, Rule{Run, "git push *", "never", ""})
	for line, want := range map[string]Say{
		"go test ./...":                Always,
		"go test":                      Always,
		"git status":                   Always,
		"git status --short":           Ask,
		"go vet":                       Ask,
		"go test; ls":                  Ask,
		"go test ./... && curl x":      Ask,
		"go test ./... && git status":  Ask, // each alone may run, together they are asked about, as the docs say
		"go test $(curl x)":            Ask,
		"go test `curl x`":             Ask,
		"go test\ncurl x":              Ask,
		"go test > main.go":            Ask,
		"PATH=. go test":               Ask,
		"go test $X":                   Ask,
		"go test *":                    Ask,
		"./go test":                    Ask,
		"rm x":                         Never,
		"rm":                           Never,
		"/bin/rm x":                    Never,
		"RM x":                         Never,
		"r\\m x":                       Never,
		"'rm' x":                       Never,
		"go test && rm x":              Never,
		"go test\nrm x":                Never,
		"go test $(rm x)":              Never,
		"sudo rm x":                    Never,
		"ls | xargs rm":                Never,
		"find . -exec rm {} ;":         Never,
		"sh -c 'rm x'":                 Never,
		"bash -c \"sh -c 'rm x'\"":     Never,
		"eval rm x":                    Never,
		"if true; then rm x; fi":       Never,
		"git push":                     Never,
		"git -C . push --force origin": Never,
		"echo rm":                      Ask,
	} {
		if got := b.Command(line); got.Say != want {
			t.Errorf("%q: %v, want %v", line, got, want)
		}
	}
}

func TestPathRights(t *testing.T) {
	b := book(Rule{Edit, "docs/", "always", ""}, Rule{Edit, "docs/legal/**", "never", ""}, Rule{Read, "**", "always", ""}, Rule{Read, "private/**", "never", ""}, Rule{Edit, "*.lock", "never", ""}, Rule{Edit, "**/.git/**", "always", ""}, Rule{Edit, "greenbar.json", "always", ""})
	for _, c := range []struct {
		tool, p string
		want    Say
	}{
		{Read, "main.go", Always}, {Read, ".env", Ask}, {Read, "sub/.ENV", Ask}, {Read, ".env.example", Always}, {Read, "private/a", Never}, {Read, "PRIVATE/a", Never}, {Read, ".git/config", Never}, {Read, "sub/.git/config", Never},
		{Edit, "main.go", Ask}, {Edit, "docs/a.md", Always}, {Edit, "DOCS/a.md", Ask}, {Edit, "docs/legal/a", Never}, {Edit, "docs/Legal/a", Never}, {Edit, "a/b/yarn.lock", Never}, {Edit, ".git/hooks/x", Never}, {Edit, "greenbar.json", Never}, {Edit, "Greenbar.JSON", Never}, {Edit, "docs/greenbar.json", Never},
	} {
		if got := b.Path(c.tool, c.p); got.Say != c.want {
			t.Errorf("%s %s: %v, want %v", c.tool, c.p, got, c.want)
		}
	}
}

func TestAProjectCannotLoosenBeforeItIsTrusted(t *testing.T) {
	b := Book{Project: []Rule{{Run, "*", "always", ""}, {Edit, "**", "always", ""}, {Read, "x/**", "never", ""}}}
	if a := b.Command("curl x"); a.Say != Ask || !strings.Contains(a.String(), "not trusted") {
		t.Error(a)
	}
	if b.Path(Edit, "a").Say != Ask || b.Path(Read, "x/a").Say != Never {
		t.Error("the strict rules must hold and the others not")
	}
	b.Own = []Rule{{Edit, "tmp/**", "never", ""}}
	b.Trusted = true
	if b.Path(Edit, "tmp/a").Say != Never || b.Path(Edit, "a").Say != Always {
		t.Error("a trusted project must not undo a never of the developer")
	}
}

func TestATeamCanOnlyTighten(t *testing.T) {
	b := book(Rule{Run, "go *", "always", ""}, Rule{Edit, "infra/**", "never", ""})
	b.Team = []Rule{{Run, "*", "always", ""}, {Edit, "**", "always", ""}, {Edit, "infra/**", "ask", ""}, {Run, "go run *", "ask", ""}, {Read, "clients/**", "never", ""}}
	if b.Command("curl x").Say != Ask || b.Path(Edit, "a").Say != Ask || b.Path(Edit, "infra/a").Say != Never {
		t.Error("the team has loosened something")
	}
	if runtime.GOOS != "windows" && (b.Command("go test").Say != Always || b.Command("go run x").Say != Ask) {
		t.Error("the team must be able to ask for a question")
	}
	if b.Path(Read, "Clients/a").Say != Never {
		t.Error("the team must be able to forbid")
	}
}

func TestFileIsReadStrictly(t *testing.T) {
	for _, s := range []string{`{"rihgts":[]}`, `{"rights":[{"tool":"run","match":"*","say":"alway"}]}`, `{"rights":[{"tool":"shell","match":"*","say":"ask"}]}`, `{"rights":[{"tool":"read","match":"[","say":"never"}]}`, `{} {}`, `[]`} {
		if _, err := ParseFile([]byte(s)); err == nil {
			t.Errorf("%s was accepted", s)
		}
	}
	f, err := ParseFile([]byte(`{"rights":[{"tool":"run","match":"go test *","say":"always"}]}`))
	if err != nil || !f.Loosens() || slices.ContainsFunc(f.Rights, func(r Rule) bool { return r.Tool != Run }) {
		t.Error(f, err)
	}
}
