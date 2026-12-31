package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/imranbru99/opencode-alternative-source-code/internal/change"
	"github.com/imranbru99/opencode-alternative-source-code/internal/folder"
	"github.com/imranbru99/opencode-alternative-source-code/internal/outline"
	"github.com/imranbru99/opencode-alternative-source-code/internal/plain"
	"github.com/imranbru99/opencode-alternative-source-code/internal/rights"
)

type param struct{ name, kind, about string }

type tool struct {
	name, right, about string
	need               []param
	may                []param
}

var allTools = []tool{
	{"list_files", rights.Read, "List the files below a folder of the project.", nil, []param{{"path", "string", "folder, . for the whole project"}}},
	{"read_file", rights.Read, "Read a text file. Long files come in parts; ask for the next one with from.", []param{{"path", "string", "file"}}, []param{{"from", "integer", "first line, 1 if left out"}, {"lines", "integer", "how many lines, 400 at most"}}},
	{"search", rights.Read, "Find lines that contain a text, without regard to case.", []param{{"text", "string", "what to look for, not a pattern"}}, []param{{"path", "string", "only below this folder"}}},
	{"outline", rights.Read, "List what a file declares, with line numbers.", []param{{"path", "string", "file"}}, nil},
	{"where_used", rights.Read, "Find where a function, type or variable is declared and used.", []param{{"name", "string", "the name, exactly"}}, nil},
	{"edit_file", rights.Edit, "Replace one passage of a file. The old passage must be copied exactly, without line numbers, and stand in the file exactly once.", []param{{"path", "string", "file"}, {"old", "string", "passage to replace"}, {"new", "string", "what takes its place"}}, nil},
	{"write_file", rights.Edit, "Create a file, or replace all of its text. Read an existing file first.", []param{{"path", "string", "file"}, {"content", "string", "the whole text"}}, nil},
	{"delete_file", rights.Edit, "Delete a file.", []param{{"path", "string", "file"}}, nil},
	{"run_command", rights.Run, "Run one command in the folder of the project. It gets no input. Use simple commands without joining them.", []param{{"command", "string", "the line for the shell"}}, nil},
}

func (d *Desk) tools() (out []Tool) {
	for _, t := range allTools {
		if !d.may(t.right) {
			continue
		}
		props, need := map[string]any{}, []string{}
		for _, p := range t.need {
			props[p.name] = map[string]string{"type": p.kind, "description": p.about}
			need = append(need, p.name)
		}
		for _, p := range t.may {
			props[p.name] = map[string]string{"type": p.kind, "description": p.about}
		}
		x := Tool{Type: "function"}
		x.Function.Name, x.Function.Description = t.name, t.about
		x.Function.Parameters = map[string]any{"type": "object", "properties": props, "required": need}
		out = append(out, x)
	}
	return out
}

type args map[string]string

func parseArgs(s string) (args, error) {
	if strings.TrimSpace(s) == "" {
		return args{}, nil
	}
	var raw map[string]any
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	if err := d.Decode(&raw); err != nil {
		return nil, errors.New("the arguments are not a JSON object")
	}
	a := args{}
	for k, v := range raw {
		switch v := v.(type) {
		case string:
			a[k] = v
		case json.Number:
			a[k] = v.String()
		case nil:
		default:
			return nil, fmt.Errorf("the argument %s must be a text or a number", plain.Line(k))
		}
	}
	return a, nil
}

func (a args) num(k string, def int) int {
	n, err := strconv.Atoi(strings.TrimSuffix(a[k], ".0"))
	if err != nil {
		return def
	}
	return n
}

// call carries out one request of the model and records what became of it.
func (d *Desk) call(ctx context.Context, c Call) {
	i := Item{Kind: Done, CallID: c.ID, Tool: plain.Cut(plain.Line(c.Function.Name), 40), State: "failed"}
	at := slices.IndexFunc(allTools, func(t tool) bool { return t.name == c.Function.Name })
	a, err := parseArgs(c.Function.Arguments)
	switch {
	case at < 0:
		i.Title, i.Text = i.Tool, "There is no tool with this name."
	case err != nil:
		i.Title, i.Text = i.Tool, err.Error()+"."
	case !d.may(allTools[at].right):
		i.Title, i.State = i.Tool, "refused"
		i.Text = "This is not possible now: the developer is planning, so nothing can be changed or run."
		if d.Session().ModeNow() != "plan" {
			i.Text = "The agent at work may not use this tool."
		}
	default:
		for _, p := range allTools[at].need {
			if _, ok := a[p.name]; !ok {
				err = fmt.Errorf("the argument %s is missing", p.name)
			}
		}
		if err != nil {
			i.Title, i.Text = i.Tool, err.Error()+"."
			break
		}
		switch allTools[at].name {
		case "list_files":
			d.list(a, &i)
		case "read_file":
			d.read(ctx, a, &i)
		case "search":
			d.search(ctx, a, &i)
		case "outline":
			d.outline(ctx, a, &i)
		case "where_used":
			d.where(ctx, a, &i)
		case "edit_file", "write_file", "delete_file":
			d.edit(ctx, allTools[at].name, a, &i)
		case "run_command":
			d.run(ctx, a["command"], &i)
		}
	}
	d.put(i)
}

const mostResult = 40 << 10

// clip shortens a result in the middle.
func clip(s string) string {
	if len(s) <= mostResult {
		return s
	}
	return strings.ToValidUTF8(s[:mostResult/4], "") + "\n… left out …\n" + strings.ToValidUTF8(s[len(s)-mostResult*3/4:], "")
}

// Sentence writes an error with a capital letter and a full stop.
func Sentence(err error) string {
	r, n := utf8.DecodeRuneInString(err.Error())
	return string(unicode.ToUpper(r)) + strings.TrimSuffix(err.Error()[n:], ".") + "."
}

func fail(i *Item, title string, err error) {
	i.Title, i.Text = title, Sentence(err)
	i.State = "failed"
}

// permit asks when the rules say so. It returns false after recording a refusal.
func (d *Desk) permit(ctx context.Context, q Question, key string, i *Item) bool {
	d.mu.Lock()
	known := d.once[key]
	d.mu.Unlock()
	switch {
	case q.Why.Say == rights.Never:
		i.State, i.Text = "refused", "A rule forbids this: "+q.Why.String()+". Do not try another way around it."
		return false
	case q.Why.Say == rights.Always || known:
		return true
	}
	if d.Hands.Permit == nil {
		i.State, i.Text = "refused", "Nobody is there to allow this, and no rule does."
		return false
	}
	a := d.Hands.Permit(ctx, q)
	if ctx.Err() != nil {
		i.State, i.Text = "stopped", "The developer stopped before answering."
		return false
	}
	if !a.Yes {
		i.State, i.Text = "refused", "The developer said no."
		if a.Say != "" {
			i.Text += " Reason: " + a.Say
		}
		return false
	}
	if a.Always {
		d.mu.Lock()
		d.once[key] = true
		d.mu.Unlock()
	}
	return true
}

// open finds the real file behind a path and asks whether it may be read.
func (d *Desk) open(ctx context.Context, p string, i *Item) (string, bool) {
	real, err := d.Folder.Real(p)
	if err != nil {
		fail(i, i.Title+plain.Line(p), err)
		return "", false
	}
	i.Title += plain.Line(real)
	return real, d.permit(ctx, Question{Tool: rights.Read, Title: i.Title, Why: d.Book().Path(rights.Read, real)}, "read "+real, i)
}

// quiet reports whether a file may be read without a question.
func (d *Desk) quiet(p string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.once["read "+p] || d.book.Path(rights.Read, p).Say == rights.Always
}

func (d *Desk) list(a args, i *Item) {
	dir := a["path"]
	if dir == "" {
		dir = "."
	}
	i.Title = "list " + plain.Line(dir)
	es, more, err := d.Folder.List(dir)
	if err != nil {
		fail(i, i.Title, err)
		return
	}
	var b strings.Builder
	n := 0
	for _, e := range es {
		if d.Book().Path(rights.Read, e.Path).Say == rights.Never {
			continue
		}
		if n++; n > 1000 {
			more = true
			break
		}
		b.WriteString(plain.Line(e.Path) + "\n")
	}
	if n == 0 {
		b.WriteString("No files.")
	}
	if more {
		b.WriteString("There are more files. Ask for a folder.")
	}
	i.State, i.Text = "done", b.String()
	i.Title += fmt.Sprintf(" (%d files)", min(n, 1000))
}

func (d *Desk) read(ctx context.Context, a args, i *Item) {
	i.Title = "read "
	p, ok := d.open(ctx, a["path"], i)
	if !ok {
		return
	}
	text, _, err := d.Folder.Read(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if near := d.near(p); near != "" {
				err = fmt.Errorf("there is no such file; did you mean %s", near)
			}
		}
		fail(i, i.Title, err)
		return
	}
	d.mu.Lock()
	d.seen[p] = folder.Sum([]byte(text))
	d.mu.Unlock()
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	from := max(1, a.num("from", 1))
	n := min(400, max(1, a.num("lines", 400)))
	if from > len(lines) {
		fail(i, i.Title, fmt.Errorf("the file has only %d lines", len(lines)))
		return
	}
	to := min(len(lines), from+n-1)
	var b strings.Builder
	for k := from; k <= to; k++ {
		l := strings.TrimRight(lines[k-1], "\r")
		if len(l) > 2000 {
			l = strings.ToValidUTF8(l[:2000], "") + " …(cut)"
		}
		fmt.Fprintf(&b, "%d\t%s\n", k, l)
		if b.Len() > mostResult {
			to = k
			break
		}
	}
	if to < len(lines) || from > 1 {
		fmt.Fprintf(&b, "(lines %d to %d of %d)", from, to, len(lines))
		i.Title += fmt.Sprintf(", lines %d–%d of %d", from, to, len(lines))
	}
	i.State, i.Text = "done", b.String()
}

// near finds a file with the same name in another folder.
func (d *Desk) near(p string) string {
	es, _, _ := d.Folder.List(".")
	for _, e := range es {
		if strings.EqualFold(path.Base(e.Path), path.Base(p)) && d.quiet(e.Path) {
			return e.Path
		}
	}
	return ""
}

func hits(hs []outline.Hit, more bool) string {
	var b strings.Builder
	for _, h := range hs {
		mark := ""
		if h.Def {
			mark = " (declared here)"
		}
		fmt.Fprintf(&b, "%s:%d: %s%s\n", plain.Line(h.Path), h.Line, h.Text, mark)
	}
	if len(hs) == 0 {
		b.WriteString("Nothing was found.")
	}
	if more {
		b.WriteString("(there is more; look for something narrower)")
	}
	return b.String()
}

func (d *Desk) search(ctx context.Context, a args, i *Item) {
	i.Title = "search “" + plain.Cut(plain.Line(a["text"]), 60) + "”"
	dir := a["path"]
	if dir == "" {
		dir = "."
	}
	if strings.TrimSpace(a["text"]) == "" {
		fail(i, i.Title, errors.New("the text to look for is empty"))
		return
	}
	hs, more, err := outline.Search(ctx, d.Folder, dir, a["text"], 200, d.quiet)
	if err != nil {
		fail(i, i.Title, err)
		return
	}
	i.State, i.Text = "done", hits(hs, more)
	i.Title += fmt.Sprintf(" (%d lines)", len(hs))
}

func (d *Desk) where(ctx context.Context, a args, i *Item) {
	i.Title = "where is " + plain.Cut(plain.Line(a["name"]), 60)
	if strings.TrimSpace(a["name"]) == "" {
		fail(i, i.Title, errors.New("the name is empty"))
		return
	}
	hs, more, err := outline.Uses(ctx, d.Folder, strings.TrimSpace(a["name"]), 200, d.quiet)
	if err != nil {
		fail(i, i.Title, err)
		return
	}
	i.State, i.Text = "done", hits(hs, more)
	i.Title += fmt.Sprintf(" (%d places)", len(hs))
}

func (d *Desk) outline(ctx context.Context, a args, i *Item) {
	i.Title = "outline of "
	p, ok := d.open(ctx, a["path"], i)
	if !ok {
		return
	}
	text, _, err := d.Folder.Read(p)
	if err != nil {
		fail(i, i.Title, err)
		return
	}
	i.State, i.Text = "done", Outline(p, text)
}

// Outline writes the declarations of a file as lines.
func Outline(p, text string) string {
	ss, exact := outline.Of(p, text)
	if len(ss) == 0 {
		return "No declarations were found."
	}
	var b strings.Builder
	for _, s := range ss {
		fmt.Fprintf(&b, "%5d  %s%s %s\n", s.Line, strings.Repeat("  ", s.Deep), s.Kind, s.Name)
	}
	if !exact {
		b.WriteString("(read by simple rules, so something may be missing)")
	}
	return b.String()
}

func (d *Desk) edit(ctx context.Context, name string, a args, i *Item) {
	verb := map[string]string{"edit_file": "change ", "write_file": "write ", "delete_file": "delete "}[name]
	real, err := d.Folder.Real(a["path"])
	if err != nil {
		fail(i, verb+plain.Line(a["path"]), err)
		return
	}
	i.Title = verb + plain.Line(real)
	why := d.Book().Path(rights.Edit, real)
	if why.Say == rights.Never {
		d.permit(ctx, Question{Why: why}, "", i)
		return
	}
	// the difference would show what is in the file, so reading must be allowed as well
	if r := d.Book().Path(rights.Read, real); r.Say == rights.Never {
		d.permit(ctx, Question{Why: r}, "", i)
		return
	}
	e := change.Edit{Path: real}
	e.Old, e.Mode, err = d.Folder.Read(real)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && (!missing || name != "write_file") {
		fail(i, i.Title, err)
		return
	}
	switch name {
	case "edit_file":
		e.Now, err = change.Swap(e.Old, a["old"], a["new"])
	case "delete_file":
		e.Off = true
	case "write_file":
		err = nil
		e.New, e.Now = missing, a["content"]
		d.mu.Lock()
		seen := d.seen[real]
		d.mu.Unlock()
		switch {
		case !missing && seen == "":
			err = errors.New("this file exists already; read it before you replace it")
		case !missing && seen != folder.Sum([]byte(e.Old)):
			err = errors.New("this file has changed since you read it; read it again")
		case !missing && e.Old == e.Now:
			err = errors.New("the file has exactly this text already")
		}
	}
	if err == nil && (len(e.Now) > folder.MaxFile || !folder.IsText([]byte(e.Now))) {
		err = errors.New("the new text is too long, or not a text")
	}
	if err != nil {
		fail(i, i.Title, err)
		return
	}
	if !d.permit(ctx, Question{Tool: rights.Edit, Title: i.Title, Edits: []change.Edit{e}, Why: why}, "edit "+real, i) {
		i.Detail = diffOf(e)
		return
	}
	if _, err := d.Journal.Make("model", e); err != nil {
		var ch change.ErrChanged
		if errors.As(err, &ch) {
			err = errors.New("the file was changed by somebody else while the question was open, so nothing was done; read it again")
		}
		fail(i, i.Title, err)
		return
	}
	d.mu.Lock()
	d.seen[real] = folder.Sum([]byte(e.Now))
	d.mu.Unlock()
	i.State, i.Text, i.Detail = "done", "The change was made.", diffOf(e)
}

func diffOf(es ...change.Edit) string {
	var b strings.Builder
	for _, e := range es {
		from, to := e.Path, e.Path
		if e.New {
			from = ""
		}
		if e.Off {
			to = ""
		}
		s := change.Unified(from, to, e.Old, e.Now)
		if s == "" {
			s = "(" + plain.Line(e.Path) + " is an empty file)\n"
		}
		b.WriteString(s)
	}
	return b.String()
}

// Difference writes edits as one patch.
func Difference(es ...change.Edit) string { return diffOf(es...) }

func (d *Desk) run(ctx context.Context, l string, i *Item) {
	i.Title = "run " + plain.Cut(plain.Line(l), 200)
	if strings.TrimSpace(l) == "" || len(l) > 8000 || strings.ContainsRune(l, 0) {
		fail(i, i.Title, errors.New("the command is empty or too long"))
		return
	}
	if !d.permit(ctx, Question{Tool: rights.Run, Title: "run a command", Command: l, Why: d.Book().Command(l)}, "run "+l, i) {
		return
	}
	o := RunLine(ctx, d.Folder.Path, l, d.MaxRun)
	i.State = "done"
	if o.Stopped != "" || o.Code != 0 {
		i.State = "failed"
	}
	i.Detail = o.Output
	i.Text = o.String()
	i.Title += ", " + o.String()
	if o.Output != "" {
		i.Text += "\n\n" + clip(o.Output)
	}
	if o.Hidden > 0 {
		i.Text += fmt.Sprintf("\n(%d parts that looked like secrets were hidden)", o.Hidden)
	}
}

// Patch reads a patch written by hand and makes its changes after a question.
func (d *Desk) Patch(ctx context.Context, text string) error {
	ps, err := change.Read(text)
	if err != nil {
		return err
	}
	es, err := change.Patches(d.Folder, ps)
	if err != nil {
		return err
	}
	return d.Make(ctx, "patch", "make the changes of a patch", es...)
}

// Make carries out changes that the developer asked for in person. Rules that say never still hold.
func (d *Desk) Make(ctx context.Context, what, title string, es ...change.Edit) error {
	why := rights.Answer{Say: rights.Ask}
	for _, e := range es {
		a := d.Book().Path(rights.Edit, e.Path)
		if a.Say == rights.Never {
			return fmt.Errorf("a rule forbids changing %s: %s", e.Path, a)
		}
	}
	i := Item{Kind: Remark, Title: title, Detail: diffOf(es...)}
	if d.Hands.Permit == nil {
		return errors.New("nobody is there to allow this")
	}
	if a := d.Hands.Permit(ctx, Question{Tool: rights.Edit, Title: title, Edits: es, Why: why}); !a.Yes || ctx.Err() != nil {
		return errors.New("nothing was changed")
	}
	if _, err := d.Journal.Make(what, es...); err != nil {
		return err
	}
	i.Text, i.State = fmt.Sprintf("Changed %d files. /undo takes it back.", len(es)), "done"
	if len(es) == 1 {
		i.Text = "Changed " + plain.Line(es[0].Path) + ". /undo takes it back."
	}
	d.put(i)
	return nil
}

// Turn takes back the last change, or makes it again. The model is told with the next question.
func (d *Desk) Turn(undo bool) (string, error) {
	do, word := d.Journal.Undo, "Took back"
	if !undo {
		do, word = d.Journal.Redo, "Made again"
	}
	es, err := do()
	if err != nil {
		return "", err
	}
	names := []string{}
	for _, e := range es {
		if n := plain.Line(e.Path); !slices.Contains(names, n) {
			names = append(names, n)
		}
		d.mu.Lock()
		delete(d.seen, e.Path)
		d.mu.Unlock()
	}
	t := word + " the change of " + strings.Join(names, ", ") + "."
	d.put(Item{Kind: Shell, Title: map[bool]string{true: "undo", false: "redo"}[undo], State: "done", Text: "(" + t + " Read the file before you change it again.)"})
	return t, nil
}
