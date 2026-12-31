package folder

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func open(t *testing.T) (*Folder, string) {
	t.Helper()
	top := t.TempDir()
	top, _ = filepath.EvalSymlinks(top)
	dir := filepath.Join(top, "project")
	for _, d := range []string{"src", "node_modules/x", "docs"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for p, s := range map[string]string{"src/main.go": "package main\n", "node_modules/x/i.js": "x", "docs/a.md": "a", "docs/a.log": "l", ".gitignore": "*.log\n/out/\n", ".env": "KEY=1", "../secret": "outside"} {
		if err := os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f, top
}

func TestNoPathLeadsOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need rights there")
	}
	f, top := open(t)
	link := func(to, name string) {
		if err := os.Symlink(to, filepath.Join(f.Path, name)); err != nil {
			t.Fatal(err)
		}
	}
	link("../secret", "up")
	link(filepath.Join(top, "secret"), "abs")
	link("..", "parent")
	link("src/../../secret", "tricky")
	link("circle2", "circle1")
	link("circle1", "circle2")
	link("/etc", "etc")
	for _, p := range []string{"../secret", "src/../../secret", "/etc/passwd", filepath.Join(top, "secret"), "up", "abs", "parent/secret", "tricky", "circle1", "etc/passwd", "..", "src/../..", "a\x00b", "..\\secret", "../project/../secret", "etc/new"} {
		if s, _, err := f.Read(p); err == nil {
			t.Errorf("%q was read: %q", p, s)
		}
		if err := f.Write(p, []byte("x"), 0); err == nil {
			t.Errorf("%q was written", p)
		}
		if err := f.Remove(p); err == nil {
			t.Errorf("%q was deleted", p)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(top, "secret")); string(b) != "outside" {
		t.Error("the file outside was changed")
	}
	if _, _, err := f.List("parent"); err == nil {
		t.Error("the folder above was listed")
	}
}

func TestLinksInsideAreJudgedByTheirFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need rights there")
	}
	f, _ := open(t)
	_ = os.Symlink("../.env", filepath.Join(f.Path, "docs/readme"))
	_ = os.Symlink("docs", filepath.Join(f.Path, "d"))
	_ = os.Symlink(filepath.Join(f.Path, "src"), filepath.Join(f.Path, "s"))
	for p, want := range map[string]string{"docs/readme": ".env", "d/readme": ".env", "s/main.go": "src/main.go", "./src//main.go": "src/main.go", "src/new/x": "src/new/x", "d/new": "docs/new", filepath.Join(f.Path, "src/main.go"): "src/main.go"} {
		if got, err := f.Real(p); got != want || err != nil {
			t.Errorf("Real(%q) = %q, %v", p, got, err)
		}
	}
	if err := f.Write("docs/readme", []byte("x"), 0); err == nil {
		t.Error("a file was written through a link")
	}
	if s, _, _ := f.Read(".env"); s != "KEY=1" {
		t.Error("the file behind the link was changed")
	}
}

func TestListLeavesOutWhatNobodyWants(t *testing.T) {
	f, _ := open(t)
	es, more, err := f.List(".")
	if err != nil || more {
		t.Fatal(err)
	}
	names := []string{}
	for _, e := range es {
		names = append(names, e.Path)
	}
	if got := strings.Join(names, " "); got != ".env .gitignore docs/a.md src/main.go" {
		t.Error(got)
	}
}

func TestFilesThatAreNoText(t *testing.T) {
	f, _ := open(t)
	put := func(n string, b []byte) {
		if err := os.WriteFile(filepath.Join(f.Path, n), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("bin", []byte("a\x00b"))
	put("latin", []byte("caf\xe9"))
	put("large", make([]byte, MaxFile+1))
	for n, want := range map[string]error{"bin": ErrBinary, "latin": ErrBinary, "large": ErrLarge, "none": fs.ErrNotExist} {
		if _, _, err := f.Read(n); !errors.Is(err, want) {
			t.Errorf("%s: %v", n, err)
		}
	}
	if _, _, err := f.Read("src"); err == nil {
		t.Error("a folder was read")
	}
	if err := f.Write("x", make([]byte, MaxFile+1), 0); !errors.Is(err, ErrLarge) {
		t.Error(err)
	}
}

func TestOwnFolderIsClosed(t *testing.T) {
	f, _ := open(t)
	f.Shut(filepath.Join(f.Path, "docs"))
	for _, p := range []string{"docs/a.md", "Docs/a.md", "docs/new", "docs"} {
		if _, err := f.Real(p); !errors.Is(err, ErrClosed) {
			t.Errorf("%s: %v", p, err)
		}
	}
	es, _, _ := f.List(".")
	if slices.ContainsFunc(es, func(e Entry) bool { return strings.HasPrefix(e.Path, "docs/") }) {
		t.Error("it is listed")
	}
	if _, err := f.Real("docsx"); err != nil {
		t.Error(err)
	}
}

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		g, p string
		want bool
	}{{"**", "a/b", true}, {"docs/**", "docs/a/b", true}, {"docs/**", "docsx/a", false}, {"**/*.go", "a.go", true}, {"**/*.go", "x/y/a.go", true}, {"*.go", "x/a.go", false}, {"a/**/z", "a/z", true}, {"a/**/z", "a/b/c/z", true}, {"a/?.txt", "a/b.txt", true}} {
		if Match(c.g, c.p, false) != c.want {
			t.Errorf("%s on %s", c.g, c.p)
		}
	}
	at := time.Now()
	Match(strings.Repeat("**/a/", 200)+"b", strings.Repeat("a/", 400)+"c", false)
	if time.Since(at) > time.Second {
		t.Error("a pattern with many stars takes for ever")
	}
}
