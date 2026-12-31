// Package folder reads and writes the files of one project and never leaves it.
//
// Every path is checked twice: by rules about its form, and by the operating
// system, which opens it relative to the project (os.Root). Links that lead out
// of the project are refused, links inside it are followed to the real file first,
// so that rights are judged by the file and not by the name of the link.
package folder

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// Limits for what is read and written.
const (
	MaxFile  = 2 << 20 // bytes of a file that can be shown or changed
	MaxFiles = 20000   // files looked at when listing
)

// Errors that callers tell apart.
var (
	ErrOutside = errors.New("this path is outside of the project")
	ErrBinary  = errors.New("this is not a text file")
	ErrLarge   = fmt.Errorf("this file is larger than %d MB", MaxFile>>20)
)

// Folder is an open project folder.
type Folder struct {
	Path   string // absolute and without links
	root   *os.Root
	closed []string // folders inside of the project that are never touched
}

// ErrClosed is the answer for files of this program itself.
var ErrClosed = errors.New("this folder belongs to Greenbar itself")

// Shut keeps a folder closed if it lies inside of the project. It is used for
// the folder with keys and trust, in case somebody works in their whole home folder.
func (f *Folder) Shut(dir string) {
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}
	if rel, err := filepath.Rel(f.Path, dir); err == nil && filepath.IsLocal(rel) {
		f.closed = append(f.closed, filepath.ToSlash(rel))
	}
}

func (f *Folder) shut(p string) bool {
	for _, c := range f.closed {
		if c == "." || strings.EqualFold(p, c) || len(p) > len(c) && p[len(c)] == '/' && strings.EqualFold(p[:len(c)], c) {
			return true
		}
	}
	return false
}

// Open opens a project folder.
func Open(dir string) (*Folder, error) {
	abs, err := filepath.Abs(dir)
	if err == nil {
		abs, err = filepath.EvalSymlinks(abs)
	}
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(abs)
	if err != nil {
		return nil, err
	}
	return &Folder{Path: abs, root: r}, nil
}

// Find looks for the project a folder belongs to: the nearest folder above
// with a .git or a greenbar.json, or else the folder itself.
func Find(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}
	for d := abs; ; d = filepath.Dir(d) {
		for _, n := range []string{".git", "greenbar.json"} {
			if _, err := os.Lstat(filepath.Join(d, n)); err == nil {
				return d
			}
		}
		if filepath.Dir(d) == d {
			return abs
		}
	}
}

// Close closes the folder.
func (f *Folder) Close() error { return f.root.Close() }

// Clean checks the form of a path and returns it relative to the project, with slashes.
func (f *Folder) Clean(p string) (string, error) {
	if strings.ContainsRune(p, 0) || !utf8.ValidString(p) {
		return "", errors.New("this path has characters that are not allowed")
	}
	if filepath.IsAbs(p) {
		// a model may use the full path of a file it saw in some output
		rel, err := filepath.Rel(f.Path, p)
		if err != nil {
			return "", ErrOutside
		}
		p = rel
	}
	p = filepath.ToSlash(p)
	if os.PathSeparator == '\\' || strings.Contains(p, "\\") && !f.exists(p) {
		p = strings.ReplaceAll(p, "\\", "/")
	}
	p = path.Clean(p)
	if p == ".." || strings.HasPrefix(p, "../") || strings.HasPrefix(p, "/") || !filepath.IsLocal(filepath.FromSlash(p)) && p != "." {
		return "", ErrOutside
	}
	return p, nil
}

func (f *Folder) exists(p string) bool { _, err := f.root.Lstat(p); return err == nil }

// Real returns the path of the file behind a name, following links inside the
// project. Files that do not exist yet are allowed when their folder is inside.
func (f *Folder) Real(p string) (string, error) {
	p, err := f.follow(p)
	if err == nil && f.shut(p) {
		return "", ErrClosed
	}
	return p, err
}

func (f *Folder) follow(p string) (string, error) {
	p, err := f.Clean(p)
	if err != nil || p == "." {
		return p, err
	}
	done, rest := ".", strings.Split(p, "/")
	for hops := 0; len(rest) > 0; {
		next := path.Join(done, rest[0])
		if rest[0] == ".." {
			if done == "." {
				return "", ErrOutside
			}
			done, rest = path.Dir(done), rest[1:]
			continue
		}
		st, err := f.root.Lstat(filepath.FromSlash(next))
		if errors.Is(err, fs.ErrNotExist) {
			p := path.Join(append([]string{done}, rest...)...)
			if p == ".." || strings.HasPrefix(p, "../") {
				return "", ErrOutside
			}
			return p, nil
		}
		if err != nil {
			return "", tidy(err)
		}
		if st.Mode()&fs.ModeSymlink == 0 {
			done, rest = next, rest[1:]
			continue
		}
		if hops++; hops > 40 {
			return "", errors.New("this path is a circle of links")
		}
		to, err := f.root.Readlink(filepath.FromSlash(next))
		if err != nil {
			return "", tidy(err)
		}
		if filepath.IsAbs(to) {
			rel, err := filepath.Rel(f.Path, to)
			if err != nil || !filepath.IsLocal(rel) {
				return "", ErrOutside
			}
			done, to = ".", rel
		}
		rest = append(strings.Split(path.Clean(filepath.ToSlash(to)), "/"), rest[1:]...)
	}
	return done, nil
}

// said is a known kind of error in words for people.
type said struct {
	text string
	kind error
}

func (s said) Error() string { return s.text }
func (s said) Unwrap() error { return s.kind }

// tidy keeps the full path of the project out of messages.
func tidy(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		if strings.Contains(pe.Err.Error(), "escapes") {
			return ErrOutside
		}
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return said{"there is no such file", fs.ErrNotExist}
		case errors.Is(err, fs.ErrPermission):
			return said{"the system does not allow it", fs.ErrPermission}
		}
		return pe.Err
	}
	return err
}

// Raw reads a file of any kind, up to the limit.
func (f *Folder) Raw(p string) ([]byte, fs.FileMode, error) {
	p, err := f.Real(p)
	if err != nil {
		return nil, 0, err
	}
	st, err := f.root.Stat(filepath.FromSlash(p))
	if err != nil {
		return nil, 0, tidy(err)
	}
	if st.IsDir() {
		return nil, 0, errors.New("this is a folder")
	}
	if !st.Mode().IsRegular() {
		return nil, 0, errors.New("this is not a regular file") // a pipe would wait for ever
	}
	if st.Size() > MaxFile {
		return nil, 0, ErrLarge
	}
	h, err := f.root.Open(filepath.FromSlash(p))
	if err != nil {
		return nil, 0, tidy(err)
	}
	defer func() { _ = h.Close() }()
	b, err := io.ReadAll(io.LimitReader(h, MaxFile+1))
	if err != nil {
		return nil, 0, tidy(err)
	}
	if len(b) > MaxFile {
		return nil, 0, ErrLarge
	}
	return b, st.Mode().Perm(), nil
}

// Read reads a text file.
func (f *Folder) Read(p string) (string, fs.FileMode, error) {
	b, m, err := f.Raw(p)
	if err != nil {
		return "", 0, err
	}
	if !IsText(b) {
		return "", 0, ErrBinary
	}
	return string(b), m, nil
}

// IsText reports whether data can be shown and changed as text.
func IsText(b []byte) bool { return utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 }

// Sum is the fingerprint of a content.
func Sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// Write replaces a file in one move, so that nobody sees half of it. The path must be a real one.
func (f *Folder) Write(p string, data []byte, mode fs.FileMode) error {
	real, err := f.Real(p)
	if err != nil {
		return err
	}
	if clean, _ := f.Clean(p); real != clean || real == "." {
		return errors.New("this path is a link; use the path of the file itself")
	}
	if len(data) > MaxFile {
		return ErrLarge
	}
	if mode == 0 {
		mode = 0o644
	}
	name := filepath.FromSlash(real)
	if st, err := f.root.Lstat(name); err == nil && !st.Mode().IsRegular() {
		return errors.New("this is not a regular file")
	}
	if d := filepath.Dir(name); d != "." {
		if err := f.root.MkdirAll(d, 0o755); err != nil {
			return tidy(err)
		}
	}
	tmp := filepath.Join(filepath.Dir(name), ".greenbar-"+Sum([]byte(name))[:12]+".tmp")
	_ = f.root.Remove(tmp)
	h, err := f.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return tidy(err)
	}
	_, err = h.Write(data)
	if err == nil {
		err = h.Sync()
	}
	if e := h.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = f.root.Chmod(tmp, mode)
	}
	if err == nil {
		err = f.root.Rename(tmp, name)
	}
	if err != nil {
		_ = f.root.Remove(tmp)
	}
	return tidy(err)
}

// Remove deletes a file and the folders above it that are empty now.
func (f *Folder) Remove(p string) error {
	real, err := f.Real(p)
	if err != nil {
		return err
	}
	if clean, _ := f.Clean(p); real != clean || real == "." {
		return errors.New("this path is a link; use the path of the file itself")
	}
	st, err := f.root.Lstat(filepath.FromSlash(real))
	if err != nil {
		return tidy(err)
	}
	if !st.Mode().IsRegular() {
		return errors.New("only files can be deleted")
	}
	return tidy(f.root.Remove(filepath.FromSlash(real)))
}

// skipped folders are made again by tools or belong to them.
var skipped = []string{".git", ".hg", ".svn", "node_modules", "vendor", "dist", "build", "target", "__pycache__", ".venv", "venv", ".next", ".cache", ".idea", ".gradle", ".terraform", "coverage"}

// Entry is one file of a list.
type Entry struct {
	Path string
	Size int64
}

// List returns the files below a folder in order. Links are not followed.
// More reports that there are more files than were looked at.
func (f *Folder) List(dir string) (out []Entry, more bool, err error) {
	dir, err = f.Real(dir)
	if err != nil {
		return nil, false, err
	}
	ig := f.ignored()
	err = fs.WalkDir(f.root.FS(), dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == dir {
				return err
			}
			return nil // a folder without permission is passed over
		}
		if d.IsDir() {
			if f.shut(p) {
				return fs.SkipDir
			}
			if p != dir && (slices.Contains(skipped, d.Name()) || ig.match(p, true)) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".greenbar-") || ig.match(p, false) {
			return nil
		}
		if len(out) >= MaxFiles {
			more = true
			return fs.SkipAll
		}
		n := int64(0)
		if st, err := d.Info(); err == nil {
			n = st.Size()
		}
		out = append(out, Entry{p, n})
		return nil
	})
	return out, more, tidy(err)
}

type pattern struct {
	glob          string
	keep, onlyDir bool
}
type ignore []pattern

// ignored reads the .gitignore at the top of the project. It knows the common forms.
func (f *Folder) ignored() ignore {
	b, _, err := f.Raw(".gitignore")
	if err != nil || !IsText(b) {
		return nil
	}
	var ig ignore
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimRight(strings.TrimRight(l, "\r"), " ")
		if l == "" || l[0] == '#' {
			continue
		}
		var p pattern
		if l, p.keep = strings.CutPrefix(l, "!"); l == "" {
			continue
		}
		l, p.onlyDir = strings.CutSuffix(l, "/")
		if strings.HasPrefix(l, "/") {
			l = l[1:]
		} else if !strings.Contains(l, "/") {
			l = "**/" + l
		}
		p.glob = l
		ig = append(ig, p)
	}
	return ig
}

func (ig ignore) match(p string, dir bool) bool {
	hit := false
	for _, x := range ig {
		if (dir || !x.onlyDir) && Match(x.glob, p, false) {
			hit = !x.keep
		}
	}
	return hit
}

// Match compares a path with a pattern: * stands for anything but a slash,
// ? for one character, ** for any number of folders. With fold, letter case does not count.
func Match(glob, p string, fold bool) bool {
	if fold {
		glob, p = strings.ToLower(glob), strings.ToLower(p)
	}
	return match(strings.Split(glob, "/"), strings.Split(p, "/"))
}

func match(g, p []string) bool {
	// the state after each part of the pattern, so that many ** do not take for ever
	have := make([]bool, len(p)+1)
	have[0] = true
	for _, x := range g {
		next := make([]bool, len(p)+1)
		if x == "**" {
			on := false
			for i := range have {
				on = on || have[i]
				next[i] = on
			}
		} else {
			for i := range p {
				if have[i] {
					ok, err := path.Match(x, p[i])
					next[i+1] = err == nil && ok
				}
			}
		}
		have = next
	}
	return have[len(p)]
}
