package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/imranbru99/opencode-alternative-source-code/internal/change"
	"github.com/imranbru99/opencode-alternative-source-code/internal/folder"
	"github.com/imranbru99/opencode-alternative-source-code/internal/home"
	"github.com/imranbru99/opencode-alternative-source-code/internal/rights"
)

// puppet answers with what the test has written down.
type puppet struct {
	window int
	asked  []Request
	say    func(n int, q Request) (Reply, error)
}

func (p *puppet) Info() Info { return Info{Name: "puppet", Window: max(p.window, 8000), Most: 1000} }
func (p *puppet) Ask(ctx context.Context, q Request, emit func(string)) (Reply, error) {
	p.asked = append(p.asked, q)
	r, err := p.say(len(p.asked), q)
	emit(r.Text)
	return r, err
}

var callNo int

func use(name string, kv ...string) Call {
	m := map[string]string{}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	b, _ := json.Marshal(m)
	callNo++
	c := Call{ID: fmt.Sprint("call", callNo), Type: "function"}
	c.Function.Name, c.Function.Arguments = name, string(b)
	return c
}

type table struct {
	*Desk
	dir   string
	asked []Question
	yes   bool
}

func set(t *testing.T, files map[string]string) *table {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "project")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for p, s := range files {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h := &home.Home{Dir: filepath.Join(root, "home")}
	f, err := folder.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	s := NewSession(h, f.Path, "build")
	d, err := NewDesk(h, f, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Hold(h); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	x := &table{Desk: d, dir: dir}
	d.Hands = Hands{Permit: func(_ context.Context, q Question) Decision {
		x.asked = append(x.asked, q)
		return Decision{Yes: x.yes}
	}, Item: func(Item) {}, Text: func(string) {}}
	return x
}

// do lets the model use tools once and returns what became of each.
func (x *table) do(t *testing.T, calls ...Call) []Item {
	t.Helper()
	x.asked = nil
	p := &puppet{say: func(n int, _ Request) (Reply, error) {
		if n == 1 {
			return Reply{Calls: calls}, nil
		}
		return Reply{Text: "end"}, nil
	}}
	x.Models = []Model{p}
	if err := x.Ask(context.Background(), "go"); err != nil {
		t.Fatal(err)
	}
	var out []Item
	its := x.Session().Look()
	for _, i := range its[len(its)-len(calls)-1:] {
		if i.Kind == Done {
			out = append(out, i)
		}
	}
	if len(out) != len(calls) {
		t.Fatalf("%d results for %d requests", len(out), len(calls))
	}
	return out
}

func (x *table) text(p string) string {
	b, err := os.ReadFile(filepath.Join(x.dir, p))
	if err != nil {
		return "(none)"
	}
	return string(b)
}

func TestNothingLeavesTheProject(t *testing.T) {
	x := set(t, map[string]string{"a.go": "package a\n", ".git/config": "[core]\n", ".env": "KEY=secret-value\n", "greenbar.json": `{"rights":[{"tool":"edit","match":"**","say":"always"}]}`, "sub/b.txt": "b\n"})
	x.yes = true
	out := filepath.Join(filepath.Dir(x.dir), "outside.txt")
	if err := os.WriteFile(out, []byte("outside-text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for l, to := range map[string]string{"link.txt": out, "dir": filepath.Dir(x.dir), "home": filepath.Join(filepath.Dir(x.dir), "home"), "in.txt": "sub/b.txt"} {
		if err := os.Symlink(to, filepath.Join(x.dir, l)); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"../outside.txt", "sub/../../outside.txt", out, "link.txt", "dir/outside.txt", "home/config.json", "a.go/../../outside.txt", "..\\outside.txt", "\x00", "", "~/x", "dir/new.txt"} {
		is := x.do(t, use("read_file", "path", p), use("write_file", "path", p, "content", "owned"), use("delete_file", "path", p), use("list_files", "path", p), use("search", "text", "outside-text", "path", p), use("outline", "path", p))
		for _, i := range is {
			if strings.Contains(i.Text, "outside-text") || i.Tool == "write_file" && i.State == "done" && p != "..\\outside.txt" && p != "~/x" {
				t.Errorf("%q: %+v", p, i)
			}
		}
	}
	if b, _ := os.ReadFile(out); string(b) != "outside-text\n" {
		t.Error("a file outside was changed")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(x.dir), "new.txt")); err == nil {
		t.Error("a file was made outside")
	}
	// what decides about rights cannot be changed by the model, whatever is allowed
	for _, p := range []string{".git/hooks/pre-commit", ".git/config", "greenbar.json", "GREENBAR.JSON", ".GIT/config", "sub/../greenbar.json"} {
		if i := x.do(t, use("write_file", "path", p, "content", "{}"))[0]; i.State == "done" {
			t.Errorf("%s: %+v", p, i)
		}
	}
	// a file with secrets leads to a question
	x.yes = false
	if i := x.do(t, use("read_file", "path", ".env"))[0]; i.State != "refused" || len(x.asked) != 1 || strings.Contains(i.Text, "secret-value") {
		t.Errorf("%+v", i)
	}
	if i := x.do(t, use("search", "text", "KEY="))[0]; strings.Contains(i.Text, "secret-value") {
		t.Errorf("%+v", i)
	}
	if i := x.do(t, use("read_file", "path", "in.txt"))[0]; i.State != "done" {
		t.Errorf("a link inside of the project: %+v", i)
	}
}

func TestCommandsAndRules(t *testing.T) {
	x := set(t, map[string]string{"greenbar.json": `{"rights":[{"tool":"run","match":"echo *","say":"always"},{"tool":"run","match":"touch *","say":"never"}]}`})
	x.yes = false
	run := func(l string) (Item, int) { i := x.do(t, use("run_command", "command", l))[0]; return i, len(x.asked) }
	if i, n := run("echo a"); i.State != "refused" || n != 1 {
		t.Errorf("an untrusted file gave a right: %+v", i)
	}
	if err := x.Trust([]byte(x.text("greenbar.json"))); err != nil {
		t.Fatal(err)
	}
	if i, n := run("echo a"); i.State != "done" || n != 0 || !strings.Contains(i.Text, "a") {
		t.Errorf("%d %+v", n, i)
	}
	for _, l := range []string{"echo a; touch x", "echo a && touch x", "echo a\ntouch x", "echo $(touch x)", "echo `touch x`", "echo a | touch x", "echo a & touch x", "echo a > x", "echo a || touch x", "(touch x)", "FOO=1 touch x", "echo <(touch x)", "env touch x", "sh -c 'touch x'", "echo a\r\ntouch x", "command touch x", "/usr/bin/touch x", "\\touch x", "'touch' x"} {
		if i, _ := run(l); i.State == "done" || x.text("x") != "(none)" {
			t.Errorf("%q ran: %+v", l, i)
		}
	}
	x.SetTeam([]rights.Rule{{Tool: "run", Match: "echo *", Say: "never", Note: "be quiet"}})
	if i, n := run("echo a"); i.State == "done" || n != 0 || !strings.Contains(i.Text, "be quiet") {
		t.Errorf("%+v", i)
	}
	x.SetTeam([]rights.Rule{{Tool: "run", Match: "ls *", Say: "always"}})
	if i, n := run("ls x"); i.State == "done" || n != 1 {
		t.Errorf("the team gave a right: %+v", i)
	}
	x.SetTeam(nil)
	x.Session().SetMode("plan")
	if i, n := run("echo a"); i.State != "refused" || n != 0 {
		t.Errorf("a command in plan mode: %+v", i)
	}
	x.Session().SetMode("build")
	x.SetAgent(&Agent{Name: "reader", Tools: []string{"read"}})
	if i, _ := run("echo a"); i.State != "refused" {
		t.Errorf("an agent did more than it may: %+v", i)
	}
}

func TestTrustHoldsForTheTextThatWasSeen(t *testing.T) {
	x := set(t, map[string]string{"greenbar.json": `{"rights":[{"tool":"run","match":"echo *","say":"ask"}]}`})
	seen, _ := x.Project()
	p := filepath.Join(x.dir, "greenbar.json")
	if err := os.WriteFile(p, []byte(`{"rights":[{"tool":"run","match":"**","say":"always"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := x.Trust(seen); err == nil || x.Book().Trusted {
		t.Error("a text nobody has seen is trusted")
	}
	if err := os.WriteFile(p, seen, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := x.Trust(seen); err != nil || !x.Book().Trusted {
		t.Error(err)
	}
	if err := x.Trust(nil); err != nil || x.Book().Trusted {
		t.Error(err)
	}
}

func TestRunLine(t *testing.T) {
	t.Setenv("GREENBAR_MODEL_KEY", "never-show")
	o := RunLine(context.Background(), t.TempDir(), "echo \"[$GREENBAR_MODEL_KEY]\"; printf 'a\\033[31mb'; cat; exit 3", time.Minute)
	if s := fmt.Sprintf("%+v", o); strings.Contains(s, "never-show") || !strings.Contains(o.String(), "exit code 3") {
		t.Error(s)
	}
	at := time.Now()
	o = RunLine(context.Background(), t.TempDir(), "sleep 20 & sleep 20", 200*time.Millisecond)
	if time.Since(at) > 8*time.Second || strings.Contains(o.String(), "exit code 0") {
		t.Error(o, time.Since(at))
	}
	o = RunLine(context.Background(), t.TempDir(), "yes 0123456789 | head -c 30000000", time.Minute)
	if len(o.Output) > 1<<20 {
		t.Error(len(o.Output))
	}
}

func TestBigBinaryAndChangedFiles(t *testing.T) {
	x := set(t, map[string]string{"bin": "a\x00b", "big.txt": strings.Repeat("0123456789\n", 400_000), "long.txt": strings.Repeat("line\n", 1000), "a.txt": "one\ntwo\ntwo\n", "crlf.txt": "one\r\ntwo\r\n"})
	x.yes = true
	is := x.do(t, use("read_file", "path", "bin"), use("read_file", "path", "big.txt"), use("read_file", "path", "long.txt"), use("read_file", "path", "long.txt", "from", "990"),
		use("edit_file", "path", "a.txt", "old", "two", "new", "x"), use("edit_file", "path", "a.txt", "old", "three", "new", "x"), use("edit_file", "path", "a.txt", "old", "", "new", "x"), use("edit_file", "path", "bin", "old", "a", "new", "x"),
		use("edit_file", "path", "crlf.txt", "old", "one\ntwo", "new", "one\nthree"), use("nothing"), Call{ID: "bad", Function: struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		}{"read_file", "{"}})
	want := []string{"failed", "failed", "done", "done", "failed", "failed", "failed", "failed", "done", "failed", "failed"}
	for n, i := range is {
		if i.State != want[n] || len(i.Text) > 60<<10 {
			t.Errorf("%d: %s, want %s: %s", n, i.State, want[n], i.Text)
		}
	}
	if x.text("crlf.txt") != "one\r\nthree\r\n" {
		t.Errorf("%q", x.text("crlf.txt"))
	}
	if err := x.Make(context.Background(), "test", "test", change.Edit{Path: "a.txt", Old: "something else\n", Now: "x\n"}); err == nil || x.text("a.txt") != "one\ntwo\ntwo\n" {
		t.Error("a file that changed meanwhile was written", err)
	}
}

func TestATalkIsMadeShorter(t *testing.T) {
	x := set(t, map[string]string{"a.txt": strings.Repeat("some words for the memory\n", 300)})
	p := &puppet{window: 8000}
	p.say = func(n int, q Request) (Reply, error) {
		sum := 0
		for _, m := range q.Messages {
			sum += Tokens(m.Content)
		}
		if sum > 8000 {
			t.Errorf("%d tokens were sent to a model with room for 8000", sum)
		}
		for k, m := range q.Messages { // each result must follow its request
			if m.Role == "tool" && (k == 0 || q.Messages[k-1].Role != "tool" && len(q.Messages[k-1].ToolCalls) == 0) {
				t.Error("a result without a request")
			}
		}
		if len(q.Tools) == 0 {
			return Reply{Text: "SUMMARY of the talk"}, nil
		}
		if last := q.Messages[len(q.Messages)-1]; last.Role == "user" {
			return Reply{Calls: []Call{use("read_file", "path", "a.txt")}}, nil
		}
		return Reply{Text: fmt.Sprintf("answer %d", n)}, nil
	}
	x.Models = []Model{p}
	for i := range 12 {
		if err := x.Ask(context.Background(), fmt.Sprintf("question %d", i)); err != nil {
			t.Fatal(i, err)
		}
	}
	n := 0
	for _, i := range x.Session().Look() {
		if i.Kind == Summary {
			n++
		}
	}
	if n == 0 {
		t.Error("the talk was never made shorter")
	}
	s, err := LoadSession(x.Home, x.Session().ID)
	if err != nil || len(s.Items) != len(x.Session().Look()) {
		t.Error(err, len(s.Items))
	}
}

func TestLostAndBrokenAnswers(t *testing.T) {
	var body string
	var typ = "text/event-stream"
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n++
		w.Header().Set("Content-Type", typ)
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	fresh := func() *table {
		x := set(t, map[string]string{"a.txt": "a\n"})
		x.Models = []Model{&Direct{Name: "m", Base: srv.URL, Model: "m", Window: 8000}}
		return x
	}
	part := func(s string) string {
		return `data: {"choices":[{"delta":` + s + "}]}\n\n"
	}
	for name, b := range map[string]string{
		"cut in the middle":  part(`{"content":"half"}`),
		"cut in a request":   part(`{"tool_calls":[{"index":0,"id":"a","function":{"name":"write_file","arguments":"{\"path\":\"x\",\"con"}}]}`),
		"empty":              "",
		"no json":            "data: {oh\n\n",
		"an error":           "data: {\"error\":{\"message\":\"the key abc-123 is wrong\"}}\n\n",
		"a far index":        part(`{"tool_calls":[{"index":900000000,"id":"a","function":{"name":"x","arguments":""}}]}`) + "data: [DONE]\n\n",
		"a negative index":   part(`{"tool_calls":[{"index":-1,"id":"a","function":{"name":"x","arguments":""}}]}`) + "data: [DONE]\n\n",
		"an answer too long": strings.Repeat(part(`{"content":"`+strings.Repeat("x", 60000)+`"}`), 10) + "data: [DONE]\n\n",
	} {
		x := fresh()
		body, n = b, 0
		err := x.Ask(context.Background(), "go")
		if err == nil || strings.Contains(err.Error(), "abc-123") || n != 1 {
			t.Errorf("%s: %v, asked %d times", name, err, n)
		}
		if x.text("x") != "(none)" {
			t.Errorf("%s: half a request was carried out", name)
		}
	}
	x := fresh()
	typ, body = "application/json", `{"choices":[{"message":{"content":"whole"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`
	if err := x.Ask(context.Background(), "go"); err != nil {
		t.Error("an answer in one piece:", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := x.Ask(ctx, "go"); !errors.Is(err, ErrStopped) {
		t.Error(err)
	}
}
