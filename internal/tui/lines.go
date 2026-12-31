package tui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"

	"github.com/imranbru99/opencode-alternative-source-code/internal/chat"
	"github.com/imranbru99/opencode-alternative-source-code/internal/plain"
	"github.com/imranbru99/opencode-alternative-source-code/internal/rights"
)

// lines is the display for screen readers and pipes: one thing after the other, in words, nothing is ever drawn over.
type lines struct {
	out    io.Writer
	in     <-chan string
	person bool // somebody can answer
	mu     sync.Mutex
	part   string // of a line of the answer that is being written
	wrote  bool   // the answer was already shown while it came
}

func (l *lines) print(s string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = io.WriteString(l.out, plain.Text(strings.TrimRight(s, "\n"))+"\n")
}

func (l *lines) text(s string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.wrote {
		l.wrote = true
		_, _ = io.WriteString(l.out, "Model:\n")
	}
	l.part += s
	if i := strings.LastIndexByte(l.part, '\n'); i >= 0 {
		_, _ = io.WriteString(l.out, plain.Text(l.part[:i+1]))
		l.part = l.part[i+1:]
	}
}

func (l *lines) rest() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.part != "" {
		_, _ = io.WriteString(l.out, plain.Text(l.part)+"\n")
	}
	w := l.wrote
	l.part, l.wrote = "", false
	return w
}

var words = map[string]string{"done": "Done", "refused": "Refused", "failed": "Failed", "stopped": "Stopped"}

func (l *lines) item(i chat.Item) {
	shown := l.rest()
	switch i.Kind {
	case chat.You:
		if !l.person {
			l.print("You: " + i.Text)
		}
	case chat.Answer:
		if !shown && i.Text != "" {
			l.print("Model:\n" + i.Text)
		}
	case chat.Done, chat.Shell:
		l.print(words[i.State] + ": " + i.Title)
		if i.State != "done" && i.Kind == chat.Done {
			l.print("  " + strings.SplitN(i.Text, "\n", 2)[0])
		}
		if i.Detail != "" && !isDiff(i.Detail) {
			l.print(i.Detail)
		}
	case chat.Summary:
		l.print("Summary, " + i.Title + ":\n" + i.Text)
	case chat.Remark:
		if i.Text != "" {
			l.print(i.Text)
		}
		if i.Detail != "" {
			l.print(i.Detail)
		}
	}
}

func (l *lines) line(ctx context.Context, prompt string) (string, bool) {
	l.mu.Lock()
	_, _ = io.WriteString(l.out, prompt)
	l.mu.Unlock()
	select {
	case s, ok := <-l.in:
		return strings.TrimSpace(s), ok
	case <-ctx.Done():
		return "", false
	}
}

func (l *lines) permit(ctx context.Context, q chat.Question) chat.Decision {
	l.rest()
	if q.Tool == rights.Edit {
		l.print(chat.Difference(q.Edits...))
	}
	if q.Command != "" {
		l.print("Command: " + q.Command)
	}
	if q.Why.Note != "" {
		l.print("Note: " + q.Why.Note)
	}
	if !l.person {
		l.print("Nobody is there to say yes, so the answer is no.")
		return chat.Decision{Say: "nobody was there to answer"}
	}
	what := map[string]string{rights.Edit: "Make this change?", rights.Run: "Run this command?", rights.Read: "Let the model " + q.Title + "?"}[q.Tool]
	s, _ := l.line(ctx, what+" Type yes, always, no, or a reason for no: ")
	switch strings.ToLower(s) {
	case "yes", "y":
		return chat.Decision{Yes: true}
	case "always":
		return chat.Decision{Yes: true, Always: true}
	case "no", "n", "":
		return chat.Decision{}
	}
	return chat.Decision{Say: s}
}

// feed reads lines from the standard input in the background.
func feed(r io.Reader) <-chan string {
	c := make(chan string)
	go func() {
		defer close(c)
		b := bufio.NewReader(r)
		for {
			s, err := b.ReadString('\n')
			if s != "" {
				c <- strings.TrimRight(s, "\r\n")
			}
			if err != nil {
				return
			}
		}
	}()
	return c
}

// Lines runs the program line by line.
func Lines(f *Front, first string, person bool) error {
	l := &lines{out: os.Stdout, in: feed(os.Stdin), person: person}
	leave := false
	f.confirm = func(ctx context.Context, title, text string) bool {
		l.print(text)
		if !person {
			l.print(title + " Nobody is there to say yes, so the answer is no.")
			return false
		}
		s, _ := l.line(ctx, title+" Type yes or no: ")
		return strings.EqualFold(s, "yes") || strings.EqualFold(s, "y")
	}
	f.fresh = func() {
		if its := f.Desk.Session().Look(); len(its) > 0 {
			for _, i := range its {
				l.item(i)
			}
			return
		}
		l.print("A new talk begins.")
	}
	f.theme = func(string) error { return errors.New("there are no colors here") }
	f.quit = func() { leave = true }
	f.Desk.Hands = chat.Hands{Permit: l.permit, Item: l.item, Text: l.text}
	d := f.Desk
	if person {
		m := "no language model"
		if x := d.Model(); x != nil {
			m = "the model " + x.Info().Name
		}
		l.print("Greenbar, " + d.Session().ModeNow() + " mode, " + m + ". Type a question, or /help. An empty line does nothing, /quit leaves.")
	}
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	var last error
	for !leave {
		s, ok := first, true
		if s == "" {
			ctx, stop := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() {
				select {
				case <-sig:
					stop()
				case <-done:
				}
			}()
			prompt := ""
			if person {
				prompt = "> "
			}
			s, ok = l.line(ctx, prompt)
			close(done)
			stop()
		}
		first = ""
		if !ok {
			if person {
				l.print("")
			}
			break
		}
		if s == "" {
			continue
		}
		if person {
			saveHistory(f.Home, d.Folder.Path, s)
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		err := f.Do(ctx, s)
		stop()
		for len(sig) > 0 {
			<-sig
		}
		l.rest()
		if last = err; err != nil {
			l.print("Problem: " + chat.Sentence(err))
		}
	}
	if !person {
		return last
	}
	return nil
}

// Result is what one question for a script came to.
type Result struct {
	Answer   string    `json:"answer"`
	Session  string    `json:"session"`
	Model    string    `json:"model"`
	Mode     string    `json:"mode"`
	Changed  []Changed `json:"changed"`
	Commands []Ran     `json:"commands"`
	Refused  []string  `json:"refused"`
	Dollars  float64   `json:"dollars"`
	Error    string    `json:"error,omitempty"`
}

// Changed is a file that was changed.
type Changed struct {
	Path  string `json:"path"`
	Patch string `json:"patch"`
}

// Ran is a command that ran.
type Ran struct {
	Title string `json:"title"`
	State string `json:"state"`
}

// Once asks one question without anybody at the keyboard. Whatever would need a
// question is refused, unless the call itself allows it. A rule that says never stands.
func Once(ctx context.Context, f *Front, text string, edits, runs bool, note func(string)) Result {
	d := f.Desk
	r := Result{Session: d.Session().ID, Mode: d.Session().ModeNow(), Changed: []Changed{}, Commands: []Ran{}, Refused: []string{}}
	if m := d.Model(); m != nil {
		r.Model = m.Info().Name
	}
	f.confirm = func(context.Context, string, string) bool { return false }
	d.Hands = chat.Hands{
		Permit: func(_ context.Context, q chat.Question) chat.Decision {
			if q.Tool == rights.Edit && edits || q.Tool == rights.Run && runs {
				return chat.Decision{Yes: true}
			}
			return chat.Decision{Say: "this is a script, and nobody is there to answer"}
		},
		Item: func(i chat.Item) {
			r.Dollars += float64(i.Micro) / 1e6
			switch i.Kind {
			case chat.Answer:
				if i.Text != "" {
					r.Answer = i.Text
				}
			case chat.Done:
				note(words[i.State] + ": " + i.Title)
				switch {
				case i.State == "refused":
					r.Refused = append(r.Refused, i.Title)
				case i.Tool == "run_command":
					r.Commands = append(r.Commands, Ran{i.Title, i.State})
				case i.State == "done" && isDiff(i.Detail):
					_, p, _ := strings.Cut(i.Title, " ")
					r.Changed = append(r.Changed, Changed{p, i.Detail})
				}
			case chat.Remark:
				note(i.Text)
			}
		},
	}
	if err := d.Ask(ctx, text); err != nil {
		r.Error = strings.SplitN(err.Error(), "\n", 2)[0]
	}
	return r
}

// Head describes a talk in one line.
func Head(b chat.Brief) string { return fmt.Sprintf("%s  %s", b.ID, b.Title) }
