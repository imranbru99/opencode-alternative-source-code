package outline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imranbru99/opencode-alternative-source-code/internal/folder"
)

func names(ss []Symbol) string {
	out := []string{}
	for _, s := range ss {
		out = append(out, fmt.Sprintf("%d %s %s", s.Line, s.Kind, s.Name))
	}
	return strings.Join(out, ", ")
}

func TestOutlines(t *testing.T) {
	for _, c := range [][3]string{
		{"a.go", "package a\n//line other.go:900\ntype T[K any] struct{}\nfunc (t *T[K]) Go() {}\nfunc Run() {}\nconst A, B = 1, 2\nvar _ = 1\ntype I interface{ Do() }\n", "3 type T, 4 method T.Go, 5 function Run, 6 constant A, 6 constant B, 8 type I, 8 method I.Do"},
		{"a.go", "package a\nfunc Good() {}\nfunc Bad( {\n", "2 function Good, 3 function Bad"},
		{"a.py", "class Tide:\n    def next(self):\n        if x:\n            pass\nasync def main():\n", "1 class Tide, 2 function next, 5 function main"},
		{"a.ts", "export class Board {\n  draw(x: number): void {\n    if (x) {\n    }\n  }\n}\nexport const next = (a) => a\nfunction old() {}\n", "1 class Board, 2 method draw, 7 function next, 8 function old"},
		{"A.java", "public class Pier {\n  private static int find(int a) {\n    return find(a);\n  }\n}\n", "1 type Pier, 2 function find"},
		{"a.rs", "pub struct Tide;\nimpl Tide {\n    pub fn new() -> Self {\n", "1 type Tide, 2 type Tide, 3 function new"},
		{"r.md", "# One\n```\n# not\n```\n### Two ##\n", "1 heading One, 5 heading Two"},
		{"x.unknown", "class A", ""},
	} {
		s, _ := Of(c[0], c[1])
		if got := names(s); got != c[2] {
			t.Errorf("%s\n got %s\nwant %s", c[0], got, c[2])
		}
	}
}

func TestSearchAndUses(t *testing.T) {
	dir := t.TempDir()
	for p, s := range map[string]string{
		"a.go":   "package a\n\n// Next is told here\nfunc Next() int { return 1 }\n",
		"b.go":   "package a\n\nvar text = \"Next\"\nvar x = Next() + Next()\nvar NextOne = 2\n",
		"c.py":   "def Next():\n    return NextOne\nprint(Next())\n",
		"d.txt":  "İİİ İstanbul NEXT stop \x1b[31m\n",
		".env":   "NEXT=1\n",
		"e.long": strings.Repeat("潮", 3000) + "next" + strings.Repeat("汐", 3000),
	} {
		if err := os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f, err := folder.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	allow := func(p string) bool { return p != ".env" }
	hs, more, err := Uses(context.Background(), f, "Next", 100, allow)
	got := []string{}
	for _, h := range hs {
		got = append(got, fmt.Sprintf("%s:%d:%v", h.Path, h.Line, h.Def))
	}
	if g := strings.Join(got, " "); err != nil || more || g != "a.go:4:true c.py:1:true b.go:4:false c.py:3:false" {
		t.Errorf("%s %v", g, err)
	}
	hs, _, _ = Search(context.Background(), f, ".", "next", 100, allow)
	for _, h := range hs {
		if strings.ContainsRune(h.Text, 0x1b) || !strings.EqualFold(h.Text[h.From:h.To], "next") {
			t.Errorf("%+v", h)
		}
		if h.Path == ".env" {
			t.Error("a file that needs a question was searched")
		}
	}
	if len(hs) != 10 {
		t.Errorf("%d hits", len(hs))
	}
	if hs, more, _ := Search(context.Background(), f, ".", "next", 2, allow); len(hs) != 2 || !more {
		t.Error("the limit does not hold")
	}
}
