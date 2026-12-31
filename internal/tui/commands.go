package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/imranbru99/opencode-alternative-source-code/internal/change"
	"github.com/imranbru99/opencode-alternative-source-code/internal/chat"
	"github.com/imranbru99/opencode-alternative-source-code/internal/folder"
	"github.com/imranbru99/opencode-alternative-source-code/internal/home"
	"github.com/imranbru99/opencode-alternative-source-code/internal/link"
	"github.com/imranbru99/opencode-alternative-source-code/internal/outline"
	"github.com/imranbru99/opencode-alternative-source-code/internal/plain"
	"github.com/imranbru99/opencode-alternative-source-code/internal/rights"
	"github.com/imranbru99/opencode-alternative-source-code/internal/veil"
)

// Front is what both kinds of display have in common: the desk, the team, and the words with a slash.
type Front struct {
	Home *home.Home
	Desk *chat.Desk
	Team *link.Team

	confirm func(ctx context.Context, title, text string) bool // shows a text and asks yes or no
	fresh   func()                                             // another talk was opened
	theme   func(name string) error
	quit    func()
}

type command struct{ name, args, about string }

var commands = []command{
	{"help", "", "what you can do here"},
	{"mode", "[plan|build]", "plan: read only. build: edits and commands, after a question"},
	{"model", "[name]", "choose a language model"},
	{"agent", "[name|off]", "work with instructions from your team"},
	{"undo", "", "take back the last change to a file"},
	{"redo", "", "make it again"},
	{"changes", "", "what was changed in this project"},
	{"patch", "file", "make the changes of a patch, after a question"},
	{"note", "text", "add a line to GREENBAR.md, which the model always reads"},
	{"find", "text", "search the project, without a model"},
	{"where", "name", "where a name is declared and used"},
	{"outline", "file", "what a file declares"},
	{"context", "", "what fills the memory of the model"},
	{"compact", "", "replace the talk so far by a summary"},
	{"rights", "[command]", "which rules hold, or what holds for one command"},
	{"trust", "[off]", "let greenbar.json allow things without a question"},
	{"team", "", "the connection to your team"},
	{"share", "[team]", "send this talk to the server of your team, after you have read it"},
	{"sessions", "", "earlier talks about this project"},
	{"resume", "number", "go on with an earlier talk"},
	{"new", "", "begin a new talk"},
	{"theme", "night|paper|plain", "colors"},
	{"quit", "", "leave"},
}

// words lists what can be typed after a slash, with the commands of the team.
func (f *Front) words() []command {
	out := slices.Clone(commands)
	if f.Team != nil {
		for _, r := range f.Team.Now.Recipes {
			if r.Kind == "command" {
				out = append(out, command{r.Name, "[text]", r.About + " (from your team, version " + fmt.Sprint(r.Version) + ")"})
			}
		}
	}
	return out
}

// Do carries out one line of the developer: a question, a command with a slash, or a line for the shell with an exclamation mark.
func (f *Front) Do(ctx context.Context, l string) error {
	if c, ok := strings.CutPrefix(l, "!"); ok && strings.TrimSpace(c) != "" {
		return f.Desk.Shell(ctx, strings.TrimSpace(c))
	}
	if t, ok := strings.CutPrefix(l, "//"); ok {
		return f.Desk.Ask(ctx, "/"+t)
	}
	if !strings.HasPrefix(l, "/") || strings.Contains(strings.Fields(l)[0][1:], "/") { // /etc/hosts is no command
		return f.Desk.Ask(ctx, l)
	}
	name, rest, _ := strings.Cut(l[1:], " ")
	return f.slash(ctx, strings.TrimSpace(name), strings.TrimSpace(rest))
}

func (f *Front) say(text, detail string) { f.Desk.Say(text, detail) }

func (f *Front) slash(ctx context.Context, name, rest string) error {
	d := f.Desk
	need := func(what string) error { return fmt.Errorf("write /%s and %s", name, what) }
	switch name {
	case "help", "":
		var b strings.Builder
		for _, c := range f.words() {
			fmt.Fprintf(&b, "%s %s\n", plain.Pad("/"+c.name+" "+c.args, 26), c.about)
		}
		b.WriteString("\n!command                   run a command yourself\nTab                        plan or build\nCtrl-P                     insert the name of a file\nCtrl-J, Alt-Enter          new line\nPage up, page down         older rows\nCtrl-O                     show long results in full\nEsc, Ctrl-C                stop the answer\nCtrl-C twice, Ctrl-D       leave")
		f.say("Ask something about the project, or use one of these:", b.String())
	case "mode":
		if rest == "" {
			rest = map[string]string{"plan": "build", "build": "plan"}[d.Session().ModeNow()]
		}
		if rest != "plan" && rest != "build" {
			return errors.New("there are two modes: plan and build")
		}
		d.Session().SetMode(rest)
		f.say(map[string]string{"plan": "Plan: the model can read and search, nothing else.", "build": "Build: the model can also propose edits and commands. You are asked first."}[rest], "")
	case "model":
		if rest != "" {
			if err := d.Use(rest); err != nil {
				return err
			}
			f.say("Now working with "+d.Model().Info().Name+".", "")
			return nil
		}
		if len(d.Models) == 0 {
			return chat.ErrNoModel
		}
		var b strings.Builder
		now := d.Model().Info()
		for _, m := range d.Models {
			i := m.Info()
			mark := "  "
			if i == now {
				mark = "* "
			}
			fmt.Fprintf(&b, "%s%s %s, %d tokens\n", mark, plain.Pad(plain.Line(i.Name), 20), plain.Line(i.From), i.Window)
		}
		f.say("Models. Choose one with /model name.", b.String())
	case "agent":
		return f.agent(ctx, rest)
	case "undo", "redo":
		_, err := d.Turn(name == "undo")
		return err
	case "changes":
		es, err := d.Journal.List()
		if err != nil {
			return err
		}
		if len(es) == 0 {
			f.say("Nothing was changed in this project yet.", "")
			return nil
		}
		var b strings.Builder
		for _, e := range es[max(0, len(es)-30):] {
			x, y := d.Journal.Text(e)
			add, del := change.Count(change.Diff(x, y, 0))
			state := ""
			if e.Undone {
				state = "  taken back"
			}
			fmt.Fprintf(&b, "%s  +%-4d -%-4d %s%s\n", time.Unix(e.At, 0).Format("2 Jan 15:04"), add, del, plain.Line(e.Path), state)
		}
		f.say("Changes, the latest last. /undo takes back one after the other.", b.String())
	case "patch":
		if rest == "" {
			return need("the name of a file with a patch, as git diff writes it")
		}
		t, err := readFile(d.Folder, rest)
		if err != nil {
			return err
		}
		return d.Patch(ctx, t)
	case "note":
		if rest == "" {
			return need("what the model should always know")
		}
		old, mode, err := d.Folder.Read("GREENBAR.md")
		e := change.Edit{Path: "GREENBAR.md", Old: old, Mode: mode, New: errors.Is(err, os.ErrNotExist)}
		if err != nil && !e.New {
			return err
		}
		if e.Now = old; e.New {
			e.Now = "# Notes for the model\n\n"
		} else if !strings.HasSuffix(old, "\n") {
			e.Now += "\n"
		}
		e.Now += "- " + strings.Join(strings.Fields(rest), " ") + "\n"
		if err := d.Make(ctx, "note", "add a note", e); err != nil {
			return err
		}
		d.Reload()
	case "find", "where":
		if rest == "" {
			return need("what you look for")
		}
		allow := func(p string) bool { return d.Book().Path(rights.Read, p).Say != rights.Never }
		var hs []outline.Hit
		var more bool
		var err error
		if name == "find" {
			hs, more, err = outline.Search(ctx, d.Folder, ".", rest, 200, allow)
		} else {
			hs, more, err = outline.Uses(ctx, d.Folder, rest, 200, allow)
		}
		if err != nil {
			return err
		}
		f.say(count(len(hs), more, name == "where", rest), Hits(hs))
	case "outline":
		if rest == "" {
			return need("the name of a file")
		}
		p, err := d.Folder.Real(strings.TrimPrefix(rest, "@"))
		if err != nil {
			return err
		}
		t, _, err := d.Folder.Read(p)
		if err != nil {
			return err
		}
		f.say(p, chat.Outline(p, t))
	case "context":
		m := d.Meter()
		if m.Window == 0 {
			m.Window = 128000
		}
		var b strings.Builder
		for _, p := range m.Parts {
			fmt.Fprintf(&b, "%s %7d  %s\n", plain.Pad(p.Name, 13), p.Tokens, bar(p.Tokens*100/max(1, m.Used), 30))
		}
		fmt.Fprintf(&b, "%s %7d  of %d\n", plain.Pad("together", 13), m.Used, m.Window)
		f.say(fmt.Sprintf("The memory of the model is %d%% full (estimated).", m.Percent()), b.String())
	case "compact":
		return d.Compact(ctx)
	case "rights":
		if rest != "" {
			f.say(plain.Line(rest)+": "+d.Book().Command(rest).String(), "")
			return nil
		}
		f.say("Rules. The last one that fits decides, but a never always wins, and your team can only make it stricter.", Rules(d))
	case "trust":
		if rest == "off" {
			if err := d.Trust(nil); err != nil {
				return err
			}
			f.say("greenbar.json is not trusted any more. Every edit and command is asked about.", "")
			return nil
		}
		d.Reload()
		file, broken := d.Project()
		if file == nil && broken == nil {
			return errors.New("this project has no greenbar.json; “greenbar init” writes one")
		}
		if broken != nil {
			return broken
		}
		if d.Book().Trusted {
			f.say("greenbar.json is trusted already.", "")
			return nil
		}
		if !f.confirm(ctx, "Trust these rules?", "This project asks for the rights below. Rules that say always would hold without a question. When the file changes, you will be asked again.\n\n"+string(file)) {
			return errors.New("nothing was changed")
		}
		if err := d.Trust(file); err != nil {
			return err
		}
		f.say("The rules of greenbar.json now hold.", "")
	case "team":
		f.say(TeamStatus(f.Team), "")
	case "share":
		return f.share(ctx, rest == "team")
	case "sessions":
		bs, err := chat.Sessions(f.Home, d.Folder.Path)
		if err != nil {
			return err
		}
		if len(bs) == 0 {
			f.say("There are no earlier talks about this project.", "")
			return nil
		}
		var b strings.Builder
		for i, s := range bs[:min(len(bs), 30)] {
			here := ""
			if s.ID == d.Session().ID {
				here = "  (this one)"
			}
			fmt.Fprintf(&b, "%3d  %s  %s%s\n", i+1, time.Unix(s.Touched, 0).Format("2 Jan 15:04"), s.Title, here)
		}
		f.say("Go on with one of them: /resume number", b.String())
	case "resume":
		bs, err := chat.Sessions(f.Home, d.Folder.Path)
		if err != nil {
			return err
		}
		n := 0
		_, _ = fmt.Sscan(rest, &n)
		if n < 1 || n > len(bs) {
			return errors.New("write /resume and a number from /sessions")
		}
		if bs[n-1].ID == d.Session().ID {
			return errors.New("this talk is open already")
		}
		s, err := chat.LoadSession(f.Home, bs[n-1].ID)
		if err == nil {
			err = d.Switch(s)
		}
		if err != nil {
			return err
		}
		f.fresh()
	case "new":
		if err := d.Switch(chat.NewSession(f.Home, d.Folder.Path, d.Session().ModeNow())); err != nil {
			return err
		}
		f.fresh()
	case "theme":
		if err := f.theme(rest); err != nil {
			return err
		}
	case "quit", "exit":
		f.quit()
	default:
		return f.recipe(ctx, name, rest)
	}
	return nil
}

func count(n int, more, where bool, what string) string {
	w := "lines with"
	if where {
		w = "places with"
	}
	if n == 1 {
		w = strings.Replace(strings.Replace(w, "lines", "line", 1), "places", "place", 1)
	}
	s := fmt.Sprintf("%d %s “%s”", n, w, plain.Line(what))
	if more {
		s = "More than " + s
	}
	return s
}

// Hits writes found lines, grouped by file.
func Hits(hs []outline.Hit) string {
	var b strings.Builder
	last := ""
	for _, h := range hs {
		if h.Path != last {
			if last = h.Path; b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(plain.Line(h.Path) + "\n")
		}
		mark := " "
		if h.Def {
			mark = "="
		}
		fmt.Fprintf(&b, "%6d %s %s\n", h.Line, mark, h.Text)
	}
	return b.String()
}

// Rules writes the rules in force.
func Rules(d *chat.Desk) string {
	var b strings.Builder
	bk := d.Book()
	part := func(title string, rs []rights.Rule) {
		if len(rs) == 0 {
			return
		}
		b.WriteString(title + "\n")
		for _, r := range rs {
			note := ""
			if r.Note != "" {
				note = "  " + plain.Line(r.Note)
			}
			fmt.Fprintf(&b, "  %-6s %s %s%s\n", r.Say, r.Tool, plain.Pad(plain.Line(r.Match), 24), note)
		}
	}
	part("Built in", rights.Basic)
	part("Yours, from config.json", bk.Own)
	t := "This project, from greenbar.json"
	if !bk.Trusted && (rights.File{Rights: bk.Project}).Loosens() {
		t += " (not trusted: always counts as ask; see /trust)"
	}
	part(t, bk.Project)
	part("Your team", bk.Team)
	return b.String()
}

// TeamStatus says how the connection to the team is.
func TeamStatus(t *link.Team) string {
	if t == nil {
		return "Not connected to a team. Connect with: greenbar connect https://…"
	}
	if t.Now.Team == "" {
		return "Connected to " + t.URL() + ", but the server has not answered yet."
	}
	s := fmt.Sprintf("%s as %s, at %s.\n%d models, %d shared commands and agents, %d rules.", t.Now.Team, t.Now.Person, t.URL(), len(t.Now.Models), len(t.Now.Recipes), len(t.Now.Rules))
	if t.Now.Ceiling >= 0 {
		s += fmt.Sprintf("\nUsed this month: %s of %s.", Dollars(t.Now.Spent), Dollars(t.Now.Ceiling))
	}
	if t.Old {
		s += "\nThe server did not answer just now. The last known rules stay in force."
	}
	return s
}

// Dollars writes millionths of a dollar.
func Dollars(micro int64) string {
	if micro > 0 && micro < 10000 {
		return "less than $0.01"
	}
	return fmt.Sprintf("$%.2f", float64(micro)/1e6)
}

func readFile(f *folder.Folder, p string) (string, error) {
	// the developer names this file in person, so it may lie anywhere
	if !filepath.IsAbs(p) {
		p = filepath.Join(f.Path, p)
	}
	st, err := os.Stat(p)
	if err != nil {
		return "", errors.New("there is no such file")
	}
	if !st.Mode().IsRegular() || st.Size() > folder.MaxFile*4 {
		return "", errors.New("this file is too large, or not a regular file")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return "", errors.New("this file cannot be read")
	}
	if !folder.IsText(b) {
		return "", folder.ErrBinary
	}
	return string(b), nil
}

func (f *Front) find(kind, name string) *link.Recipe {
	if f.Team != nil {
		for i, r := range f.Team.Now.Recipes {
			if r.Kind == kind && strings.EqualFold(r.Name, name) {
				return &f.Team.Now.Recipes[i]
			}
		}
	}
	return nil
}

// known shows a text from the team before its first use, and again after every change.
func (f *Front) known(ctx context.Context, r *link.Recipe) bool {
	key := r.Text + "\x00" + strings.Join(r.Tools, ",")
	if f.Home.Seen(r.Kind+" "+r.Name, key, false) {
		return true
	}
	head := fmt.Sprintf("“%s” comes from your team, version %d. You have not used this text before:\n\n", r.Name, r.Version)
	if r.Kind == "agent" {
		head = fmt.Sprintf("“%s” comes from your team, version %d. It may %s, and never more than your own rules allow. You have not used this text before:\n\n", r.Name, r.Version, strings.Join(r.Tools, ", "))
	}
	if !f.confirm(ctx, "Use this text?", head+r.Text) {
		return false
	}
	return f.Home.Seen(r.Kind+" "+r.Name, key, true)
}

func (f *Front) recipe(ctx context.Context, name, rest string) error {
	r := f.find("command", name)
	if r == nil {
		return errors.New("there is no command /" + plain.Cut(plain.Line(name), 40) + "; /help lists them")
	}
	if f.Desk.Model() == nil {
		return chat.ErrNoModel
	}
	if !f.known(ctx, r) {
		return errors.New("nothing was sent")
	}
	text := r.Text
	if strings.Contains(text, "$INPUT") {
		text = strings.ReplaceAll(text, "$INPUT", rest)
	} else if rest != "" {
		text += "\n\n" + rest
	}
	return f.Desk.Ask(ctx, text)
}

func (f *Front) agent(ctx context.Context, name string) error {
	if name == "" {
		var b strings.Builder
		if f.Team != nil {
			for _, r := range f.Team.Now.Recipes {
				if r.Kind == "agent" {
					fmt.Fprintf(&b, "%s may %s. %s\n", plain.Pad(r.Name, 18), strings.Join(r.Tools, ", "), r.About)
				}
			}
		}
		if b.Len() == 0 {
			return errors.New("your team has no agents, or this computer is not connected to a team")
		}
		f.say("Agents of your team. /agent name puts one to work, /agent off ends it.", b.String())
		return nil
	}
	if name == "off" {
		f.Desk.SetAgent(nil)
		f.say("No agent is at work any more.", "")
		return nil
	}
	r := f.find("agent", name)
	if r == nil {
		return errors.New("there is no agent with this name; /agent lists them")
	}
	if !f.known(ctx, r) {
		return errors.New("nothing was changed")
	}
	f.Desk.SetAgent(&chat.Agent{Name: r.Name, Text: r.Text, Tools: r.Tools, Version: r.Version})
	if r.Model != "" {
		_ = f.Desk.Use(r.Model)
	}
	f.say(fmt.Sprintf("%s is at work, version %d. It may %s.", r.Name, r.Version, strings.Join(r.Tools, ", ")), "")
	return nil
}

// Prepare builds what would be shared: secrets hidden, names of folders shortened, contents of files that were only read left out.
func Prepare(s *chat.Session, root string) (es []link.Entry, hidden int) {
	hd, _ := os.UserHomeDir()
	clean := func(t string) string {
		t, n := veil.Text(veil.Paths(t, root, hd))
		hidden += n
		return plain.Text(t)
	}
	for _, i := range s.Look() {
		e := link.Entry{Kind: i.Kind, At: i.At, State: i.State, Title: clean(i.Title)}
		switch i.Kind {
		case chat.Remark:
			continue
		case chat.Done:
			e.Detail = clean(i.Detail)
		case chat.Shell:
			if !strings.HasPrefix(i.Text, "$ ") {
				e.Text = clean(i.Text)
			}
			e.Detail = clean(i.Detail)
		case chat.Answer:
			if strings.TrimSpace(i.Text) == "" {
				continue
			}
			e.Text = clean(i.Text)
		default:
			e.Text = clean(i.Text)
		}
		es = append(es, e)
	}
	return es, hidden
}

// Preview writes everything that would be sent, so that a person can read it.
func Preview(title string, es []link.Entry) string {
	var b strings.Builder
	b.WriteString("Title: " + title + "\n")
	for _, e := range es {
		b.WriteString("\n[" + e.Kind)
		if e.State != "" {
			b.WriteString(", " + e.State)
		}
		b.WriteString("]")
		if e.Title != "" {
			b.WriteString(" " + e.Title)
		}
		b.WriteString("\n")
		for _, t := range []string{e.Text, e.Detail} {
			if t != "" {
				b.WriteString(strings.TrimRight(t, "\n") + "\n")
			}
		}
	}
	return b.String()
}

func (f *Front) share(ctx context.Context, team bool) error {
	if f.Team == nil {
		return errors.New("sharing needs the server of a team; connect with: greenbar connect https://…")
	}
	s := f.Desk.Session()
	es, hidden := Prepare(s, f.Desk.Folder.Path)
	if len(es) == 0 {
		return errors.New("there is nothing to share yet")
	}
	title, n := veil.Text(s.Name())
	who := "only you can see it there until you share it further"
	if team {
		who = "everybody in " + f.Team.Now.Team + " can read it there"
	}
	head := fmt.Sprintf("This text would be sent to %s; %s.\n%d parts that looked like secrets are hidden. Read it: a program cannot find every secret.\n\n", f.Team.URL(), who, hidden+n)
	if !f.confirm(ctx, "Send this text?", head+Preview(title, es)) {
		return errors.New("nothing was sent")
	}
	u, err := f.Team.Share(ctx, title, es, team)
	if err != nil {
		return err
	}
	f.say("Shared: "+u, "")
	return nil
}
