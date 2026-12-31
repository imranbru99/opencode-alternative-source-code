package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/imranbru99/opencode-alternative-source-code/internal/change"
	"github.com/imranbru99/opencode-alternative-source-code/internal/chat"
	"github.com/imranbru99/opencode-alternative-source-code/internal/home"
	"github.com/imranbru99/opencode-alternative-source-code/internal/plain"
	"github.com/imranbru99/opencode-alternative-source-code/internal/rights"
	"github.com/imranbru99/opencode-alternative-source-code/internal/screen"
)

// full is the full screen. Everything in it belongs to one goroutine; others send it functions.
type full struct {
	f    *Front
	t    *screen.Terminal
	p    *screen.Painter
	th   theme
	do   chan func()
	over chan struct{}

	w, h   int
	items  []chat.Item
	rows   map[int]drawn
	live   string
	late   time.Time // Enter was pressed while something was going on
	up     int       // rows between the end of the talk and the last one shown
	open   bool
	meter  chat.Meter
	input  editor
	modal  *modal
	pick   *picker
	busy   bool
	since  time.Time
	stop   context.CancelFunc
	leave  bool
	warned time.Time
	notice string
	until  time.Time
	files  []string
	err    error
}

type drawn struct {
	w    int
	open bool
	key  string
	rows []screen.Line
}

type modal struct {
	title  string
	build  func(w int) []screen.Line
	keys   []option
	at     int
	born   time.Time
	reply  func(chat.Decision)
	reason *editor
	tool   string
}
type option struct {
	key   rune
	label string
}

type picker struct {
	kind   string // files or words
	filter string
	at     int
	all    []command
}

// settle is how long a question ignores the keyboard, so that words being typed do not answer it.
const settle = 350 * time.Millisecond

// Full runs the program on the whole screen until the developer leaves.
func Full(f *Front, first string) (err error) {
	t, err := screen.Take()
	if err != nil {
		return err
	}
	defer t.Release()
	u := &full{f: f, t: t, do: make(chan func(), 64), over: make(chan struct{}), rows: map[int]drawn{}}
	defer func() {
		if v := recover(); v != nil {
			t.Release()
			err = fmt.Errorf("something went wrong inside of the program: %v\n%s", v, debug.Stack())
		}
	}()
	depth := screen.DepthOf()
	u.p = screen.NewPainter(t, depth)
	var look struct{ Theme string }
	_ = f.Home.Load("look.json", &look)
	u.th = themeOf(look.Theme, depth)
	u.input.hist = loadHistory(f.Home, f.Desk.Folder.Path)

	f.confirm = u.ask
	f.fresh = func() { u.post(u.reset) }
	f.quit = func() { u.post(func() { u.leave = true }) }
	f.theme = func(n string) error {
		if !slices.ContainsFunc(themes, func(t theme) bool { return t.name == n }) {
			return errors.New("there are three themes: night, paper and plain")
		}
		u.post(func() { u.th = themeOf(n, depth); u.rows = map[int]drawn{}; u.p.Forget() })
		return f.Home.Save("look.json", map[string]string{"theme": n})
	}
	f.Desk.Hands = chat.Hands{
		Permit: u.permit,
		Item: func(i chat.Item) {
			m := f.Desk.Meter()
			u.post(func() {
				u.live = ""
				if at := slices.IndexFunc(u.items, func(o chat.Item) bool { return o.ID == i.ID }); at >= 0 {
					u.items[at] = i
				} else {
					u.items = append(u.items, i)
				}
				u.meter = m
			})
		},
		Text: func(s string) { u.post(func() { u.live += s }) },
	}
	u.reset()

	keys := make(chan screen.Key, 64)
	go func() { defer u.guard(); screen.Read(t.In(), keys) }()
	sig := make(chan os.Signal, 4)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGHUP, os.Interrupt)
	defer signal.Stop(sig)
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	u.w, u.h = t.Size()
	if first != "" {
		u.send(first)
	}
	for !u.leave {
		if err := u.draw(); err != nil {
			u.leave = true
			break
		}
		select {
		case k := <-keys:
			u.key(k)
		case fn := <-u.do:
			fn()
		case <-sig:
			u.leave = true
		case <-tick.C:
			if w, h := t.Size(); w != u.w || h != u.h {
				u.w, u.h = w, h
				u.p.Forget()
			}
		}
		// take what is waiting before drawing again
		for more := true; more && !u.leave; {
			select {
			case fn := <-u.do:
				fn()
			default:
				more = false
			}
		}
	}
	t.Release()
	if u.modal != nil {
		u.modal.reply(chat.Decision{})
	}
	if u.busy { // a command that still runs must not outlive the program
		u.stop()
		for end := time.After(8 * time.Second); u.busy; {
			select {
			case fn := <-u.do:
				fn()
				if u.modal != nil {
					u.modal.reply(chat.Decision{})
					u.modal = nil
				}
			case <-end:
				u.busy = false
			}
		}
	}
	close(u.over)
	return u.err
}

func (u *full) post(fn func()) {
	select {
	case u.do <- fn:
	case <-u.over:
	}
}

// guard ends the program in order when a helper breaks.
func (u *full) guard() {
	if v := recover(); v != nil {
		e := fmt.Errorf("something went wrong inside of the program: %v\n%s", v, debug.Stack())
		u.post(func() { u.err, u.leave, u.busy = e, true, false })
	}
}

func (u *full) reset() {
	u.items, u.rows, u.live, u.up = u.f.Desk.Session().Look(), map[int]drawn{}, "", 0
	u.meter = u.f.Desk.Meter()
}

func (u *full) say(s string) { u.notice, u.until = s, time.Now().Add(4*time.Second) }

// send gives a line to the desk. The screen stays alive meanwhile.
func (u *full) send(l string) {
	if u.busy {
		u.late = time.Now()
		if len(u.input.text) == 0 { // it came from the list of commands
			u.input.set(l)
		}
		u.say("Wait for the answer, or press Esc to stop it.")
		return
	}
	saveHistory(u.f.Home, u.f.Desk.Folder.Path, l)
	u.input.keep(l)
	ctx, stop := context.WithCancel(context.Background())
	u.busy, u.since, u.stop, u.up = true, time.Now(), stop, 0
	go func() {
		defer u.guard()
		err := u.f.Do(ctx, l)
		if err != nil {
			if errors.Is(err, chat.ErrStopped) {
				u.f.say("Stopped.", "")
			} else {
				u.f.say(chat.Sentence(err), "")
			}
		}
		m := u.f.Desk.Meter()
		u.post(func() {
			stop()
			u.busy, u.live, u.meter, u.files = false, "", m, nil
			// Enter in the last moment before the end is not lost
			if l := strings.TrimSpace(string(u.input.text)); l != "" && time.Since(u.late) < time.Second && u.modal == nil {
				u.until = time.Time{}
				u.input.set("")
				u.send(l)
			}
		})
	}()
}

func (u *full) wait(ctx context.Context, m *modal) chat.Decision {
	c := make(chan chat.Decision, 1)
	m.reply = func(d chat.Decision) {
		select {
		case c <- d:
		default:
		}
	}
	u.post(func() { m.born = time.Now(); u.modal, u.pick = m, nil })
	defer u.post(func() {
		if u.modal == m {
			u.modal = nil
		}
	})
	select {
	case d := <-c:
		return d
	case <-ctx.Done():
	case <-u.over:
	}
	return chat.Decision{}
}

func (u *full) permit(ctx context.Context, q chat.Question) chat.Decision {
	m := &modal{tool: q.Tool, keys: []option{{'y', "yes"}, {'a', "always in this talk"}, {'n', "no"}, {'r', "no, with a reason"}}}
	th := func() theme { return u.th }
	switch q.Tool {
	case rights.Run:
		m.title = "Run this command?"
		m.build = func(w int) []screen.Line {
			ls := th().wrapped(th().bold(th().amber, "$ "), q.Command, w, func(s string) []screen.Span { return []screen.Span{th().bold(th().ink, s)} })
			if q.Why.Note != "" {
				ls = append(ls, th().wrapped(th().say(""), chat.Sentence(errors.New(plain.Line(q.Why.Note))), w, th().flat(th().dim))...)
			}
			return ls
		}
	case rights.Read:
		m.title = "Let the model read this file?"
		m.build = func(w int) []screen.Line {
			return th().wrapped(th().say(""), strings.TrimPrefix(q.Title, "read ")+"\n"+q.Why.Note, w, th().flat(th().ink))
		}
	default:
		m.title = "Make this change?"
		if q.Why.Rule.Match == "" {
			m.keys = []option{{'y', "yes"}, {'n', "no"}}
		}
		m.build = func(w int) []screen.Line { return th().edits(q.Edits, w) }
	}
	return u.wait(ctx, m)
}

func (u *full) ask(ctx context.Context, title, text string) bool {
	return u.wait(ctx, &modal{title: title, keys: []option{{'y', "yes"}, {'n', "no"}}, build: func(w int) []screen.Line {
		return u.th.wrapped(u.th.say(""), text, w, u.th.flat(u.th.ink))
	}}).Yes
}

func (u *full) key(k screen.Key) {
	u.late = time.Time{}
	if k.Code == screen.Closed {
		u.leave = true
		return
	}
	switch {
	case k.Ctrl && k.Rune == 'c':
		switch {
		case u.modal != nil:
			u.answer(chat.Decision{})
			if u.busy {
				u.stop()
			}
		case u.busy:
			u.stop()
		case u.pick != nil:
			u.pick = nil
		case len(u.input.text) > 0:
			u.input.set("")
		case time.Since(u.warned) < 2*time.Second:
			u.leave = true
		default:
			u.warned = time.Now()
			u.say("Press Ctrl-C again to leave.")
		}
		return
	case k.Ctrl && k.Rune == 'l':
		u.p.Forget()
		return
	case k.Ctrl && k.Rune == 'z':
		u.t.Release()
		suspend()
		_ = u.t.Again()
		u.p.Forget()
		return
	}
	if u.modal != nil {
		u.modalKey(k)
		return
	}
	if u.pick != nil && u.pickKey(k) {
		return
	}
	switch {
	case k.Code == screen.Esc:
		if u.busy {
			u.stop()
		}
	case k.Code == screen.Tab:
		if u.busy {
			u.say("The mode can be changed when the answer is there.")
			return
		}
		s := u.f.Desk.Session()
		if s.ModeNow() == "plan" {
			s.SetMode("build")
		} else {
			s.SetMode("plan")
		}
	case k.Ctrl && k.Rune == 'd' && len(u.input.text) == 0:
		u.leave = true
	case k.Ctrl && k.Rune == 'o':
		u.open = !u.open
	case k.Ctrl && k.Rune == 'p':
		u.pickFiles()
	case k.Code == screen.PageUp:
		u.up += max(1, u.h/2)
	case k.Code == screen.PageDown:
		u.up = max(0, u.up-max(1, u.h/2))
	case k.Code == screen.Enter && !k.Alt:
		l := strings.TrimSpace(string(u.input.text))
		if l == "" {
			return
		}
		if !u.busy {
			u.input.set("")
		}
		u.send(l)
	case k.Code == screen.Rune && !k.Ctrl && !k.Alt && k.Rune == '/' && len(u.input.text) == 0:
		u.pick = &picker{kind: "words", all: u.f.words()}
	case k.Code == screen.Rune && !k.Ctrl && !k.Alt && k.Rune == '@' && (u.input.at == 0 || u.input.text[u.input.at-1] == ' ' || u.input.text[u.input.at-1] == '\n'):
		u.pickFiles()
	default:
		u.input.key(k, max(10, u.w-6))
	}
}

func (u *full) answer(d chat.Decision) {
	m := u.modal
	u.modal = nil
	m.reply(d)
}

func (u *full) modalKey(k screen.Key) {
	m := u.modal
	if m.reason != nil {
		switch k.Code {
		case screen.Enter:
			u.answer(chat.Decision{Say: strings.TrimSpace(string(m.reason.text))})
		case screen.Esc:
			m.reason = nil
		default:
			m.reason.key(k, max(10, u.w-6))
		}
		return
	}
	switch k.Code {
	case screen.PageUp:
		m.at = max(0, m.at-max(1, u.h/3))
		return
	case screen.PageDown:
		m.at += max(1, u.h/3)
		return
	case screen.Up:
		m.at = max(0, m.at-1)
		return
	case screen.Down:
		m.at++
		return
	}
	if time.Since(m.born) < settle {
		return // this key was meant for something else
	}
	if k.Code == screen.Esc {
		u.answer(chat.Decision{})
		return
	}
	if k.Code != screen.Rune || k.Ctrl || k.Alt || !slices.ContainsFunc(m.keys, func(o option) bool { return o.key == k.Rune }) {
		return
	}
	switch k.Rune {
	case 'y':
		u.answer(chat.Decision{Yes: true})
	case 'a':
		u.answer(chat.Decision{Yes: true, Always: true})
	case 'n':
		u.answer(chat.Decision{})
	case 'r':
		m.reason = &editor{}
	}
}

func (u *full) pickFiles() {
	if u.files == nil {
		es, _, _ := u.f.Desk.Folder.List(".")
		u.files = []string{}
		for _, e := range es {
			if u.f.Desk.Book().Path(rights.Read, e.Path).Say != rights.Never {
				u.files = append(u.files, e.Path)
			}
		}
	}
	u.pick = &picker{kind: "files"}
	for _, p := range u.files {
		u.pick.all = append(u.pick.all, command{name: p})
	}
}

// matches lists what fits the filter, the best first.
func (p *picker) matches() []command {
	if p.filter == "" {
		return p.all
	}
	type hit struct {
		c command
		n int
	}
	var hs []hit
	for _, c := range p.all {
		n := -1
		if a, _ := plain.Find(path.Base(c.name), p.filter); a == 0 {
			n = 0
		} else if a > 0 {
			n = 1
		} else if a, _ := plain.Find(c.name, p.filter); a >= 0 {
			n = 2
		} else if p.kind == "files" && loose(c.name, p.filter) {
			n = 3
		}
		if n >= 0 {
			hs = append(hs, hit{c, n*1000 + min(999, len(c.name))})
		}
	}
	slices.SortStableFunc(hs, func(a, b hit) int { return a.n - b.n })
	out := make([]command, len(hs))
	for i, h := range hs {
		out[i] = h.c
	}
	return out
}

func loose(s, filter string) bool {
	want := []rune(filter)
	for _, r := range s {
		if len(want) > 0 && plain.Fold(r) == plain.Fold(want[0]) {
			want = want[1:]
		}
	}
	return len(want) == 0
}

// pickKey handles a key while a list is open. It returns false when the key is for somebody else.
func (u *full) pickKey(k screen.Key) bool {
	p := u.pick
	ms := p.matches()
	word := p.kind == "words"
	close := func(text string) { u.pick = nil; u.input.insert(text) }
	sign := "@"
	if word {
		sign = "/"
	}
	switch {
	case k.Code == screen.Esc:
		close(sign + p.filter)
	case k.Code == screen.Up:
		p.at = max(0, p.at-1)
	case k.Code == screen.Down:
		p.at = min(len(ms)-1, p.at+1)
	case k.Code == screen.Back:
		if p.filter == "" {
			u.pick = nil
			return true
		}
		r := []rune(p.filter)
		p.filter, p.at = string(r[:len(r)-1]), 0
	case k.Code == screen.Enter && !k.Alt, k.Code == screen.Tab:
		if len(ms) == 0 {
			if close(sign + p.filter); word && k.Code == screen.Enter {
				l := string(u.input.text)
				u.input.set("")
				u.send(l)
			}
			return true
		}
		c := ms[min(max(p.at, 0), len(ms)-1)]
		for _, m := range ms {
			if m.name == p.filter {
				c = m
			}
		}
		if !word {
			close(plain.Line(c.name) + " ")
			return true
		}
		u.pick = nil
		if k.Code == screen.Enter && (c.args == "" || strings.HasPrefix(c.args, "[") && c.name == p.filter) {
			u.send("/" + c.name)
			return true
		}
		u.input.set("/" + c.name + " ")
	case k.Code == screen.Rune && !k.Ctrl && !k.Alt:
		if k.Rune == ' ' {
			close(sign + p.filter + " ")
			return true
		}
		p.filter += string(k.Rune)
		p.at = 0
	case k.Code == screen.Paste:
		close(sign + p.filter + k.Text)
	default:
		return k.Code != screen.PageUp && k.Code != screen.PageDown
	}
	return true
}

func (u *full) draw() error {
	w, h := u.w, u.h
	th := u.th
	side := 0
	if w >= 112 && h >= 16 {
		side = 36
	}
	tw := w - side
	if h < 5 || w < 20 {
		msg := []screen.Line{screen.L(th.paper, th.say("Too small."))}
		for len(msg) < h {
			msg = append(msg, screen.L(th.paper))
		}
		return u.p.Paint(msg[:h], w, -1, 0)
	}
	// what stands below the talk
	var low []screen.Line
	cx, cy := -1, 0
	switch {
	case u.modal != nil:
		low, cx, cy = u.drawModal(tw, max(4, (h-2)*7/10))
	default:
		if u.pick != nil {
			low = append(low, u.drawPicker(tw, min(9, h/2))...)
		}
		in, x, y := u.input.rows(th, tw-4, max(1, min(8, h/3)))
		low = append(low, screen.L(th.box))
		for i, l := range in {
			front := "  "
			if i == 0 {
				front = " ›"
			}
			l.Spans = append([]screen.Span{th.bold(th.amber, front), th.say(" ")}, l.Spans...)
			l.Paper = th.box
			low = append(low, l)
		}
		if len(u.input.text) == 0 && u.pick == nil {
			t := "Ask something about the project"
			if u.f.Desk.Model() == nil {
				t = "No model connected. /find, /where, /outline, /patch and !command work without one"
			}
			low[len(low)-1].Spans = append(low[len(low)-1].Spans, th.soft(plain.Cut(t, max(1, tw-6))))
		}
		cx, cy = x+3, len(low)-len(in)+y
		if u.pick != nil {
			cx, cy = 2+plain.Width(u.pick.filter), 0
		}
		low = append(low, screen.L(th.box))
	}
	room := h - 2 - len(low)
	rows := make([]screen.Line, 0, h)
	rows = append(rows, u.title(w))
	talk := u.talk(tw)
	most := max(0, len(talk)-room)
	u.up = min(u.up, most)
	from := most - u.up
	for i := range room {
		l := screen.L(screen.None)
		if from+i < len(talk) {
			l = talk[from+i]
			l.Spans = append([]screen.Span{th.say(strings.Repeat(" ", gutter))}, l.Spans...)
		}
		paper := th.paper
		if ((from+i)/2)%2 == 1 {
			paper = th.band
		}
		if l.Paper == screen.None {
			l.Paper = paper
		} else { // the margin stays paper
			l.Spans[0].Paper = paper
		}
		rows = append(rows, l)
	}
	if u.up > 0 && room > 1 {
		rows[len(rows)-1] = screen.L(th.band, th.bold(th.amber, fmt.Sprintf("  ↓ %d more rows below", u.up)))
	}
	cy += len(rows)
	rows = append(rows, low...)
	if side > 0 {
		pan := u.panel(side-3, h-2)
		for i := range pan {
			l := &rows[i+1]
			cut(l, tw)
			l.Spans = append(l.Spans, screen.Span{Text: strings.Repeat(" ", max(0, tw-l.Width())), Style: screen.Style{Ink: th.ink, Paper: l.Paper}})
			for _, s := range pan[i].Spans {
				s.Paper = th.box
				l.Spans = append(l.Spans, s)
			}
			l.Spans = append(l.Spans, screen.Span{Text: strings.Repeat(" ", max(0, side-pan[i].Width())), Style: screen.Style{Ink: th.ink, Paper: th.box}})
		}
	}
	rows = append(rows, u.status(w))
	return u.p.Paint(rows[:h], w, cx, cy)
}

// cut shortens a line to n columns.
func cut(l *screen.Line, n int) {
	at := 0
	for i := range l.Spans {
		t := plain.Line(l.Spans[i].Text)
		if at+plain.Width(t) > n {
			l.Spans[i].Text = plain.Cut(t, n-at)
			l.Spans = l.Spans[:i+1]
			return
		}
		at += plain.Width(t)
	}
}

func between(th theme, w int, left, right []screen.Span, paper screen.Color) screen.Line {
	l := screen.L(paper, left...)
	r := screen.L(paper, right...)
	for len(right) > 0 && l.Width()+r.Width() > w { // the left side counts more
		right = right[1:]
		r.Spans = right
	}
	if room := w - r.Width(); l.Width() > room {
		cut(&l, max(0, room))
	}
	l.Spans = append(l.Spans, th.in(th.barIn, strings.Repeat(" ", max(0, w-l.Width()-r.Width()))))
	l.Spans = append(l.Spans, right...)
	return l
}

func (u *full) title(w int) screen.Line {
	th := u.th
	d := u.f.Desk
	left := []screen.Span{th.bold(th.barIn, " greenbar "), th.in(th.barIn, " "+plain.Line(filepath.Base(d.Folder.Path)))}
	if n := d.Session().Name(); n != "" && w > 60 {
		left = append(left, th.in(th.barIn, "  ·  "+n))
	}
	right := []screen.Span{}
	if u.f.Team != nil && u.f.Team.Now.Team != "" && w > 50 {
		right = append(right, th.in(th.barIn, u.f.Team.Now.Team+" "))
	}
	return between(th, w, left, right, th.bar)
}

func (u *full) status(w int) screen.Line {
	th := u.th
	d := u.f.Desk
	mode := d.Session().ModeNow()
	c := th.green
	if mode == "plan" {
		c = th.blue
	}
	if th.name == "paper" {
		c = th.barIn
	}
	chip := th.bold(c, " "+strings.ToUpper(mode)+" ")
	chip.Turn = true
	left := []screen.Span{chip}
	if a := d.Agent(); a != nil {
		left = append(left, th.in(th.barIn, " "+a.Name))
	}
	if m := d.Model(); m != nil {
		left = append(left, th.in(th.barIn, " "+plain.Line(m.Info().Name)))
	} else {
		left = append(left, th.in(th.barIn, " no model"))
	}
	hint := "Tab mode  @ file  / commands "
	switch {
	case time.Now().Before(u.until):
		hint = u.notice + " "
	case u.modal != nil:
		hint = "waiting for you "
	case u.busy:
		s := int(time.Since(u.since).Seconds())
		hint = fmt.Sprintf("%s %d s, Esc stops ", []string{"|", "/", "-", "\\"}[int(time.Since(u.since)/(200*time.Millisecond))%4], s)
	case w < 64:
		hint = ""
	}
	right := []screen.Span{th.in(th.barIn, hint)}
	if u.meter.Window > 0 {
		p := u.meter.Percent()
		c := th.barIn
		if p >= 70 {
			c = th.amber
		}
		right = append(right, th.bold(c, fmt.Sprintf("%d%% full ", p)))
	}
	return between(th, w, left, right, th.bar)
}

func (u *full) panel(w, h int) []screen.Line {
	th := u.th
	var out []screen.Line
	add := func(ss ...screen.Span) {
		out = append(out, screen.L(screen.None, append([]screen.Span{th.say("  ")}, ss...)...))
	}
	head := func(s string) { add(); add(th.bold(th.ink, s)) }
	head("Memory of the model")
	if u.meter.Window > 0 {
		add(th.in(th.green, bar(u.meter.Percent(), w-7)), th.soft(fmt.Sprintf(" %d%%", u.meter.Percent())))
	}
	for _, p := range u.meter.Parts {
		add(th.soft(plain.Pad(p.Name, 14)), th.say(fmt.Sprintf("%7d", p.Tokens)))
	}
	type sum struct{ add, del int }
	made, names := map[string]*sum{}, []string{}
	for _, i := range u.items {
		if !isDiff(i.Detail) || i.State != "done" {
			continue
		}
		ps, _ := change.Read(i.Detail)
		for _, p := range ps {
			if made[p.Path()] == nil {
				made[p.Path()] = &sum{}
				names = append(names, p.Path())
			}
			for _, k := range p.Hunks {
				a, d := change.Count(change.Diff(strings.Join(k.Old, "\n"), strings.Join(k.New, "\n"), 0))
				made[p.Path()].add += a
				made[p.Path()].del += d
			}
		}
	}
	head("Changed in this talk")
	if len(names) == 0 {
		add(th.soft("nothing yet"))
	}
	for _, n := range names[max(0, len(names)-8):] {
		s := fmt.Sprintf(" +%d -%d", made[n].add, made[n].del)
		add(th.say(plain.Pad(plain.CutLeft(plain.Line(n), w-2-len(s)), w-2-len(s))), th.soft(s))
	}
	head("Without a question")
	n := 0
	bk := u.f.Desk.Book()
	add(th.soft("read "), th.say("files of the project"))
	rs := slices.Clone(bk.Own)
	if bk.Trusted {
		rs = append(rs, bk.Project...)
	}
	for _, r := range rs {
		if r.Say == "always" && n < 5 {
			n++
			add(th.soft(plain.Pad(r.Tool, 5)), th.say(plain.Cut(plain.Line(r.Match), w-8)))
		}
	}
	if !bk.Trusted && (rights.File{Rights: bk.Project}).Loosens() {
		add(th.in(th.amber, "greenbar.json is not trusted"))
		add(th.soft("read it with /trust"))
	}
	if t := u.f.Team; t != nil && t.Now.Team != "" {
		head("Team")
		add(th.say(plain.Cut(t.Now.Team, w-2)))
		if t.Now.Ceiling >= 0 {
			add(th.soft(Dollars(t.Now.Spent) + " of " + Dollars(t.Now.Ceiling) + " this month"))
		}
		if n := len(t.Now.Rules); n == 1 {
			add(th.soft("1 stricter rule"))
		} else if n > 1 {
			add(th.soft(fmt.Sprintf("%d stricter rules", n)))
		}
	}
	for len(out) < h {
		out = append(out, screen.L(screen.None))
	}
	return out[:h]
}

func (u *full) talk(w int) (out []screen.Line) {
	width := w - 2*gutter
	if len(u.items) == 0 && u.live == "" {
		return u.welcome(width)
	}
	for _, i := range u.items {
		key := i.State + "|" + fmt.Sprint(len(i.Text), len(i.Detail))
		d, ok := u.rows[i.ID]
		if !ok || d.w != width || d.open != u.open || d.key != key {
			d = drawn{width, u.open, key, u.th.item(i, width, u.open)}
			u.rows[i.ID] = d
		}
		out = append(out, d.rows...)
	}
	if u.live != "" {
		out = append(out, u.th.prose(u.th.say("  "), u.live, width)...)
	}
	return out
}

func (u *full) welcome(w int) (out []screen.Line) {
	th := u.th
	row := func(ss ...screen.Span) { out = append(out, screen.L(screen.None, ss...)) }
	row()
	row(th.bold(th.green, "Greenbar"), th.soft("  your code, line by line, and your yes before it changes"))
	row()
	out = append(out, th.wrapped(th.say(""), "Nothing leaves this computer except your questions to the model you chose, with the files it reads for them.", w, th.flat(th.ink))...)
	row()
	for _, x := range [][2]string{{"Tab", "plan (read only) or build"}, {"@", "name a file"}, {"/", "commands: find, where, outline, undo, context …"}, {"!", "run a command yourself, for example !go test ./..."}} {
		row(th.bold(th.amber, plain.Pad(x[0], 5)), th.say(x[1]))
	}
	row()
	if u.f.Desk.Model() == nil {
		out = append(out, th.wrapped(th.in(th.amber, "• "), chat.Sentence(chat.ErrNoModel), w, th.flat(th.ink))...)
	}
	if _, err := u.f.Desk.Project(); err != nil {
		out = append(out, th.wrapped(th.in(th.red, "! "), chat.Sentence(err), w, th.flat(th.ink))...)
	}
	return out
}

func (u *full) drawModal(w, most int) (out []screen.Line, cx, cy int) {
	m, th := u.modal, u.th
	body := m.build(w - 4)
	foot, wide := 3, 2
	for _, o := range m.keys {
		if wide += len(o.label) + 7; wide > w {
			foot, wide = foot+1, 2
		}
	}
	room := max(1, min(len(body), most-foot-1))
	m.at = min(m.at, len(body)-room)
	head := []screen.Span{th.bold(th.barIn, "  "+m.title)}
	right := []screen.Span{}
	if len(body) > room {
		right = append(right, th.in(th.barIn, fmt.Sprintf("rows %d–%d of %d, arrows move ", m.at+1, m.at+room, len(body))))
	}
	out = append(out, between(th, w, head, right, th.bar))
	for _, l := range body[m.at : m.at+room] {
		l.Spans = append([]screen.Span{th.say("  ")}, l.Spans...)
		if l.Paper == screen.None {
			l.Paper = th.box
		} else {
			l.Spans[0].Paper = th.box
		}
		out = append(out, l)
	}
	out = append(out, screen.L(th.box))
	if m.reason != nil {
		in, x, y := m.reason.rows(th, w-14, 1)
		l := in[0]
		l.Spans = append([]screen.Span{th.bold(th.amber, "  Reason: ")}, l.Spans...)
		l.Paper = th.box
		return append(out, l, screen.L(th.box)), x + 10, len(out) + y
	}
	row := screen.L(th.box, th.say("  "))
	for _, o := range m.keys {
		if len(row.Spans) > 1 && row.Width()+len(o.label)+5 > w {
			out = append(out, row)
			row = screen.L(th.box, th.say("  "))
		}
		k := th.bold(th.amber, " "+string(o.key)+" ")
		k.Turn = true
		row.Spans = append(row.Spans, k, th.say(" "+o.label+"   "))
	}
	return append(out, row, screen.L(th.box)), -1, 0
}

func (u *full) drawPicker(w, most int) (out []screen.Line) {
	p, th := u.pick, u.th
	ms := p.matches()
	p.at = max(0, min(p.at, len(ms)-1))
	sign := "@"
	if p.kind == "words" {
		sign = "/"
	}
	out = append(out, between(th, w, []screen.Span{th.bold(th.barIn, " "+sign+p.filter)}, []screen.Span{th.in(th.barIn, fmt.Sprintf("%d  Enter takes, Esc closes ", len(ms)))}, th.bar))
	n := max(1, most-1)
	from := max(0, min(p.at-n/2, len(ms)-n))
	for i := from; i < min(len(ms), from+n); i++ {
		c := ms[i]
		var ss []screen.Span
		if p.kind == "files" {
			ss = []screen.Span{th.say("  " + plain.CutLeft(plain.Line(c.name), w-4))}
		} else {
			ss = []screen.Span{th.bold(th.ink, "  "+plain.Pad("/"+c.name+" "+c.args, 24)), th.soft(" " + plain.Line(c.about))}
		}
		l := screen.L(th.box, ss...)
		if i == p.at {
			l.Paper = th.bar
			for j := range l.Spans {
				l.Spans[j].Ink = th.barIn
				l.Spans[j].Under = th.bar == screen.None
			}
		}
		out = append(out, l)
	}
	if len(ms) == 0 {
		out = append(out, screen.L(th.box, th.soft("  nothing fits")))
	}
	return out
}

func loadHistory(h *home.Home, root string) (out []string) {
	b, err := os.ReadFile(filepath.Join(h.Project(root), "history.jsonl"))
	if err != nil {
		return nil
	}
	ls := strings.Split(string(b), "\n")
	for _, l := range ls[max(0, len(ls)-500):] {
		var s string
		if json.Unmarshal([]byte(l), &s) == nil && s != "" {
			out = append(out, s)
		}
	}
	return out
}

func saveHistory(h *home.Home, root, l string) {
	if strings.HasPrefix(l, " ") || len(l) > 8000 {
		return
	}
	if err := os.MkdirAll(h.Project(root), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(h.Project(root), "history.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	b, _ := json.Marshal(l)
	_, _ = f.Write(append(b, '\n'))
	_ = f.Close()
}
