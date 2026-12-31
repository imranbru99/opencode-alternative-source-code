package change

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/imranbru99/opencode-alternative-source-code/internal/folder"
)

func randomText(r *rand.Rand) string {
	n := r.IntN(14)
	var b strings.Builder
	for range n {
		b.WriteString([]string{"a", "b", "c", "", "d d", "é潮"}[r.IntN(6)] + "\n")
	}
	s := b.String()
	if r.IntN(3) == 0 {
		s = strings.TrimSuffix(s, "\n")
	}
	return s
}

func TestEveryDifferenceCanBeReadAndApplied(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 30000 {
		a, b := randomText(r), randomText(r)
		u := Unified("x", "x", a, b)
		if a == b {
			if u != "" {
				t.Fatalf("%q: a difference with itself", a)
			}
			continue
		}
		ps, err := Read(u)
		if err != nil || len(ps) != 1 {
			t.Fatalf("%q %q: %v\n%s", a, b, err, u)
		}
		if got, err := ps[0].Apply(a); err != nil || got != b {
			t.Fatalf("%q -> %q gives %q, %v\n%s", a, b, got, err, u)
		}
	}
}

func TestDifferencesAreShort(t *testing.T) {
	a := strings.Repeat("x\ny\nz\n", 200)
	b := strings.Replace(a, "y\n", "Y\n", 1) + "end\n"
	add, del := Count(Diff(a, b, 3))
	if add != 2 || del != 1 {
		t.Errorf("+%d -%d", add, del)
	}
	big := func(s string) string {
		var x strings.Builder
		for i := range 30000 {
			fmt.Fprintf(&x, "%s %d\n", s, i)
		}
		return x.String()
	}
	at := time.Now()
	Diff(big("a"), big("b"), 3)
	if d := time.Since(at); d > 5*time.Second {
		t.Errorf("two large files take %v", d)
	}
	p := Diff("speed := 10\n", "speed := 12\n", 0)[0]
	if l := p.Lines[1]; l.Text[l.From:l.To] != "2" {
		t.Errorf("marked %q", l.Text[l.From:l.To])
	}
}

func TestPatchesThatDoNotFit(t *testing.T) {
	p := "--- a/x\n+++ b/x\n@@ -2,1 +2,1 @@\n-b\n+B\n"
	ps, err := Read(p)
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]string{"a\nb\n": "a\nB\n", "1\n2\n3\nb\n": "1\n2\n3\nB\n", "a\r\nb\r\n": "a\r\nB\r\n", "b\n1\n2\nb\n": "", "a\n": ""} {
		if got, err := ps[0].Apply(text); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v", text, got, err)
		}
	}
	for _, bad := range []string{"", "hello", "--- a/x\n", "--- a/x\n+++ b/x\n", "--- a/x\n+++ b/x\n@@ -1,3 +1,1 @@\n a\n", "--- a/x\n+++ b/y\n@@ -1 +1 @@\n-a\n+b\n", "--- a/x\n+++ b/x\n@@ -1 +1 @@\n?a\n", "--- a/x\n+++ b/x\n@@ -1,999999999999999999999 +1 @@\n", "diff --git a/x b/x\nBinary files a/x and b/x differ\n", p + p} {
		if _, err := Read(bad); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
}

func TestSwap(t *testing.T) {
	if s, err := Swap("a\r\nb\r\n", "a\nb", "a\nc"); err != nil || s != "a\r\nc\r\n" {
		t.Errorf("%q %v", s, err)
	}
	for _, c := range [][2]string{{"aaa", "aa"}, {"a b a", "a"}, {"abc", "x"}, {"abc", ""}} {
		if _, err := Swap(c[0], c[1], "new"); err == nil {
			t.Errorf("%q in %q was replaced", c[1], c[0])
		}
	}
}

func project(t *testing.T) (*Journal, string) {
	t.Helper()
	dir := t.TempDir()
	f, err := folder.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return Open(t.TempDir(), f), f.Path
}

func read(t *testing.T, p ...string) string {
	b, err := os.ReadFile(filepath.Join(p...))
	if errors.Is(err, os.ErrNotExist) {
		return "(none)"
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func write(t *testing.T, s string, p ...string) {
	if err := os.WriteFile(filepath.Join(p...), []byte(s), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestUndoAndRedo(t *testing.T) {
	j, dir := project(t)
	write(t, "one\n", dir, "a")
	write(t, "bye\n", dir, "gone")
	must := func(_ []*Entry, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(j.Make("t", Edit{Path: "a", Old: "one\n", Now: "two\n", Mode: 0o755}))
	must(j.Make("t", Edit{Path: "deep/er/new", New: true, Now: "n"}, Edit{Path: "gone", Off: true, Old: "bye\n", Mode: 0o755}))
	state := func() string { return read(t, dir, "a") + read(t, dir, "deep/er/new") + read(t, dir, "gone") }
	if s := state(); s != "two\nn(none)" {
		t.Fatalf("%q", s)
	}
	must(j.Undo())
	if s := state(); s != "two\n(none)bye\n" {
		t.Fatalf("%q", s)
	}
	must(j.Undo())
	if st, _ := os.Stat(filepath.Join(dir, "a")); state() != "one\n(none)bye\n" || st.Mode().Perm() != 0o755 {
		t.Fatalf("%q %v", state(), st.Mode())
	}
	if _, err := j.Undo(); err == nil {
		t.Fatal("undid nothing")
	}
	must(j.Redo())
	must(j.Redo())
	if s := state(); s != "two\nn(none)" {
		t.Fatalf("%q", s)
	}
	must(j.Undo())
	must(j.Make("t", Edit{Path: "a", Old: "two\n", Now: "three\n", Mode: 0o755}))
	if _, err := j.Redo(); err == nil {
		t.Fatal("made a change again over a new one")
	}
	must(j.Undo())
	must(j.Redo())
	if read(t, dir, "a") != "three\n" {
		t.Fatal("redo after undo")
	}
}

func TestNothingOfOthersIsLost(t *testing.T) {
	j, dir := project(t)
	write(t, "one\n", dir, "a")
	write(t, "one\n", dir, "b")
	if _, err := j.Make("t", Edit{Path: "a", Old: "one\n", Now: "two\n"}, Edit{Path: "b", Old: "old\n", Now: "two\n"}); !errors.As(err, new(ErrChanged)) {
		t.Fatal(err)
	}
	if read(t, dir, "a") != "one\n" {
		t.Fatal("half of a group was made")
	}
	if _, err := j.Make("t", Edit{Path: "a", New: true, Now: "x"}); err == nil {
		t.Fatal("a file was written over as if it were new")
	}
	if _, err := j.Make("t", Edit{Path: "a", Old: "one\n", Now: "two\n"}); err != nil {
		t.Fatal(err)
	}
	write(t, "mine\n", dir, "a")
	if _, err := j.Undo(); !errors.As(err, new(ErrChanged)) || read(t, dir, "a") != "mine\n" {
		t.Fatal(err)
	}
}

func TestACrashLeavesATrueRecord(t *testing.T) {
	j, dir := project(t)
	write(t, "one\n", dir, "a")
	keep := func(s string) string {
		sum, err := j.keep(s)
		if err != nil {
			t.Fatal(err)
		}
		return sum
	}
	e := &Entry{ID: 5, Group: 5, Path: "a", Before: keep("one\n"), After: keep("two\n"), Mode: 0o644}
	if err := j.write(record{Entry: e, Do: "plan"}); err != nil {
		t.Fatal(err)
	}
	if l, _ := j.List(); len(l) != 0 {
		t.Fatal("a plan that came to nothing is listed")
	}
	write(t, "two\n", dir, "a") // the crash came after the file was written
	if _, err := j.Undo(); err != nil || read(t, dir, "a") != "one\n" {
		t.Fatal(err)
	}
	// and a crash between the file and the note that it was undone, with a torn last line
	if _, err := j.Redo(); err != nil {
		t.Fatal(err)
	}
	write(t, "one\n", dir, "a")
	h, _ := os.OpenFile(filepath.Join(j.dir, "journal.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	_, _ = h.WriteString(`{"do":"un`)
	_ = h.Close()
	if _, err := j.Undo(); err != nil || read(t, dir, "a") != "one\n" {
		t.Fatal(err)
	}
	if _, err := j.Redo(); err != nil || read(t, dir, "a") != "two\n" {
		t.Fatal(err)
	}
}

func TestStrangeNames(t *testing.T) {
	for _, n := range []string{"a b.txt", "new\nline", "tab\there", `quo"te`, " blank ", "潮/é.go", "back\\slash", "a/b/a/b"} {
		ps, err := Read(Unified(n, n, "x\n", "y\n") + Unified("", n+"2", "", "y\n"))
		if err != nil || len(ps) != 2 || ps[0].Old != n || ps[1].New != n+"2" || ps[1].Old != "" {
			t.Errorf("%q: %+v %v", n, ps, err)
		}
	}
}
