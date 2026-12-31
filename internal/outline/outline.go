// Package outline finds its way through source code without a language model:
// what a file declares, where a word stands, and where a name is used.
package outline

import (
	"context"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/imranbru99/opencode-alternative-source-code/internal/folder"
	"github.com/imranbru99/opencode-alternative-source-code/internal/plain"
)

// Symbol is one declaration.
type Symbol struct {
	Line int
	Kind string // function, method, type, constant, variable, class, heading …
	Name string
	Sign string // the line that declares it, shortened
	Deep int
}

// Of returns the declarations of a file in order. Exact says that a real parser
// has read it; other languages are read line by line with simple rules.
func Of(p, text string) (out []Symbol, exact bool) {
	if strings.HasSuffix(p, ".go") {
		if s, ok := goFile(text); ok {
			return s, true
		}
	}
	return byRules(p, text), false
}

func goFile(text string) ([]Symbol, bool) {
	set := token.NewFileSet()
	f, err := parser.ParseFile(set, "", text, parser.SkipObjectResolution)
	if f == nil || err != nil && len(f.Decls) == 0 {
		return nil, false
	}
	lines := strings.Split(text, "\n")
	var out []Symbol
	add := func(pos token.Pos, kind, name string, deep int) {
		n := set.PositionFor(pos, false).Line // without //line comments, which could point anywhere
		s := Symbol{Line: n, Kind: kind, Name: name, Deep: deep}
		if n > 0 && n <= len(lines) {
			s.Sign = sign(lines[n-1])
		}
		out = append(out, s)
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			kind, name := "function", d.Name.Name
			if d.Recv != nil && len(d.Recv.List) > 0 {
				kind, name = "method", receiver(d.Recv.List[0].Type)+"."+name
			}
			add(d.Name.Pos(), kind, name, 0)
		case *ast.GenDecl:
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					add(s.Name.Pos(), "type", s.Name.Name, 0)
					if i, ok := s.Type.(*ast.InterfaceType); ok && i.Methods != nil {
						for _, m := range i.Methods.List {
							for _, n := range m.Names {
								add(n.Pos(), "method", s.Name.Name+"."+n.Name, 1)
							}
						}
					}
				case *ast.ValueSpec:
					kind := "variable"
					if d.Tok == token.CONST {
						kind = "constant"
					}
					for _, n := range s.Names {
						if n.Name != "_" {
							add(n.Pos(), kind, n.Name, 0)
						}
					}
				}
			}
		}
	}
	return out, true
}

func receiver(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.StarExpr:
		return receiver(e.X)
	case *ast.Ident:
		return e.Name
	case *ast.IndexExpr:
		return receiver(e.X)
	case *ast.IndexListExpr:
		return receiver(e.X)
	}
	return "?"
}

func sign(l string) string {
	l = strings.TrimSpace(strings.TrimRight(l, "\r"))
	l = strings.TrimRight(strings.TrimSuffix(l, "{"), " ")
	return plain.Cut(plain.Line(l), 160)
}

type rule struct {
	kind string
	re   *regexp.Regexp // the first group is the name
}

func r(kind, re string) rule { return rule{kind, regexp.MustCompile(re)} }

var (
	script = []rule{
		r("class", `^\s*(?:export\s+)?(?:default\s+)?(?:abstract\s+)?class\s+([\w$]+)`), r("type", `^\s*(?:export\s+)?(?:declare\s+)?(?:interface|enum|type)\s+([\w$]+)`),
		r("function", `^\s*(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s*\*?\s*([\w$]+)`), r("function", `^\s*(?:export\s+)?(?:const|let|var)\s+([\w$]+)\s*(?::[^=]+)?=\s*(?:async\s*)?(?:\([^)]*\)|[\w$]+)\s*(?::[^=]+)?=>`),
		r("constant", `^(?:export\s+)?const\s+([\w$]+)`), r("method", `^\s+(?:public\s+|private\s+|protected\s+|static\s+|async\s+|get\s+|set\s+|#)*([\w$]+)\s*\([^)]*\)\s*(?::\s*[^{]+)?\{\s*$`),
	}
	cee = []rule{
		r("type", `^\s*(?:(?:public|private|protected|internal|static|final|abstract|sealed|partial|data|open|export|typedef)\s+)*(?:class|interface|enum|struct|record|namespace|union|object|trait|protocol|extension)\s+(?:class\s+)?([\w.]+)`),
		r("function", `^\s*(?:(?:public|private|protected|internal|static|final|abstract|override|virtual|inline|async|suspend|open|extern|const|unsafe)\s+)*(?:fun|func)\s+(?:<[^>]*>\s*)?(?:[\w<>]+\.)?(\w+)\s*[(<]`),
		r("function", `^\s*(?:(?:public|private|protected|internal|static|final|abstract|override|virtual|inline|async|extern|const|unsigned|synchronized)\s+)*[\w:<>\[\],.?*&]+(?:\s*[*&]+\s*|\s+)([\w:~]+)\s*\([^;=]*\)\s*(?:const\s*)?(?:throws\s+[\w., ]+)?\{?\s*$`),
	}
	langs = map[string][]rule{
		".py":    {r("class", `^\s*class\s+(\w+)`), r("function", `^\s*(?:async\s+)?def\s+(\w+)`), r("constant", `^([A-Z][A-Z0-9_]+)\s*(?::[^=]+)?=`)},
		".rs":    {r("type", `^\s*(?:pub(?:\([^)]*\))?\s+)?(?:struct|enum|trait|union|type|mod)\s+(\w+)`), r("type", `^\s*impl(?:<[^>]*>)?\s+(.+?)\s*\{`), r("function", `^\s*(?:pub(?:\([^)]*\))?\s+)?(?:const\s+|async\s+|unsafe\s+|extern\s+"[^"]*"\s+)*fn\s+(\w+)`), r("constant", `^\s*(?:pub(?:\([^)]*\))?\s+)?(?:const|static)\s+(?:mut\s+)?(\w+)\s*:`)},
		".rb":    {r("class", `^\s*(?:class|module)\s+([\w:]+)`), r("function", `^\s*def\s+([\w.?!=]+)`)},
		".php":   {r("class", `^\s*(?:abstract\s+|final\s+)?(?:class|interface|trait|enum)\s+(\w+)`), r("function", `^\s*(?:(?:public|private|protected|static|final|abstract)\s+)*function\s+&?(\w+)`)},
		".sh":    {r("function", `^\s*(?:function\s+)?([\w-]+)\s*\(\)\s*\{?`)},
		".md":    {r("heading", `^#{1,6}\s+(.+?)\s*#*\s*$`)},
		".sql":   {r("table", "(?i)^\\s*create\\s+(?:or\\s+replace\\s+)?(?:table|view|index|function|trigger)\\s+(?:if\\s+not\\s+exists\\s+)?[`\"]?([\\w.]+)")},
		".css":   {r("rule", `^([^\s@{}][^{}]*?)\s*\{`)},
		".yaml":  {r("key", `^([\w.-]+):`)},
		".toml":  {r("table", `^\[+([^\]]+)\]+`)},
		".lua":   {r("function", `^\s*(?:local\s+)?function\s+([\w.:]+)`)},
		".ex":    {r("type", `^\s*defmodule\s+([\w.]+)`), r("function", `^\s*defp?\s+([\w?!]+)`)},
		".proto": {r("type", `^\s*(?:message|service|enum)\s+(\w+)`), r("function", `^\s*rpc\s+(\w+)`)},
	}
	alias = map[string]string{".yml": ".yaml", ".bash": ".sh", ".zsh": ".sh", ".exs": ".ex", ".markdown": ".md", ".scss": ".css", ".pyi": ".py"}
	words = []string{"if", "for", "while", "switch", "catch", "return", "else", "do", "try", "new", "throw", "function", "sizeof", "await", "case", "using", "lock", "foreach", "elif", "with"}
)

func rules(p string) []rule {
	ext := strings.ToLower(path.Ext(p))
	if a, ok := alias[ext]; ok {
		ext = a
	}
	switch ext {
	case ".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx", ".vue", ".svelte":
		return script
	case ".c", ".h", ".cc", ".cpp", ".hpp", ".cs", ".java", ".kt", ".swift", ".go", ".scala", ".dart", ".m":
		return cee
	}
	return langs[ext]
}

func byRules(p, text string) []Symbol {
	rs := rules(p)
	if rs == nil {
		return nil
	}
	var out []Symbol
	fence := false
	for i, l := range strings.Split(text, "\n") {
		l = strings.TrimRight(l, "\r")
		if strings.HasSuffix(strings.ToLower(p), ".md") && strings.HasPrefix(strings.TrimSpace(l), "```") {
			fence = !fence
		}
		if fence || len(l) > 2000 {
			continue
		}
		for _, x := range rs {
			m := x.re.FindStringSubmatch(l)
			if m == nil || (x.kind == "function" || x.kind == "method") && slices.Contains(words, m[1]) && !(m[1] == "new" && langs[path.Ext(p)] != nil) || strings.HasPrefix(strings.TrimSpace(l), "return ") {
				continue
			}
			deep := (len(l) - len(strings.TrimLeft(l, " \t")))
			if strings.HasPrefix(l, "\t") {
				deep *= 4
			}
			deep /= 4
			if x.kind == "heading" {
				deep = strings.IndexFunc(l, func(r rune) bool { return r != '#' }) - 1
			}
			out = append(out, Symbol{Line: i + 1, Kind: x.kind, Name: plain.Line(m[1]), Sign: sign(l), Deep: min(deep, 5)})
			break
		}
	}
	return out
}

// Hit is one line that was found.
type Hit struct {
	Path     string
	Line     int
	Text     string // safe for showing, without blanks in front
	From, To int    // the match in Text
	Def      bool   // the line declares the name
}

// Allow decides whether a file may be read without a question.
type Allow func(p string) bool

// Search looks for a text without regard to case. More says that there was more than most.
func Search(ctx context.Context, f *folder.Folder, dir, what string, most int, allow Allow) (out []Hit, more bool, err error) {
	return scan(ctx, f, dir, most, allow, func(p, text string) []Hit {
		if a, _ := plain.Find(text, what); a < 0 {
			return nil
		}
		var hs []Hit
		for i, l := range strings.Split(text, "\n") {
			if a, b := plain.Find(l, what); a >= 0 {
				hs = append(hs, hit(p, i+1, l, a, b))
			}
		}
		return hs
	})
}

func hit(p string, n int, l string, a, b int) Hit {
	l = strings.TrimRight(l, "\r")
	b = min(b, len(l))
	a = min(a, b)
	trim := len(l) - len(strings.TrimLeft(l, " \t"))
	if trim > a {
		trim = a
	}
	if a-trim > 120 { // the match counts more than the beginning of a very long line
		trim = a - 60
		for trim < a && !utf8.RuneStart(l[trim]) {
			trim++
		}
	}
	end := len(l)
	if end-b > 160 {
		end = b + 160
		for end > b && !utf8.RuneStart(l[end]) {
			end--
		}
	}
	x, y, z := plain.Line(l[trim:a]), plain.Line(l[a:b]), plain.Line(l[b:end])
	return Hit{Path: p, Line: n, Text: x + y + z, From: len(x), To: len(x) + len(y)}
}

func scan(ctx context.Context, f *folder.Folder, dir string, most int, allow Allow, look func(p, text string) []Hit) (out []Hit, more bool, err error) {
	files, more, err := f.List(dir)
	if err != nil {
		return nil, false, err
	}
	for _, e := range files {
		if err := ctx.Err(); err != nil {
			return out, true, err
		}
		if e.Size > folder.MaxFile || !allow(e.Path) {
			continue
		}
		text, _, err := f.Read(e.Path)
		if err != nil {
			continue // not text, or gone since the list was made
		}
		for _, h := range look(e.Path, text) {
			if len(out) >= most {
				return out, true, nil
			}
			out = append(out, h)
		}
	}
	return out, more, nil
}

func isWord(r rune) bool { return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// Uses finds the places where a name stands as a whole word. In Go files, comments
// and texts in quotes do not count. Declarations come first.
func Uses(ctx context.Context, f *folder.Folder, name string, most int, allow Allow) (out []Hit, more bool, err error) {
	short := name[strings.LastIndexByte(name, '.')+1:]
	out, more, err = scan(ctx, f, ".", most, allow, func(p, text string) []Hit {
		if !strings.Contains(text, short) {
			return nil
		}
		defs := map[int]bool{}
		sy, _ := Of(p, text)
		for _, s := range sy {
			if s.Name == name || s.Name[strings.LastIndexByte(s.Name, '.')+1:] == short {
				defs[s.Line] = true
			}
		}
		if strings.HasSuffix(p, ".go") {
			return goUses(p, text, short, defs)
		}
		var hs []Hit
		for i, l := range strings.Split(text, "\n") {
			for at := 0; ; {
				j := strings.Index(l[at:], short)
				if j < 0 {
					break
				}
				a, b := at+j, at+j+len(short)
				before, _ := utf8.DecodeLastRuneInString(l[:a])
				after, _ := utf8.DecodeRuneInString(l[b:])
				if (a == 0 || !isWord(before)) && (b == len(l) || !isWord(after)) {
					h := hit(p, i+1, l, a, b)
					h.Def = defs[i+1]
					hs = append(hs, h)
					break
				}
				at = b
			}
		}
		return hs
	})
	slices.SortStableFunc(out, func(a, b Hit) int {
		if a.Def == b.Def {
			return 0
		}
		if a.Def {
			return -1
		}
		return 1
	})
	return out, more, err
}

func goUses(p, text, name string, defs map[int]bool) (hs []Hit) {
	set := token.NewFileSet()
	file := set.AddFile("", set.Base(), len(text))
	var s scanner.Scanner
	s.Init(file, []byte(text), nil, 0)
	lines := strings.Split(text, "\n")
	last := 0
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			return hs
		}
		if tok != token.IDENT || lit != name {
			continue
		}
		at := set.PositionFor(pos, false)
		if at.Line == last || at.Line > len(lines) {
			continue
		}
		last = at.Line
		h := hit(p, at.Line, lines[at.Line-1], at.Column-1, at.Column-1+len(name))
		h.Def = defs[at.Line]
		hs = append(hs, h)
	}
}
