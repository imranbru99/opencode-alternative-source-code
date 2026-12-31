// Package home keeps what belongs to the developer and not to a project:
// connections, trust, history and sessions. Everything is readable by them only.
package home

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/imranbru99/opencode-alternative-source-code/internal/rights"
)

// Model is a connection to a language model that the developer set up on their own computer.
type Model struct {
	Name   string  `json:"name"`              // what it is called here
	URL    string  `json:"url"`               // up to and including /v1
	Model  string  `json:"model"`             // what the service calls it
	Key    string  `json:"key,omitempty"`     // the key itself
	KeyEnv string  `json:"key_env,omitempty"` // or the environment variable that holds it
	Window int     `json:"window,omitempty"`  // tokens that fit
	In     float64 `json:"in,omitempty"`      // dollars for a million tokens
	Out    float64 `json:"out,omitempty"`
}

// Secret returns the key.
func (m Model) Secret() string {
	if m.KeyEnv != "" {
		return os.Getenv(m.KeyEnv)
	}
	return m.Key
}

// Config is config.json.
type Config struct {
	Models []Model       `json:"models,omitempty"`
	Use    string        `json:"use,omitempty"`
	Rights []rights.Rule `json:"rights,omitempty"`
}

// Server is the connection to a team.
type Server struct {
	URL    string `json:"url"`
	Key    string `json:"key"`
	Device string `json:"device"`
	Team   string `json:"team"`
	Person string `json:"person"`
}

// Home is the folder of the program.
type Home struct{ Dir string }

// Open finds the folder: GREENBAR_HOME, or a folder in the usual place of the system.
func Open() (*Home, error) {
	d := os.Getenv("GREENBAR_HOME")
	if d == "" {
		c, err := os.UserConfigDir()
		if err != nil {
			return nil, errors.New("no home folder: set GREENBAR_HOME to a folder of your own")
		}
		d = filepath.Join(c, "greenbar")
	}
	d, err := filepath.Abs(d)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(d, 0o700); err != nil {
		return nil, err
	}
	return &Home{d}, nil
}

// Path joins names below the folder.
func (h *Home) Path(parts ...string) string {
	return filepath.Join(append([]string{h.Dir}, parts...)...)
}

// Load reads a JSON file. A missing file is no error.
func (h *Home) Load(name string, v any) error {
	b, err := os.ReadFile(h.Path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		if err = json.Unmarshal(b, v); err != nil {
			return fmt.Errorf("%s cannot be read: %w", h.Path(name), err)
		}
	}
	return err
}

// Save replaces a JSON file in one move.
func (h *Home) Save(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return Replace(h.Path(name), append(b, '\n'))
}

// Replace writes a private file in one move.
func Replace(p string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	t, err := os.CreateTemp(filepath.Dir(p), ".new-*") // readable by the owner only
	if err != nil {
		return err
	}
	_, err = t.Write(b)
	if err == nil {
		err = t.Sync()
	}
	if e := t.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(t.Name(), p)
	}
	if err != nil {
		_ = os.Remove(t.Name())
	}
	return err
}

// Config reads config.json, with a model from the environment in front if there is one.
func (h *Home) Config() (Config, error) {
	var c Config
	if err := h.Load("config.json", &c); err != nil {
		return c, err
	}
	for i, r := range c.Rights {
		if err := r.Check(); err != nil {
			return c, fmt.Errorf("%s, rule %d: %w", h.Path("config.json"), i+1, err)
		}
	}
	if u, m := os.Getenv("GREENBAR_MODEL_URL"), os.Getenv("GREENBAR_MODEL"); u != "" && m != "" {
		c.Models = append([]Model{{Name: m, URL: u, Model: m, KeyEnv: "GREENBAR_MODEL_KEY"}}, c.Models...)
		c.Use = m
	}
	return c, nil
}

// Server returns the connection to a team, or nil.
func (h *Home) Server() (*Server, error) {
	var s Server
	if err := h.Load("server.json", &s); err != nil || s.Key == "" {
		return nil, err
	}
	return &s, nil
}

// Forget removes the connection to a team.
func (h *Home) Forget() error {
	err := os.Remove(h.Path("server.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Project is the folder for what belongs to one project: changes and history.
func (h *Home) Project(root string) string { return h.Path("projects", id(root)) }

func id(s string) string { x := sha256.Sum256([]byte(s)); return hex.EncodeToString(x[:8]) }

func print(b []byte) string { x := sha256.Sum256(b); return hex.EncodeToString(x[:]) }

// Trusted reports whether the developer has agreed to exactly this text of greenbar.json for this folder.
func (h *Home) Trusted(root string, file []byte) bool {
	t := map[string]string{}
	return h.Load("trust.json", &t) == nil && t[root] == print(file)
}

// Trust remembers the agreement. A nil file takes it back.
func (h *Home) Trust(root string, file []byte) error {
	unlock, err := h.Lock("trust")
	if err != nil {
		return err
	}
	defer unlock()
	t := map[string]string{}
	if err := h.Load("trust.json", &t); err != nil {
		return err
	}
	if delete(t, root); file != nil {
		t[root] = print(file)
	}
	return h.Save("trust.json", t)
}

// Seen reports whether the developer has read this text of a shared command, and remembers it.
func (h *Home) Seen(kind, text string, remember bool) bool {
	t := map[string]bool{}
	_ = h.Load("seen.json", &t)
	k := kind + ":" + print([]byte(text))
	if remember && !t[k] {
		t[k] = true
		_ = h.Save("seen.json", t)
	}
	return t[k]
}

// Lock waits for other running programs. The system releases it when the program ends in any way.
func (h *Home) Lock(name string) (func(), error) { return LockFile(h.Path("locks", name)) }

// LockFile locks a file by its full path.
func LockFile(p string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lock(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

// TryLock is like LockFile and gives up at once when somebody else holds the lock.
func TryLock(p string) (func(), error) {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := tryLock(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}
