package change

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/imranbru99/opencode-alternative-source-code/internal/folder"
	"github.com/imranbru99/opencode-alternative-source-code/internal/home"
)

// Edit is a proposal: the text of a file before and after. Nothing has happened yet.
type Edit struct {
	Path     string
	New, Off bool // the file does not exist yet, or will be deleted
	Old, Now string
	Mode     fs.FileMode
}

// Entry is one change that was made.
type Entry struct {
	ID     int64       `json:"id"`
	Group  int64       `json:"group"` // changes of one patch go back together
	At     int64       `json:"at"`
	Path   string      `json:"path"`
	Before string      `json:"before,omitempty"` // fingerprint of the content, empty if there was no file
	After  string      `json:"after,omitempty"`
	Mode   fs.FileMode `json:"mode,omitempty"`
	What   string      `json:"what,omitempty"` // who asked for it
	Undone bool        `json:"-"`
	stale  bool        // undone, and something new was changed since
}

type record struct {
	*Entry
	Do string `json:"do"` // plan, done, void, undo, redo
	Of int64  `json:"of,omitempty"`
}

// Journal remembers the changes of a project outside of it.
type Journal struct {
	dir string
	f   *folder.Folder
	Now func() time.Time
}

// Open opens the record of a project.
func Open(dir string, f *folder.Folder) *Journal { return &Journal{dir: dir, f: f, Now: time.Now} }

// ErrChanged says that a file is not the one a change was made for.
type ErrChanged struct{ Path string }

func (e ErrChanged) Error() string {
	return e.Path + " has been changed by somebody else in the meantime"
}

func (j *Journal) lock() (func(), error) { return home.LockFile(filepath.Join(j.dir, "lock")) }

func (j *Journal) write(rs ...record) error {
	var b bytes.Buffer
	for _, r := range rs {
		x, err := json.Marshal(r)
		if err != nil {
			return err
		}
		b.Write(append(x, '\n'))
	}
	f, err := os.OpenFile(filepath.Join(j.dir, "journal.jsonl"), os.O_CREATE|os.O_APPEND|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	// a line that was cut off by a crash must not swallow the next one
	if st, e := f.Stat(); e == nil && st.Size() > 0 {
		last := make([]byte, 1)
		if _, e := f.ReadAt(last, st.Size()-1); e == nil && last[0] != '\n' {
			_, _ = f.Write([]byte("\n"))
		}
	}
	_, err = f.Write(b.Bytes())
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}

// load reads the record. A plan without an end comes from a crash: the file itself says whether it happened.
func (j *Journal) load() ([]*Entry, error) {
	b, err := os.ReadFile(filepath.Join(j.dir, "journal.jsonl"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var all []*Entry
	open := map[int64]bool{}
	by := map[int64]*Entry{}
	for _, l := range bytes.Split(b, []byte("\n")) {
		r := record{}
		if len(l) == 0 || json.Unmarshal(l, &r) != nil {
			continue
		}
		switch r.Do {
		case "plan":
			if r.Entry != nil {
				for _, e := range all {
					e.stale = e.stale || e.Undone
				}
				all = append(all, r.Entry)
				open[r.ID], by[r.ID] = true, r.Entry
			}
		case "done":
			delete(open, r.Of)
		case "void":
			delete(open, r.Of)
			delete(by, r.Of)
		case "undo", "redo":
			for _, e := range all {
				if e.Group == r.Of {
					delete(open, e.ID) // it did happen, otherwise nobody could have taken it back
					e.Undone = r.Do == "undo"
				}
			}
		}
	}
	out := []*Entry{}
	for _, e := range all {
		if by[e.ID] == nil {
			continue
		}
		if open[e.ID] {
			now, err := j.sum(e.Path)
			if err != nil || now != e.After || e.After == e.Before {
				continue
			}
		}
		out = append(out, e)
	}
	return out, nil
}

func (j *Journal) sum(p string) (string, error) {
	b, _, err := j.f.Raw(p)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return folder.Sum(b), nil
}

func (j *Journal) blob(sum string) string { return filepath.Join(j.dir, "blobs", sum) }

func (j *Journal) keep(text string) (string, error) {
	sum := folder.Sum([]byte(text))
	if _, err := os.Stat(j.blob(sum)); err == nil {
		return sum, nil
	}
	return sum, home.Replace(j.blob(sum), []byte(text))
}

// Make carries out edits, all of them or none, after checking that every file
// is still as it was when the edit was proposed.
func (j *Journal) Make(what string, edits ...Edit) ([]*Entry, error) {
	unlock, err := j.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	old, err := j.load()
	if err != nil {
		return nil, err
	}
	next := int64(1)
	if len(old) > 0 {
		next = old[len(old)-1].ID + 1
	}
	next = max(next, j.Now().UnixMilli()) // also larger than the numbers of plans that came to nothing
	for _, e := range edits {
		if err := j.fits(e); err != nil {
			return nil, err
		}
	}
	var made []*Entry
	for i, e := range edits {
		x := &Entry{ID: next + int64(i), Group: next, At: j.Now().Unix(), Path: e.Path, Mode: e.Mode, What: what}
		if !e.New {
			if x.Before, err = j.keep(e.Old); err != nil {
				return nil, err
			}
		}
		if !e.Off {
			if x.After, err = j.keep(e.Now); err != nil {
				return nil, err
			}
		}
		made = append(made, x)
	}
	for i, x := range made {
		err := j.fits(edits[i])
		if err == nil {
			err = j.write(record{Entry: x, Do: "plan"})
		}
		if err == nil {
			err = j.set(x.Path, x.After, x.Mode)
		}
		if err == nil {
			err = j.write(record{Do: "done", Of: x.ID})
		}
		if err != nil {
			_ = j.write(record{Do: "void", Of: x.ID})
			for k := i - 1; k >= 0; k-- { // take back what this group has done so far
				if now, e := j.sum(made[k].Path); e == nil && now == made[k].After {
					_ = j.set(made[k].Path, made[k].Before, made[k].Mode)
				}
				_ = j.write(record{Do: "void", Of: made[k].ID})
			}
			return nil, err
		}
	}
	return made, nil
}

func (j *Journal) fits(e Edit) error {
	b, _, err := j.f.Raw(e.Path)
	if errors.Is(err, fs.ErrNotExist) {
		if e.New {
			return nil
		}
		return ErrChanged{e.Path}
	}
	if err != nil {
		return err
	}
	if e.New || string(b) != e.Old {
		return ErrChanged{e.Path}
	}
	return nil
}

func (j *Journal) set(p, sum string, mode fs.FileMode) error {
	if sum == "" {
		return j.f.Remove(p)
	}
	b, err := os.ReadFile(j.blob(sum))
	if err != nil || folder.Sum(b) != sum {
		return errors.New("the kept copy of " + p + " is missing or damaged")
	}
	return j.f.Write(p, b, mode)
}

// List returns the changes, the latest last.
func (j *Journal) List() ([]*Entry, error) {
	unlock, err := j.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	return j.load()
}

// Text returns the two texts of a change.
func (j *Journal) Text(e *Entry) (before, after string) {
	read := func(s string) string {
		if s == "" {
			return ""
		}
		b, _ := os.ReadFile(j.blob(s))
		return string(b)
	}
	return read(e.Before), read(e.After)
}

// Undo takes back the last change that still holds, with everything that belongs to it.
func (j *Journal) Undo() ([]*Entry, error) { return j.turn(true) }

// Redo makes the change again that was taken back last.
func (j *Journal) Redo() ([]*Entry, error) { return j.turn(false) }

func (j *Journal) turn(undo bool) ([]*Entry, error) {
	unlock, err := j.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	all, err := j.load()
	if err != nil {
		return nil, err
	}
	var group []*Entry
	if undo {
		for i := len(all) - 1; i >= 0; i-- {
			if e := all[i]; !e.Undone && (group == nil || group[0].Group == e.Group) {
				group = append(group, e) // from the last to the first
			}
		}
	} else {
		// what was taken back can be made again until something new was changed
		last := -1
		for i, e := range all {
			if !e.Undone {
				last = i
			}
		}
		for _, e := range all[last+1:] {
			if !e.stale && (group == nil || group[0].Group == e.Group) {
				group = append(group, e)
			}
		}
	}
	if len(group) == 0 {
		if undo {
			return nil, errors.New("there is no change to take back")
		}
		return nil, errors.New("there is no change to make again")
	}
	from, to := func(e *Entry) string { return e.After }, func(e *Entry) string { return e.Before }
	if !undo {
		from, to = to, from
	}
	done := map[string]bool{}
	for _, e := range group {
		now, err := j.sum(e.Path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Path, err)
		}
		if now == to(e) {
			done[e.Path] = true // a crash came between the file and its record
		} else if now != from(e) {
			return nil, ErrChanged{e.Path}
		}
	}
	for i, e := range group {
		if done[e.Path] {
			continue
		}
		if err := j.set(e.Path, to(e), e.Mode); err != nil {
			for k := i - 1; k >= 0; k-- {
				if !done[group[k].Path] {
					_ = j.set(group[k].Path, from(group[k]), group[k].Mode)
				}
			}
			return nil, err
		}
	}
	do := "undo"
	if !undo {
		do = "redo"
	}
	for _, e := range group {
		e.Undone = undo
	}
	return group, j.write(record{Do: do, Of: group[0].Group})
}

// Patches turns a patch into edits for the files as they are now.
func Patches(f *folder.Folder, ps []Patch) ([]Edit, error) {
	var out []Edit
	for _, p := range ps {
		e := Edit{New: p.Old == "", Off: p.New == ""}
		var err error
		if e.Path, err = f.Real(p.Path()); err != nil {
			return nil, fmt.Errorf("%s: %w", p.Path(), err)
		}
		for _, o := range out {
			if o.Path == e.Path {
				return nil, fmt.Errorf("the patch changes %s twice", e.Path)
			}
		}
		e.Old, e.Mode, err = f.Read(e.Path)
		if e.New {
			if err == nil {
				return nil, fmt.Errorf("%s exists already, but the patch wants to create it", e.Path)
			}
			if !errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf("%s: %w", e.Path, err)
			}
		} else if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Path, err)
		}
		if e.Now, err = p.Apply(e.Old); err != nil {
			return nil, err
		}
		if e.Off && e.Now != "" {
			return nil, fmt.Errorf("the patch deletes %s, but the file has more lines than the patch knows", e.Path)
		}
		out = append(out, e)
	}
	return out, nil
}
