package chat

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/imranbru99/opencode-alternative-source-code/internal/home"
	"github.com/imranbru99/opencode-alternative-source-code/internal/plain"
)

// Kinds of an item.
const (
	You     = "you"     // a question of the developer
	Answer  = "model"   // what the model said, with the tools it asked for
	Done    = "tool"    // what became of such a request
	Shell   = "shell"   // a command the developer typed
	Summary = "summary" // stands for everything before it
	Remark  = "info"    // a remark of the program, not sent to the model
)

// Item is one entry of a session.
type Item struct {
	ID     int    `json:"id"`
	At     int64  `json:"at"`
	Kind   string `json:"kind"`
	Text   string `json:"text"`             // what the model gets, except for remarks
	Calls  []Call `json:"calls,omitempty"`  // of an answer
	CallID string `json:"call,omitempty"`   // the request this belongs to
	Tool   string `json:"tool,omitempty"`   // name of the tool
	Title  string `json:"title,omitempty"`  // one line for people
	State  string `json:"state,omitempty"`  // done, refused, failed, stopped
	Detail string `json:"detail,omitempty"` // a difference or an output, for people
	Model  string `json:"model,omitempty"`
	Micro  int64  `json:"micro,omitempty"`
}

// Session is one talk. It stays on this computer.
type Session struct {
	ID      string
	Root    string
	Title   string
	Mode    string
	Started int64
	Touched int64
	Items   []Item

	mu   sync.Mutex
	file *os.File
	free func()
}

// Look returns a copy of the items.
func (s *Session) Look() []Item { s.mu.Lock(); defer s.mu.Unlock(); return slices.Clone(s.Items) }

// ModeNow is plan or build.
func (s *Session) ModeNow() string { s.mu.Lock(); defer s.mu.Unlock(); return s.Mode }

// Name is the beginning of the first question.
func (s *Session) Name() string { s.mu.Lock(); defer s.mu.Unlock(); return s.Title }

type line struct {
	Head *head  `json:"head,omitempty"`
	Item *Item  `json:"item,omitempty"`
	Mode string `json:"mode,omitempty"`
}
type head struct {
	Root    string `json:"root"`
	Started int64  `json:"started"`
}

var goodID = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[a-z2-7]{6}$`)

func sessionFile(h *home.Home, id string) string { return h.Path("sessions", id+".jsonl") }

// NewSession begins a talk. Nothing is written before the first item.
func NewSession(h *home.Home, root, mode string) *Session {
	now := time.Now()
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = "abcdefghijklmnopqrstuvwxyz234567"[b[i]%32]
	}
	s := &Session{ID: now.UTC().Format("20060102-150405") + "-" + string(b), Root: root, Mode: mode, Started: now.Unix(), Touched: now.Unix()}
	return s
}

// LoadSession reads a session. Torn lines from a crash are passed over.
func LoadSession(h *home.Home, id string) (*Session, error) {
	if !goodID.MatchString(id) {
		return nil, errors.New("there is no session " + plain.Line(id))
	}
	b, err := os.ReadFile(sessionFile(h, id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errors.New("there is no session " + id)
	}
	if err != nil {
		return nil, err
	}
	s := &Session{ID: id, Mode: "build"}
	at := map[int]int{}
	for _, l := range bytes.Split(b, []byte("\n")) {
		var x line
		if len(l) == 0 || json.Unmarshal(l, &x) != nil {
			continue
		}
		switch {
		case x.Head != nil:
			s.Root, s.Started = x.Head.Root, x.Head.Started
		case x.Item != nil:
			if i, ok := at[x.Item.ID]; ok {
				s.Items[i] = *x.Item
			} else {
				at[x.Item.ID] = len(s.Items)
				s.Items = append(s.Items, *x.Item)
			}
			s.Touched = max(s.Touched, x.Item.At)
		case x.Mode != "":
			s.Mode = x.Mode
		}
	}
	if s.Root == "" {
		return nil, errors.New("the file of this session is damaged")
	}
	s.name()
	return s, nil
}

func (s *Session) name() {
	for _, i := range s.Items {
		if i.Kind == You {
			s.Title = plain.Cut(plain.Line(strings.Join(strings.Fields(i.Text), " ")), 70)
			return
		}
	}
}

// Hold makes sure that no other program writes into this session.
func (s *Session) Hold(h *home.Home) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file != nil {
		return nil
	}
	p := sessionFile(h, s.ID)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	free, err := home.TryLock(filepath.Join(filepath.Dir(p), "."+s.ID+".lock"))
	if err != nil {
		return errors.New("this session is open in another window")
	}
	_, had := os.Stat(p)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		free()
		return err
	}
	s.file, s.free = f, free
	if had != nil {
		return s.write(line{Head: &head{s.Root, s.Started}})
	}
	_, err = f.Write([]byte("\n")) // after a torn line
	return err
}

// Close ends the use of the file.
func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file != nil {
		_ = s.file.Close()
		s.free()
		s.file = nil
	}
}

func (s *Session) write(l line) error {
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	_, err = s.file.Write(append(b, '\n'))
	return err
}

// Put adds an item, or replaces the one with the same number.
func (s *Session) Put(i Item) (Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i.At == 0 {
		i.At = time.Now().Unix()
	}
	s.Touched = i.At
	if at := slices.IndexFunc(s.Items, func(o Item) bool { return i.ID != 0 && o.ID == i.ID }); at >= 0 {
		s.Items[at] = i
	} else {
		if n := len(s.Items); n > 0 {
			i.ID = s.Items[n-1].ID + 1
		} else {
			i.ID = 1
		}
		s.Items = append(s.Items, i)
	}
	if s.Title == "" && i.Kind == You {
		s.name()
	}
	if s.file == nil {
		return i, nil
	}
	return i, s.write(line{Item: &i})
}

// SetMode changes between plan and build.
func (s *Session) SetMode(m string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Mode = m
	if s.file != nil {
		_ = s.write(line{Mode: m})
	}
}

// Brief describes a session in a list.
type Brief struct {
	ID, Title string
	Touched   int64
	Items     int
}

// Sessions lists the sessions of a project, the latest first.
func Sessions(h *home.Home, root string) ([]Brief, error) {
	es, err := os.ReadDir(h.Path("sessions"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Brief
	for i := len(es) - 1; i >= 0; i-- {
		id, ok := strings.CutSuffix(es[i].Name(), ".jsonl")
		if !ok || !goodID.MatchString(id) {
			continue
		}
		s, err := LoadSession(h, id)
		if err != nil || s.Root != root || s.Title == "" {
			continue
		}
		out = append(out, Brief{id, s.Title, s.Touched, len(s.Items)})
		if len(out) == 100 {
			break
		}
	}
	slices.SortStableFunc(out, func(a, b Brief) int { return int(b.Touched - a.Touched) })
	return out, nil
}

// Messages builds what the model gets: everything since the last summary.
// Requests for tools without a result, from a crash or a stop, get one, because
// services refuse a talk with loose ends.
func (s *Session) Messages(system string) []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Message{{Role: "system", Content: system}}
	from := 0
	for i, x := range s.Items {
		if x.Kind == Summary {
			from = i
		}
	}
	var open []Call
	settle := func() {
		for _, c := range open {
			out = append(out, Message{Role: "tool", ToolCallID: c.ID, Content: "This was not carried out, because the answer was stopped."})
		}
		open = nil
	}
	user := func(t string) {
		settle()
		if n := len(out) - 1; out[n].Role == "user" {
			out[n].Content += "\n\n" + t
			return
		}
		out = append(out, Message{Role: "user", Content: t})
	}
	for _, x := range s.Items[from:] {
		switch x.Kind {
		case Summary:
			user("What happened before, in short:\n\n" + x.Text)
		case You:
			user(x.Text)
		case Shell:
			if strings.HasPrefix(x.Text, "$ ") {
				x.Text = "I ran a command myself.\n\n" + x.Text
			}
			user(x.Text)
		case Answer:
			settle()
			if x.Text == "" && len(x.Calls) == 0 {
				continue
			}
			out = append(out, Message{Role: "assistant", Content: x.Text, ToolCalls: x.Calls})
			open = slices.Clone(x.Calls)
		case Done:
			at := slices.IndexFunc(open, func(c Call) bool { return c.ID == x.CallID })
			if at < 0 {
				continue
			}
			open = slices.Delete(open, at, at+1)
			out = append(out, Message{Role: "tool", ToolCallID: x.CallID, Content: x.Text})
		}
	}
	settle()
	return out
}

// Tokens estimates how many tokens a text takes.
func Tokens(s string) int {
	ascii, other := 0, 0
	for _, r := range s {
		switch {
		case r < 0x80:
			ascii++
		case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul):
			other += 10
		default:
			other += 5
		}
	}
	return (ascii*100/38 + other + 9) / 10
}

func (m Message) tokens() int {
	n := 4 + Tokens(m.Content)
	for _, c := range m.ToolCalls {
		n += 8 + Tokens(c.Function.Name+c.Function.Arguments)
	}
	return n
}

// Share is one part of what fills the memory of the model.
type Share struct {
	Name   string
	Tokens int
}

// Meter says what fills the memory of the model.
type Meter struct {
	Parts        []Share
	Used, Window int
}

// Percent is how full it is.
func (m Meter) Percent() int {
	if m.Window <= 0 {
		return 0
	}
	return m.Used * 100 / m.Window
}

func (m Meter) String() string {
	return fmt.Sprintf("%d of %d tokens (%d%%)", m.Used, m.Window, m.Percent())
}

// Fit shortens old results of tools until the messages fit. The newest ones stay.
func fit(ms []Message, tools, room int) (dropped int) {
	n := tools
	for _, m := range ms {
		n += m.tokens()
	}
	for i := 0; i < len(ms)-2 && n > room; i++ {
		if ms[i].Role != "tool" || len(ms[i].Content) < 400 {
			continue
		}
		n -= ms[i].tokens()
		ms[i].Content = "(This result was dropped to save room. Ask again if you need it.)"
		n += ms[i].tokens()
		dropped++
	}
	return dropped
}
