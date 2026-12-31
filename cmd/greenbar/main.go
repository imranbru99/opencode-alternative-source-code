// Command greenbar is a helper for code that lives in the terminal.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/imranbru99/opencode-alternative-source-code/internal/change"
	"github.com/imranbru99/opencode-alternative-source-code/internal/chat"
	"github.com/imranbru99/opencode-alternative-source-code/internal/folder"
	"github.com/imranbru99/opencode-alternative-source-code/internal/home"
	"github.com/imranbru99/opencode-alternative-source-code/internal/link"
	"github.com/imranbru99/opencode-alternative-source-code/internal/outline"
	"github.com/imranbru99/opencode-alternative-source-code/internal/plain"
	"github.com/imranbru99/opencode-alternative-source-code/internal/rights"
	"github.com/imranbru99/opencode-alternative-source-code/internal/screen"
	"github.com/imranbru99/opencode-alternative-source-code/internal/tui"
)

const version = "1.0.0"

const usage = `Greenbar: your code, line by line, and your yes before it changes.

  greenbar                      open the project you are in
  greenbar -c                   go on with the last talk
  greenbar ask "question"       one answer, for scripts; --json for all of it

Without a language model:
  greenbar find text            lines that contain a text
  greenbar where name           where a name is declared and used
  greenbar outline file         what a file declares
  greenbar apply file.patch     make the changes of a patch after a question
  greenbar changes              what was changed through this program
  greenbar undo, redo           take back the last change, make it again

The project:
  greenbar init                 write greenbar.json and GREENBAR.md
  greenbar rights [command]     which rules hold
  greenbar trust [off]          let greenbar.json allow things without a question
  greenbar sessions             earlier talks

Your team:
  greenbar connect https://…    connect this computer
  greenbar status               models, commands and rules of the team
  greenbar disconnect           leave the team on this computer

Flags stand before the words they belong to:
  greenbar [-C folder] [-c] [--plain] [--mode plan|build] [--model name]
  greenbar ask [--json] [--mode plan|build] [--model name] [--edits] [--commands] "question"
  greenbar apply [--yes] file.patch
`

type exit int

func (e exit) Error() string { return "" }

func main() {
	err := run(os.Args[1:])
	var code exit
	switch {
	case err == nil:
	case errors.As(err, &code):
		os.Exit(int(code))
	default:
		fmt.Fprintln(os.Stderr, "greenbar: "+plain.Text(err.Error()))
		os.Exit(1)
	}
}

func out(s string) { fmt.Println(strings.TrimRight(plain.Text(s), "\n")) }

func run(args []string) error {
	fs := flag.NewFlagSet("greenbar", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dir := fs.String("C", ".", "")
	again := fs.Bool("c", false, "")
	line := fs.Bool("plain", false, "")
	mode := fs.String("mode", "", "")
	model := fs.String("model", "", "")
	ver := fs.Bool("version", false, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Print(usage)
			return nil
		}
		fmt.Fprintf(os.Stderr, "greenbar: %v\n\n%s", err, usage)
		return exit(2)
	}
	if *ver {
		fmt.Println("greenbar " + version)
		return nil
	}
	h, err := home.Open()
	if err != nil {
		return err
	}
	rest := fs.Args()
	word := ""
	if len(rest) > 0 {
		word, rest = rest[0], rest[1:]
	}
	all := strings.Join(rest, " ")
	switch word {
	case "help":
		fmt.Print(usage)
		return nil
	case "version":
		fmt.Println("greenbar " + version)
		return nil
	case "connect":
		return connect(h, all)
	case "disconnect":
		t, err := link.Open(h)
		if err != nil {
			return err
		}
		if t == nil {
			return errors.New("this computer is not connected to a team")
		}
		if err := t.Leave(context.Background()); err != nil {
			fmt.Println("The connection was removed here, but the server did not answer. Revoke this device there as well: " + t.URL() + "/app/devices")
			return nil
		}
		fmt.Println("Disconnected.")
		return nil
	case "status":
		t, err := link.Open(h)
		if err != nil {
			return err
		}
		if t != nil {
			if err := t.Refresh(context.Background()); errors.Is(err, link.ErrRevoked) {
				return err
			}
		}
		out(tui.TeamStatus(t))
		return nil
	}
	known := []string{"", "ask", "find", "where", "outline", "apply", "changes", "undo", "redo", "init", "rights", "trust", "sessions", "resume"}
	ok := false
	for _, k := range known {
		ok = ok || k == word
	}
	if !ok {
		fmt.Fprintf(os.Stderr, "greenbar: there is no command %q\n\n%s", plain.Line(word), usage)
		return exit(2)
	}
	if *mode != "" && *mode != "plan" && *mode != "build" {
		return errors.New("there are two modes: plan and build")
	}
	f, err := folder.Open(folder.Find(*dir))
	if err != nil {
		return errors.New("this folder cannot be opened: " + *dir)
	}
	defer func() { _ = f.Close() }()
	f.Shut(h.Dir)
	switch word {
	case "init":
		return initProject(f)
	case "sessions":
		bs, err := chat.Sessions(h, f.Path)
		if err != nil {
			return err
		}
		if len(bs) == 0 {
			fmt.Println("There are no earlier talks about this project.")
		}
		for _, b := range bs {
			out(time.Unix(b.Touched, 0).Format("2 Jan 2006 15:04") + "  " + tui.Head(b))
		}
		return nil
	}
	// what works without a talk
	m := *mode
	if m == "" {
		m = "build"
	}
	s := chat.NewSession(h, f.Path, m)
	if word == "resume" {
		if s, err = chat.LoadSession(h, all); err != nil {
			return err
		}
		if s.Root != f.Path {
			return errors.New("this talk is about another project: " + s.Root)
		}
	}
	if *again && word == "" {
		bs, err := chat.Sessions(h, f.Path)
		if err != nil {
			return err
		}
		if len(bs) == 0 {
			return errors.New("there is no earlier talk about this project")
		}
		if s, err = chat.LoadSession(h, bs[0].ID); err != nil {
			return err
		}
	}
	if *mode != "" {
		s.Mode = *mode
	}
	d, err := chat.NewDesk(h, f, s, nil)
	if err != nil {
		return err
	}
	switch word {
	case "undo", "redo":
		t, err := d.Turn(word == "undo")
		if err == nil {
			out(t)
		}
		return err
	case "changes":
		return changes(d)
	case "find", "where", "outline":
		return look(d, word, all)
	case "trust":
		return trust(d, all)
	}
	t, err := link.Open(h)
	if err != nil {
		return err
	}
	if t != nil {
		ctx, stop := context.WithTimeout(context.Background(), 8*time.Second)
		err := t.Refresh(ctx)
		stop()
		if err != nil {
			fmt.Fprintln(os.Stderr, "greenbar: "+err.Error())
		}
		d.SetTeam(t.Now.Rules)
	}
	switch word {
	case "rights":
		if all != "" {
			out(all + ": " + d.Book().Command(all).String())
			return nil
		}
		if _, err := d.Project(); err != nil {
			return err
		}
		out(tui.Rules(d))
		return nil
	case "apply":
		return apply(d, rest)
	}
	if err := models(h, d, t); err != nil {
		return err
	}
	if *model != "" {
		if err := d.Use(*model); err != nil {
			return err
		}
	}
	front := &tui.Front{Home: h, Desk: d, Team: t}
	if word == "ask" {
		return ask(h, front, rest)
	}
	if err := s.Hold(h); err != nil {
		return err
	}
	defer func() { d.Session().Close() }()
	person := screen.IsTerminal()
	if *line || !person || os.Getenv("TERM") == "dumb" {
		return tui.Lines(front, "", person)
	}
	return tui.Full(front, "")
}

// models lists the models of the team and those of the developer.
func models(h *home.Home, d *chat.Desk, t *link.Team) error {
	cfg, err := h.Config()
	if err != nil {
		return err
	}
	for _, m := range cfg.Models {
		n := m.Name
		if n == "" {
			n = m.Model
		}
		x := &chat.Direct{Name: n, Base: m.URL, Key: m.Secret(), Model: m.Model, Window: m.Window, In: m.In, Out: m.Out}
		if err := x.Check(); err != nil {
			return err
		}
		d.Models = append(d.Models, x)
	}
	if t != nil {
		d.Models = append(d.Models, t.Models()...)
	}
	if cfg.Use != "" {
		return d.Use(cfg.Use)
	}
	return nil
}

func look(d *chat.Desk, word, what string) error {
	if what == "" {
		return fmt.Errorf("write greenbar %s and what you look for", word)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	allow := func(p string) bool { return d.Book().Path(rights.Read, p).Say != rights.Never }
	var hs []outline.Hit
	var more bool
	var err error
	switch word {
	case "outline":
		p, err := d.Folder.Real(what)
		if err != nil {
			return err
		}
		t, _, err := d.Folder.Read(p)
		if err != nil {
			return err
		}
		out(chat.Outline(p, t))
		return nil
	case "find":
		hs, more, err = outline.Search(ctx, d.Folder, ".", what, 2000, allow)
	default:
		hs, more, err = outline.Uses(ctx, d.Folder, what, 2000, allow)
	}
	if err != nil {
		return err
	}
	for _, x := range hs {
		def := ""
		if x.Def {
			def = "  (declared here)"
		}
		out(fmt.Sprintf("%s:%d: %s%s", plain.Line(x.Path), x.Line, x.Text, def))
	}
	if more {
		fmt.Fprintln(os.Stderr, "greenbar: there is more")
	}
	if len(hs) == 0 {
		return exit(1)
	}
	return nil
}

func changes(d *chat.Desk) error {
	es, err := d.Journal.List()
	if err != nil {
		return err
	}
	if len(es) == 0 {
		fmt.Println("Nothing was changed in this project yet.")
	}
	for _, e := range es {
		x, y := d.Journal.Text(e)
		a, b := change.Count(change.Diff(x, y, 0))
		state := ""
		if e.Undone {
			state = "  taken back"
		}
		out(fmt.Sprintf("%s  +%d -%d  %s%s", time.Unix(e.At, 0).Format("2 Jan 2006 15:04"), a, b, plain.Line(e.Path), state))
	}
	return nil
}

func yes(question string) bool {
	if !screen.IsTerminal() {
		return false
	}
	fmt.Print(question + " Type yes or no: ")
	var s string
	_, _ = fmt.Scanln(&s)
	return strings.EqualFold(s, "yes") || strings.EqualFold(s, "y")
}

func trust(d *chat.Desk, word string) error {
	if word == "off" {
		if err := d.Trust(nil); err != nil {
			return err
		}
		fmt.Println("greenbar.json is not trusted any more.")
		return nil
	}
	file, broken := d.Project()
	if file == nil && broken == nil {
		return errors.New("this project has no greenbar.json; “greenbar init” writes one")
	}
	if broken != nil {
		return broken
	}
	if d.Book().Trusted {
		fmt.Println("greenbar.json is trusted already.")
		return nil
	}
	out(string(file))
	if !yes("Rules that say always would hold without a question. Trust this file?") {
		return errors.New("nothing was changed; a person has to say yes to this in a terminal")
	}
	if err := d.Trust(file); err != nil {
		return err
	}
	fmt.Println("The rules of greenbar.json now hold.")
	return nil
}

func apply(d *chat.Desk, args []string) error {
	fs := flag.NewFlagSet("apply", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sure := fs.Bool("yes", false, "")
	if fs.Parse(args) != nil || fs.NArg() != 1 {
		return errors.New("write greenbar apply [--yes] file.patch, or - to read the patch from the input")
	}
	var b []byte
	var err error
	if n := fs.Arg(0); n == "-" {
		b, err = io.ReadAll(io.LimitReader(os.Stdin, 16<<20))
	} else {
		b, err = os.ReadFile(n)
	}
	if err != nil {
		return errors.New("the patch cannot be read")
	}
	if !folder.IsText(b) {
		return folder.ErrBinary
	}
	d.Hands.Permit = func(_ context.Context, q chat.Question) chat.Decision {
		out(chat.Difference(q.Edits...))
		return chat.Decision{Yes: *sure || fs.Arg(0) != "-" && yes("Make these changes?")}
	}
	if err := d.Patch(context.Background(), string(b)); err != nil {
		return err
	}
	fmt.Println("Done. “greenbar undo” takes it back.")
	return nil
}

func ask(h *home.Home, f *tui.Front, args []string) error {
	fs := flag.NewFlagSet("ask", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	js := fs.Bool("json", false, "")
	edits := fs.Bool("edits", false, "")
	runs := fs.Bool("commands", false, "")
	mode := fs.String("mode", "", "")
	model := fs.String("model", "", "")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w; “greenbar help” shows how to ask", err)
	}
	if *mode != "" {
		if *mode != "plan" && *mode != "build" {
			return errors.New("there are two modes: plan and build")
		}
		f.Desk.Session().SetMode(*mode)
	}
	if *model != "" {
		if err := f.Desk.Use(*model); err != nil {
			return err
		}
	}
	q := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if q == "" || q == "-" {
		b, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		if err != nil || !folder.IsText(b) || strings.TrimSpace(string(b)) == "" {
			return errors.New("write a question, or give one as input")
		}
		q = strings.TrimSpace(string(b))
	}
	if f.Desk.Model() == nil && !*js {
		return chat.ErrNoModel
	}
	if err := f.Desk.Session().Hold(h); err != nil {
		return err
	}
	defer f.Desk.Session().Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	r := tui.Once(ctx, f, q, *edits, *runs, func(s string) {
		if !*js {
			fmt.Fprintln(os.Stderr, plain.Text(s))
		}
	})
	if *js {
		b, err := json.MarshalIndent(r, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(b))
	} else if r.Answer != "" {
		out(r.Answer)
	}
	switch {
	case ctx.Err() != nil:
		return exit(130)
	case r.Error != "" && *js:
		return exit(1)
	case r.Error != "":
		return errors.New(r.Error)
	}
	return nil
}

func initProject(f *folder.Folder) error {
	const rulesFile = `{
  "rights": [
    {"tool": "read", "match": "**", "say": "always"},
    {"tool": "edit", "match": "**", "say": "ask"},
    {"tool": "run", "match": "git status", "say": "always"},
    {"tool": "run", "match": "git diff", "say": "always"},
    {"tool": "run", "match": "git push *", "say": "never"},
    {"tool": "run", "match": "rm *", "say": "never"}
  ]
}
`
	const notes = "# Notes for the model\n\nWrite here what somebody new to this project has to know: how to build and test it,\nwhich words it uses, what should stay as it is. The model reads this file with every question.\n"
	for _, x := range [][2]string{{"greenbar.json", rulesFile}, {"GREENBAR.md", notes}} {
		if _, _, err := f.Raw(x[0]); err == nil {
			fmt.Println(x[0] + " is there already.")
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := f.Write(x[0], []byte(x[1]), 0o644); err != nil {
			return err
		}
		fmt.Println("Wrote " + x[0] + ".")
	}
	fmt.Println("Read greenbar.json, change what you like, then say: greenbar trust")
	return nil
}

func connect(h *home.Home, address string) error {
	if address == "" {
		return errors.New("write greenbar connect and the address of your server, for example https://code.example.com")
	}
	if s, err := h.Server(); err != nil {
		return err
	} else if s != nil {
		return errors.New("this computer is connected to " + s.URL + "; leave it first with: greenbar disconnect")
	}
	name, _ := os.Hostname()
	if name == "" {
		name = "computer"
	}
	name = strings.TrimSuffix(filepath.Base(name), ".local")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	p, err := link.Begin(ctx, address, name)
	if err != nil {
		return err
	}
	fmt.Printf("Sign in at %s\nand type this code:  %s\n\nWaiting. Ctrl-C stops.\n", p.URL, p.Code)
	t, err := p.Wait(ctx, h)
	if err != nil {
		return err
	}
	if err := t.Refresh(ctx); err != nil {
		return err
	}
	out(tui.TeamStatus(t))
	return nil
}
