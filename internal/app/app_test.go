package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/imranbru99/opencode-alternative-source-code/internal/chat"
	"github.com/imranbru99/opencode-alternative-source-code/internal/home"
	"github.com/imranbru99/opencode-alternative-source-code/internal/link"
	"github.com/imranbru99/opencode-alternative-source-code/internal/platform"
	"github.com/imranbru99/opencode-alternative-source-code/web"
)

type bench struct {
	t    *testing.T
	s    *service
	srv  *httptest.Server
	stop context.CancelFunc
	dir  string
}

func open(t *testing.T, dir string, private bool) *bench {
	t.Helper()
	a, err := platform.New(platform.Config{DataDir: dir, Secret: "a secret for tests", BaseURL: "http://greenbar.test", AllowPrivateNet: private, Demo: true}, Brand, web.FS)
	if err != nil {
		t.Fatal(err)
	}
	bg, stop := context.WithCancel(context.Background())
	s, err := prepare(bg, a)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SeedDemo(Seed); err != nil {
		t.Fatal(err)
	}
	b := &bench{t: t, s: s, srv: httptest.NewServer(a.Handler()), stop: stop, dir: dir}
	t.Cleanup(b.close)
	return b
}

func (b *bench) close() {
	if b.srv == nil {
		return
	}
	b.stop()
	b.srv.CloseClientConnections()
	b.srv.Close()
	for i := 0; i < 200; i++ {
		b.s.jobs.mu.Lock()
		n := len(b.s.jobs.m)
		b.s.jobs.mu.Unlock()
		if n == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	_ = b.s.a.DB.Close()
	b.srv = nil
}

func (b *bench) uid(n string) int64 {
	return b.s.a.DB.Int("SELECT id FROM users WHERE email=?", n+"@demo.test")
}

type person struct {
	b *bench
	c *http.Client
}

func (b *bench) in(n string) person {
	b.t.Helper()
	jar, _ := cookiejar.New(nil)
	p := person{b, &http.Client{Jar: jar}}
	if code, _ := p.post("/login", url.Values{"email": {n + "@demo.test"}, "password": {"demo-pass-2026"}}); code != 200 {
		b.t.Fatal("sign in", code)
	}
	return p
}

func (p person) get(path string) (int, string) {
	p.b.t.Helper()
	r, err := p.c.Get(p.b.srv.URL + path)
	if err != nil {
		p.b.t.Fatal(err)
	}
	defer func() { _ = r.Body.Close() }()
	x, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(x)
}

func (p person) post(path string, v url.Values) (int, string) {
	p.b.t.Helper()
	r, err := p.c.PostForm(p.b.srv.URL+path, v)
	if err != nil {
		p.b.t.Fatal(err)
	}
	defer func() { _ = r.Body.Close() }()
	x, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(x)
}

// connect pairs a computer the way a developer does it.
func (b *bench) connect(n string) (*link.Team, *home.Home) {
	b.t.Helper()
	h := &home.Home{Dir: b.t.TempDir()}
	p, err := link.Begin(context.Background(), b.srv.URL, n+"-box")
	if err != nil {
		b.t.Fatal(err)
	}
	who := b.in(n)
	if code, x := who.post("/app/devices/connect", url.Values{"code": {strings.ToLower(p.Code)}}); code != 200 || !strings.Contains(x, n+"-box") {
		b.t.Fatal("the code was not found", code)
	}
	if b.s.a.DB.Int("SELECT user_id FROM pairings WHERE code=?", p.Code) != 0 {
		b.t.Fatal("connected without the second yes")
	}
	who.post("/app/devices/connect", url.Values{"code": {p.Code}, "sure": {"yes"}})
	t, err := p.Wait(context.Background(), h)
	if err != nil {
		b.t.Fatal(err)
	}
	if _, err := p.Wait(context.Background(), h); err == nil {
		b.t.Error("the key was given out twice")
	}
	if err := t.Refresh(context.Background()); err != nil {
		b.t.Fatal(err)
	}
	return t, h
}

// provider stands in for the service that runs the models.
type provider struct {
	*httptest.Server
	n     atomic.Int64
	mu    sync.Mutex
	last  *http.Request
	body  map[string]any
	reply func(w http.ResponseWriter, r *http.Request)
}

const good = `data: {"choices":[{"delta":{"content":"Hel"}}]}

data: {"choices":[{"delta":{"content":"lo"}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"read_file","arguments":"{\"path\":"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"a.go\"}"}}]}}]}

data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}

data: {"choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":200}}

data: [DONE]

`

func newProvider(t *testing.T) *provider {
	p := &provider{}
	p.reply = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, good)
	}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.n.Add(1)
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		p.mu.Lock()
		p.last, p.body = r, m
		f := p.reply
		p.mu.Unlock()
		f(w, r)
	}))
	t.Cleanup(func() { p.CloseClientConnections(); p.Close() })
	return p
}

func (p *provider) does(f func(w http.ResponseWriter, r *http.Request)) {
	p.mu.Lock()
	p.reply = f
	p.mu.Unlock()
}

// offer points the demo connection to the stand-in.
func (b *bench) offer(p *provider) {
	if _, err := b.s.a.DB.Run("UPDATE connections SET url=?, secret=? WHERE id=1", p.URL+"/v1", b.s.a.Seal("provider-key-123")); err != nil {
		b.t.Fatal(err)
	}
}

func model(t *testing.T, tm *link.Team, name string) chat.Model {
	t.Helper()
	for _, m := range tm.Models() {
		if m.Info().Name == name {
			return m
		}
	}
	t.Fatal("no model " + name)
	return nil
}

var ids atomic.Int64

func q(text string) chat.Request {
	return chat.Request{ID: fmt.Sprintf("test-question-%08d", ids.Add(1)), Messages: []chat.Message{{Role: "user", Content: text}}, Most: 1000}
}

func (b *bench) ask(id string) Row {
	b.t.Helper()
	r, err := b.s.a.DB.One("SELECT * FROM asks WHERE rid=?", id)
	if err != nil {
		b.t.Fatal(err)
	}
	return r
}

func (b *bench) until(what string, f func() bool) {
	b.t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if f() {
			return
		}
	}
	b.t.Fatal("this never happened: " + what)
}

func TestARelayedQuestion(t *testing.T) {
	b := open(t, t.TempDir(), true)
	p := newProvider(t)
	b.offer(p)
	tm, h := b.connect("editor")
	if tm.Now.Team != "Demo workspace" || tm.Now.Person != "Elena Editor" || len(tm.Now.Rules) != 6 || len(tm.Now.Models) != 3 || len(tm.Now.Recipes) != 3 || tm.Now.Ceiling != 40_000_000 {
		t.Errorf("%+v", tm.Now)
	}
	raw, _ := json.Marshal(tm.Now)
	if strings.Contains(string(raw), p.URL) || strings.Contains(string(raw), "provider-key") || strings.Contains(string(raw), "large-coder") {
		t.Error("the settings tell more than they should")
	}
	before, used := tm.Now.Spent, b.s.a.Used(1, "requests")
	r, text := q("hello"), ""
	out, err := model(t, tm, "thorough").Ask(context.Background(), r, func(s string) { text += s })
	if err != nil || text != "Hello" || out.Text != "Hello" || len(out.Calls) != 1 || out.Calls[0].Function.Arguments != `{"path":"a.go"}` {
		t.Fatalf("%v %q %+v", err, text, out)
	}
	// 1000 tokens at 3 dollars and 200 at 15 dollars a million
	if out.Usage.Micro != 3000+3000 || out.Usage.Left != 40_000_000-before-6000 {
		t.Errorf("%+v, spent before %d", out.Usage, before)
	}
	if p.last.Header.Get("Authorization") != "Bearer provider-key-123" || p.last.Header.Get("X-Request-ID") != "" || p.body["model"] != "large-coder" || p.body["max_tokens"] != 1000.0 {
		t.Errorf("%v %v", p.last.Header, p.body)
	}
	x := b.ask(r.ID)
	if x.S("status") != "done" || x.I("cost") != 6000 || x.I("reserved") < 6000 || strings.Contains(x.S("answer"), "Hello") {
		t.Errorf("%v", x)
	}
	if b.s.a.Used(1, "requests") != used+1 {
		t.Error("the plan was not counted")
	}
	// the same number again is answered from memory and costs nothing
	if out, err = model(t, tm, "thorough").Ask(context.Background(), r, func(string) {}); err != nil || out.Text != "Hello" || p.n.Load() != 1 || b.s.a.Used(1, "requests") != used+1 {
		t.Errorf("%v %+v, asked %d times", err, out, p.n.Load())
	}
	b.s.now = func() time.Time { return time.Now().Add(11 * time.Minute) }
	b.s.tidy()
	b.s.now = time.Now
	if b.ask(r.ID).S("answer") != "" {
		t.Error("the answer was kept too long")
	}
	if _, err = model(t, tm, "thorough").Ask(context.Background(), r, func(string) {}); err == nil || p.n.Load() != 1 {
		t.Error("asked a second time", err)
	}
	// connected again after leaving
	if err := tm.Leave(context.Background()); err != nil {
		t.Error(err)
	}
	if err := tm.Refresh(context.Background()); !errors.Is(err, link.ErrRevoked) {
		t.Error(err)
	}
	if n, err := link.Open(h); n != nil || err != nil {
		t.Error("the key is still on the computer", err)
	}
}

// The line breaks in the middle of an answer: it goes on being written and is fetched, and the service is asked once.
func TestALostConnection(t *testing.T) {
	b := open(t, t.TempDir(), true)
	p := newProvider(t)
	b.offer(p)
	go1 := make(chan struct{})
	p.does(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, good[:strings.Index(good, "data: {\"choices\":[{\"delta\":{\"content\":\"lo")])
		w.(http.Flusher).Flush()
		<-go1
		_, _ = io.WriteString(w, good[strings.Index(good, "data: {\"choices\":[{\"delta\":{\"content\":\"lo"):])
	})
	tm, _ := b.connect("editor")
	r, text := q("hello"), ""
	var once sync.Once
	out, err := model(t, tm, "thorough").Ask(context.Background(), r, func(s string) {
		text += s
		once.Do(func() {
			go func() {
				b.srv.CloseClientConnections()
				time.Sleep(100 * time.Millisecond)
				close(go1)
			}()
		})
	})
	if err != nil || text != "Hello" || len(out.Calls) != 1 || p.n.Load() != 1 || out.Usage.Micro != 6000 {
		t.Errorf("%v %q %+v, asked %d times", err, text, out, p.n.Load())
	}
}

// The server is stopped while a question is out. Afterwards it is lost, booked and not sent again.
func TestARestart(t *testing.T) {
	dir := t.TempDir()
	b := open(t, dir, true)
	p := newProvider(t)
	b.offer(p)
	p.does(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, good[:60])
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	tm, h := b.connect("editor")
	r := q("hello")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := model(t, tm, "thorough").Ask(ctx, r, func(string) {})
		done <- err
	}()
	b.until("the question is out", func() bool { return p.n.Load() == 1 })
	b.close()
	cancel()
	if err := <-done; err == nil {
		t.Error("a broken answer counted as complete")
	}
	b = open(t, dir, true)
	x := b.ask(r.ID)
	if x.S("status") != "lost" || x.I("cost") != x.I("reserved") || x.I("cost") == 0 {
		t.Errorf("%v", x)
	}
	s, _ := h.Server()
	s.URL = b.srv.URL
	if err := h.Save("server.json", s); err != nil {
		t.Fatal(err)
	}
	tm, _ = link.Open(h)
	if err := tm.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := model(t, tm, "thorough").Ask(context.Background(), r, func(string) {}); err == nil || !strings.Contains(err.Error(), "not sent a second time") || p.n.Load() != 1 {
		t.Errorf("%v, asked %d times", err, p.n.Load())
	}
}

func TestStopAndRevoke(t *testing.T) {
	b := open(t, t.TempDir(), true)
	p := newProvider(t)
	b.offer(p)
	gone := make(chan struct{}, 4)
	p.does(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, good[:strings.Index(good, "\n\n")+2])
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		gone <- struct{}{}
	})
	tm, _ := b.connect("editor")
	ctx, cancel := context.WithCancel(context.Background())
	r := q("hello")
	if _, err := model(t, tm, "thorough").Ask(ctx, r, func(string) { cancel() }); !errors.Is(err, chat.ErrStopped) {
		t.Error(err)
	}
	<-gone
	b.until("booked as stopped", func() bool { return b.ask(r.ID).S("status") == "stopped" })
	if x := b.ask(r.ID); x.I("cost") == 0 || x.I("cost") >= x.I("reserved") || !x.B("guessed") {
		t.Errorf("%v", x)
	}
	r = q("again")
	done := make(chan error, 1)
	go func() {
		_, err := model(t, tm, "thorough").Ask(context.Background(), r, func(string) {})
		done <- err
	}()
	b.until("the second question is out", func() bool { return p.n.Load() == 2 })
	id := b.s.a.DB.Int("SELECT id FROM devices WHERE name='editor-box'")
	if code, _ := b.in("viewer").post(fmt.Sprintf("/app/devices/%d/revoke", id), nil); code != 404 {
		t.Error("a viewer disconnected the computer of somebody else", code)
	}
	b.in("manager").post(fmt.Sprintf("/app/devices/%d/revoke", id), nil)
	<-gone
	if err := <-done; err == nil {
		t.Error("the answer went on after the device was revoked")
	}
	if err := tm.Refresh(context.Background()); !errors.Is(err, link.ErrRevoked) || len(tm.Now.Models) != 0 || len(tm.Now.Rules) == 0 {
		t.Errorf("%v %+v", err, tm.Now)
	}
	if _, err := model2(tm).Ask(context.Background(), q("x"), func(string) {}); err == nil || p.n.Load() != 2 {
		t.Error("a revoked device could ask")
	}
}

// model2 asks as if the settings were still there.
func model2(tm *link.Team) chat.Model {
	tm.Now.Models = []link.Offer{{Name: "thorough"}}
	return tm.Models()[0]
}

func TestCeilingWithManyQuestionsAtOnce(t *testing.T) {
	b := open(t, t.TempDir(), true)
	p := newProvider(t)
	b.offer(p)
	hold := make(chan struct{})
	p.does(func(w http.ResponseWriter, _ *http.Request) {
		<-hold
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, good)
	})
	tm, _ := b.connect("manager")
	uid := b.uid("manager")
	used := b.s.a.DB.Int("SELECT SUM(cost) FROM asks WHERE user_id=?", uid)
	// room for the reserve of two questions: 1000 tokens of answer are 15,000, and a few for the question
	if _, err := b.s.a.DB.Run("INSERT INTO ceilings(workspace_id,user_id,amount) VALUES(1,?,?)", uid, (used+34_000)/10_000+1); err != nil {
		t.Fatal(err)
	}
	quota := b.s.a.Used(1, "requests")
	var wg sync.WaitGroup
	var fine, full atomic.Int64
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := model(t, tm, "thorough").Ask(context.Background(), q("hello"), func(string) {})
			switch {
			case err == nil:
				fine.Add(1)
			case strings.Contains(err.Error(), "are left of your"):
				full.Add(1)
			default:
				t.Error(err)
			}
		}()
	}
	b.until("the others were refused", func() bool { return full.Load() >= 4 })
	close(hold)
	wg.Wait()
	if fine.Load() > 2 || fine.Load() < 1 || p.n.Load() != fine.Load() {
		t.Errorf("%d answered, %d refused, %d asked", fine.Load(), full.Load(), p.n.Load())
	}
	if top := ceiling(b.s.a.DB, 1, uid); spent(b.s.a.DB, 1, uid, month(time.Now())) > top {
		t.Error("the ceiling was passed")
	}
	if n := b.s.a.Used(1, "requests"); n != quota+fine.Load() {
		t.Errorf("%d questions were counted for the plan", n-quota)
	}
}

func TestWhenTheServiceFails(t *testing.T) {
	b := open(t, t.TempDir(), true)
	p := newProvider(t)
	b.offer(p)
	tm, _ := b.connect("editor")
	used := b.s.a.Used(1, "requests")
	for _, x := range []struct {
		name, want string
		free       bool
		do         func(w http.ResponseWriter, r *http.Request)
	}{
		{"refused", "refused the key", true, func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"error":{"message":"bad key provider-key-123 at http://inside"}}`, 401)
		}},
		{"redirect", "another address", true, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/elsewhere", 307) }},
		{"error in the stream", "", false, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"error\":{\"message\":\"secret detail provider-key-123\"}}\n\n")
		}},
		{"broken", "", false, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, good[:60])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}},
		{"not an answer", "", false, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html>provider-key-123") }},
	} {
		p.does(x.do)
		n, r := p.n.Load(), q("hello")
		_, err := model(t, tm, "thorough").Ask(context.Background(), r, func(string) {})
		if err == nil || !strings.Contains(err.Error(), x.want) || strings.Contains(err.Error(), "provider-key") || strings.Contains(err.Error(), "inside") {
			t.Errorf("%s: %v", x.name, err)
		}
		if p.n.Load() != n+1 {
			t.Errorf("%s: asked %d times", x.name, p.n.Load()-n)
		}
		if y := b.ask(r.ID); y.S("status") != "failed" || x.free != (y.I("cost") == 0) {
			t.Errorf("%s: %v", x.name, y)
		}
		if x.free {
			used--
		}
		used++
	}
	if n := b.s.a.Used(1, "requests"); n != used {
		t.Errorf("counted %d, want %d", n, used)
	}
	p.Close()
	if _, err := model(t, tm, "thorough").Ask(context.Background(), q("hello"), func(string) {}); err == nil || !strings.Contains(err.Error(), "could not be reached") {
		t.Error(err)
	}
}

func TestPrivateAddressesAreClosed(t *testing.T) {
	b := open(t, t.TempDir(), false)
	p := newProvider(t)
	b.offer(p)
	tm, _ := b.connect("editor")
	if _, err := model(t, tm, "thorough").Ask(context.Background(), q("hello"), func(string) {}); err == nil || p.n.Load() != 0 || strings.Contains(err.Error(), "127.0.0.1") {
		t.Error(err, p.n.Load())
	}
}

func TestRolesOfDevices(t *testing.T) {
	b := open(t, t.TempDir(), true)
	p := newProvider(t)
	b.offer(p)
	tm, _ := b.connect("viewer")
	if len(tm.Now.Models) != 0 || len(tm.Now.Rules) == 0 {
		t.Errorf("%+v", tm.Now)
	}
	if _, err := model2(tm).Ask(context.Background(), q("x"), func(string) {}); err == nil || p.n.Load() != 0 {
		t.Error("a viewer could ask")
	}
	if _, err := tm.Share(context.Background(), "x", []link.Entry{{Kind: "you", Text: "x"}}, true); err == nil {
		t.Error("a viewer could share")
	}
	// somebody leaves
	tm, _ = b.connect("editor")
	if _, err := tm.Share(context.Background(), "mine alone", []link.Entry{{Kind: "you", Text: "x"}}, false); err != nil {
		t.Fatal(err)
	}
	b.in("owner").post(fmt.Sprintf("/app/team/%d", b.uid("editor")), url.Values{"do": {"remove"}})
	if err := tm.Refresh(context.Background()); !errors.Is(err, link.ErrRevoked) {
		t.Error(err)
	}
	b.s.tidy()
	if b.s.a.DB.Int("SELECT COUNT(*) FROM talks WHERE title='mine alone'") != 0 || b.s.a.DB.Int("SELECT COUNT(*) FROM talks WHERE user_id=?", b.uid("editor")) != 1 {
		t.Error("private talks of somebody who left are still there, or those of the team are gone")
	}
	if err := b.s.a.AddMember(1, b.uid("editor"), "editor"); err != nil {
		t.Fatal(err)
	}
	if err := tm.Refresh(context.Background()); !errors.Is(err, link.ErrRevoked) {
		t.Error("an old key came back to life")
	}
}

func TestSharing(t *testing.T) {
	b := open(t, t.TempDir(), true)
	tm, _ := b.connect("editor")
	es := []link.Entry{
		{Kind: "you", Text: "The key is AKIAIOSFODNN7EXAMPLE ok <script>alert(1)</script> \x1b[31m"},
		{Kind: "tool", Title: "edit a.go", State: "done", Detail: "--- a/a.go\n+++ b/a.go\n@@ -5 +5 @@\n-old <b>\n+new <b>\n"},
		{Kind: "model", Text: "İstanbul İİİİ ends with **needle** <img src=x onerror=alert(1)> [x](javascript:alert(1))"},
	}
	u, err := tm.Share(context.Background(), "Quiet zebrafinch", es, false)
	if err != nil {
		t.Fatal(err)
	}
	path := strings.TrimPrefix(u, "http://greenbar.test")
	elena, owner := b.in("editor"), b.in("owner")
	code, x := elena.get(path)
	if code != 200 || strings.Contains(x, "AKIA") || !strings.Contains(x, "[hidden]") || strings.Contains(x, "<script>alert") || strings.Contains(x, "<img src=x") || strings.Contains(x, "href=\"javascript") || !strings.Contains(x, `<tr class="add">`) {
		t.Error(code, "the page is not as it should be")
	}
	for _, y := range []string{path, path + "/export.md"} {
		if code, _ := owner.get(y); code != 404 {
			t.Error("the owner can open a private talk", y, code)
		}
	}
	for _, y := range []string{"/app/talks", "/app/talks?q=zebrafinch", "/app", "/app/activity"} {
		if _, x := owner.get(y); strings.Contains(x, "Quiet zebrafinch") {
			t.Error("the owner sees a private talk on", y)
		}
	}
	for _, y := range []string{"/remark", "/seen", "/link", "/unlink", "/delete"} {
		if code, _ := owner.post(path+y, url.Values{"text": {"x"}, "n": {"1"}, "seen": {"team"}, "days": {"1"}}); code != 404 {
			t.Error(y, code)
		}
	}
	if _, x := elena.get("/app/talks?q=NEEDLE"); !strings.Contains(x, "<mark>needle</mark>") {
		t.Error("the search cut the wrong place")
	}
	// a link for people outside
	elena.post(path+"/link", url.Values{"days": {"7"}})
	_, x = elena.get(path)
	i := strings.Index(x, "http://greenbar.test/s/")
	if i < 0 {
		t.Fatal("no link")
	}
	open := x[i+len("http://greenbar.test"):]
	open = open[:strings.IndexByte(open, '"')]
	elena.post(path+"/remark", url.Values{"n": {"3"}, "text": {"a word among colleagues"}})
	jar, _ := cookiejar.New(nil)
	out := person{b, &http.Client{Jar: jar}}
	code, x = out.get(open)
	if code != 200 || !strings.Contains(x, "needle") || strings.Contains(x, "Elena") || strings.Contains(x, "among colleagues") || strings.Contains(x, "editor-box") || strings.Contains(x, "Demo workspace") {
		t.Error("the open page", code)
	}
	owner.post("/app/costs/policy", url.Values{"ceiling": {""}, "days": {"30"}})
	if code, _ := out.get(open); code != 404 {
		t.Error("a link works although links are switched off", code)
	}
	if code, x := elena.post(path+"/link", url.Values{"days": {"7"}}); code != 200 || !strings.Contains(x, "switched off") {
		t.Error("a link was made although links are switched off")
	}
	owner.post("/app/costs/policy", url.Values{"ceiling": {""}, "days": {"1"}, "links": {"1"}})
	if code, _ := out.get(open); code != 200 {
		t.Error(code)
	}
	if _, err := b.s.a.DB.Run("UPDATE links SET expires_at=?", platform.Now()-1); err != nil {
		t.Fatal(err)
	}
	if code, _ := out.get(open); code != 404 {
		t.Error("a link that has ended still works", code)
	}
}

func TestSomebodyElseApproves(t *testing.T) {
	b := open(t, t.TempDir(), true)
	owner, mahin, elena := b.in("owner"), b.in("manager"), b.in("editor")
	mahin.post("/app/recipes/write", url.Values{"kind": {"command"}, "name": {"Tidy"}, "about": {"x"}, "text": {"x"}, "tools": {"edit"}})
	if b.s.a.DB.Int("SELECT COUNT(*) FROM recipes WHERE name='Tidy'") != 0 {
		t.Error("a name with a capital letter")
	}
	mahin.post("/app/recipes/write", url.Values{"kind": {"command"}, "name": {"/tidy"}, "about": {"Tidies"}, "text": {"Tidy $INPUT"}, "tools": {"run", "edit", "sudo"}})
	id := b.s.a.DB.Int("SELECT id FROM recipes WHERE name='tidy'")
	at := fmt.Sprintf("/app/recipes/%d/v/1", id)
	live := func() int64 { return b.s.a.DB.Int("SELECT live FROM recipes WHERE id=?", id) }
	if b.s.a.DB.Int("SELECT COUNT(*) FROM versions WHERE recipe_id=? AND tools='edit run'", id) != 1 {
		t.Error("the tools were not cleaned")
	}
	mahin.post(at, url.Values{"do": {"approve"}})
	owner.post(at, url.Values{"do": {"approve"}})
	owner.post(at, url.Values{"do": {"live"}})
	if live() != 0 {
		t.Error("a draft came into use")
	}
	mahin.post(at, url.Values{"do": {"submit"}})
	mahin.post(at, url.Values{"do": {"approve"}})
	if live() != 0 {
		t.Error("somebody approved their own text")
	}
	if code, _ := elena.post(at, url.Values{"do": {"approve"}}); code != 403 || live() != 0 {
		t.Error("an editor approved", code)
	}
	owner.post(at, url.Values{"do": {"approve"}})
	if live() != 1 {
		t.Error("not in use")
	}
	tm, _ := b.connect("viewer")
	found := false
	for _, r := range tm.Now.Recipes {
		found = found || r.Name == "tidy" && r.Version == 1 && strings.Join(r.Tools, " ") == "edit run"
	}
	if !found {
		t.Errorf("%+v", tm.Now.Recipes)
	}
	mahin.post(fmt.Sprintf("/app/recipes/%d/write", id), url.Values{"about": {"Tidies"}, "text": {"Second"}, "name": {"other"}})
	mahin.post(fmt.Sprintf("/app/recipes/%d/v/2", id), url.Values{"do": {"submit"}})
	owner.post(fmt.Sprintf("/app/recipes/%d/v/2", id), url.Values{"do": {"refuse"}})
	if b.s.a.DB.Int("SELECT COUNT(*) FROM versions WHERE recipe_id=? AND status='refused'", id) != 0 {
		t.Error("refused without a reason")
	}
	owner.post(fmt.Sprintf("/app/recipes/%d/v/2", id), url.Values{"do": {"approve"}})
	owner.post(at, url.Values{"do": {"live"}})
	if live() != 1 {
		t.Error("the way back does not work")
	}
}

func TestSmallThings(t *testing.T) {
	for in, want := range map[string]int64{"": -1, "0": 0, "12.50": 1250, "$3": 300, "0.29": 29} {
		if n, err := cents(in); err != nil || n != want {
			t.Error(in, n, err)
		}
	}
	for _, in := range []string{"-1", "NaN", "1e99", "abc", "Inf"} {
		if n, err := cents(in); err == nil {
			t.Error(in, n)
		}
	}
	for in, want := range map[int64]string{0: "$0.00", 1: "less than $0.01", 1_234_567: "$1.23", 1_995_000: "$2.00", 999_999: "$1.00"} {
		if s := dollars(in); s != want {
			t.Error(in, s)
		}
	}
	if price(1, 1) != 1 || price(1_000_000, 300) != 3_000_000 {
		t.Error("price")
	}
	for range 200 {
		c := newCode()
		if cleanCode(strings.ToLower(strings.Replace(c, "-", " ", 1))) != c {
			t.Fatal(c)
		}
	}
	md := markdown(Row{"title": "x"}, []Row{{"kind": "shell", "title": "ls", "state": "done", "detail": "```\n# not a heading\n"}})
	if !strings.Contains(md, "````text\n```") {
		t.Error(md)
	}
	if !bytes.Contains(event("x", Row{"a": "b\nc"}), []byte(`"b\nc"`)) {
		t.Error("an event with a line break")
	}
}
