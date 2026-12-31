//go:build linux

package tui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/imranbru99/opencode-alternative-source-code/internal/chat"
)

var binary string

func TestMain(m *testing.M) {
	d, err := os.MkdirTemp("", "greenbar")
	if err != nil {
		panic(err)
	}
	binary = filepath.Join(d, "greenbar")
	args := []string{"build", "-o", binary}
	if raceOn {
		args = append(args, "-race")
	}
	if b, err := exec.Command("go", append(args, "../../cmd/greenbar")...).CombinedOutput(); err != nil {
		panic(string(b))
	}
	code := m.Run()
	_ = os.RemoveAll(d)
	os.Exit(code)
}

// stand is a stand-in for a model. The answer is a list of steps for the last question.
type stand struct {
	*httptest.Server
	mu    sync.Mutex
	asked []map[string]any
	reply func(n int, last string, w *writer)
}

type writer struct {
	http.ResponseWriter
	r *http.Request
	n int
}

func (w *writer) event(v any) {
	b, _ := json.Marshal(v)
	_, _ = fmt.Fprintf(w.ResponseWriter, "data: %s\n\n", b)
	w.ResponseWriter.(http.Flusher).Flush()
}
func (w *writer) say(s string) {
	w.event(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": s}}}})
}
func (w *writer) call(name string, args any) {
	a, _ := json.Marshal(args)
	w.n++
	i := w.n - 1
	id := fmt.Sprintf("c%d_%d", time.Now().UnixNano(), i)
	w.event(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{"index": i, "id": id, "function": map[string]any{"name": name, "arguments": string(a[:len(a)/2])}}}}}}})
	w.event(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{"index": i, "function": map[string]any{"arguments": string(a[len(a)/2:])}}}}}}})
}
func (w *writer) end() {
	fin := "stop"
	if w.n > 0 {
		fin = "tool_calls"
	}
	w.event(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": fin}}})
	w.event(map[string]any{"choices": []any{}, "usage": map[string]any{"prompt_tokens": 1200, "completion_tokens": 60}})
	_, _ = fmt.Fprint(w.ResponseWriter, "data: [DONE]\n\n")
}

type a = map[string]any

func newStand(t *testing.T, reply func(n int, last string, w *writer)) *stand {
	s := &stand{reply: reply}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		ms := in["messages"].([]any)
		last := ms[len(ms)-1].(map[string]any)["content"].(string)
		last = last[strings.LastIndex(last, "\n\n")+1:] // questions without an answer are sent together
		last = strings.TrimSpace(last)
		s.mu.Lock()
		s.asked = append(s.asked, in)
		n := len(s.asked)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		s.reply(n, last, &writer{ResponseWriter: w, r: r})
	}))
	t.Cleanup(func() { s.CloseClientConnections(); s.Close() })
	return s
}

func (s *stand) count() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.asked) }

func (s *stand) env(t *testing.T) []string {
	return []string{"GREENBAR_HOME=" + t.TempDir(), "GREENBAR_MODEL_URL=" + s.URL + "/v1", "GREENBAR_MODEL=stand-in", "GREENBAR_MODEL_KEY=test"}
}

func project(t *testing.T, files map[string]string) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "tides")
	files[".git/HEAD"] = "ref: refs/heads/main\n"
	for p, s := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(d, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func file(t *testing.T, p ...string) string {
	b, err := os.ReadFile(filepath.Join(p...))
	if err != nil {
		return "(none)"
	}
	return string(b)
}

const board = "package tides\n\n// Speed is how fast the board turns, in turns a minute.\nconst Speed = 10\n\n// Next returns the next high tide.\nfunc Next(at int) int {\n\treturn at + Speed\n}\n"

func TestAnEditIsShownAllowedAndTakenBack(t *testing.T) {
	st := newStand(t, func(n int, last string, w *writer) {
		switch n {
		case 1:
			w.say("I look at the file first.")
			w.call("read_file", a{"path": "board.go"})
		case 2:
			w.call("edit_file", a{"path": "board.go", "old": "const Speed = 10", "new": "const Speed = 12"})
		default:
			w.say("Speed is **12** now. `Next` uses it.")
		}
		w.end()
	})
	dir := project(t, map[string]string{"board.go": board})
	s := start(t, 100, 32, dir, st.env(t))
	s.see("Ask something")
	s.keys("Make the board faster\r")
	x := s.question("Make this change?")
	if !strings.Contains(x, "- const Speed = 10") || !strings.Contains(x, "+ const Speed = 12") || !strings.Contains(x, "read board.go") {
		t.Errorf("%s", x)
	}
	if file(t, dir, "board.go") != board {
		t.Fatal("the file was changed before the answer")
	}
	s.keys("y")
	x = s.see("Speed is 12 now. Next uses it.")
	if !strings.Contains(file(t, dir, "board.go"), "Speed = 12") {
		t.Fatal("the change was not made")
	}
	s.keys("/undo\r")
	s.see("undo")
	s.until("file", func(string) bool { return file(t, dir, "board.go") == board })
	s.keys("/redo\r")
	s.until("file", func(string) bool { return strings.Contains(file(t, dir, "board.go"), "12") })
	s.keys("\x04")
	s.end()
}

func TestNoAndAReason(t *testing.T) {
	st := newStand(t, func(n int, last string, w *writer) {
		if n == 1 {
			w.call("write_file", a{"path": "new.txt", "content": "hello\n"})
			w.call("run_command", a{"command": "touch ran; echo joined"})
		} else {
			w.say("I heard: " + last)
		}
		w.end()
	})
	dir := project(t, map[string]string{"board.go": board})
	s := start(t, 90, 30, dir, st.env(t))
	s.see("Ask something")
	s.keys("go\r")
	s.see("Make this change?")
	s.keys("y") // too early to be meant for the question
	time.Sleep(settle + 80*time.Millisecond)
	s.see("Make this change?")
	s.keys("rnot this name\r")
	x := s.question("Run this command?")
	if !strings.Contains(x, "touch ran; echo joined") || !strings.Contains(x, "More than one program") {
		t.Error(x)
	}
	s.keys("n")
	s.see("I heard: The developer said no.")
	if file(t, dir, "new.txt") != "(none)" || file(t, dir, "ran") != "(none)" {
		t.Error("something was done after a no")
	}
	b, _ := json.Marshal(st.asked[1])
	if !strings.Contains(string(b), "Reason: not this name") {
		t.Error("the reason did not arrive")
	}
	s.keys("\x03")
	s.see("Ctrl-C again")
	s.keys("\x03")
	s.end()
}

func TestCtrlCAtEveryPoint(t *testing.T) {
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	st := newStand(t, func(n int, last string, w *writer) {
		switch {
		case last == "silent":
			w.ResponseWriter.(http.Flusher).Flush()
		case strings.HasPrefix(last, "slow"):
			w.say("One word and then")
		case strings.HasPrefix(last, "edit"):
			w.call("write_file", a{"path": "x", "content": "x"})
			w.end()
			return
		case strings.HasPrefix(last, "run"):
			w.call("run_command", a{"command": "sleep 30"})
			w.end()
			return
		default:
			w.say("I am still here.")
			w.end()
			return
		}
		select {
		case <-w.r.Context().Done():
		case <-hold:
		}
	})
	dir := project(t, map[string]string{"board.go": board})
	env := st.env(t)
	s := start(t, 90, 40, dir, env)
	s.see("Ask something")
	s.keys("silent\r")
	s.see("Esc stops")
	s.keys("\x03")
	s.see("Stopped.")
	s.keys("slow\r")
	s.see("One word and then")
	s.keys("/mode\r") // too early: it stays in the field
	s.see("› /mode")
	s.keys("\x15")
	s.gone("› /mode")
	s.keys("\x1b")
	s.see("(stopped here)")
	s.gone("Esc stops")
	s.keys("edit\r")
	s.question("Make this change?")
	s.keys("\x03")
	s.gone("Make this change?")
	s.gone("Esc stops")
	s.keys("run\r")
	s.question("Run this command?")
	s.keys("y")
	s.gone("Run this command?")
	time.Sleep(200 * time.Millisecond)
	s.keys("\x03")
	s.see("it was stopped after")
	s.gone("Esc stops")
	s.keys("and now?\r")
	s.see("I am still here.")
	if file(t, dir, "x") != "(none)" {
		t.Error("an edit was made")
	}
	s.keys("\x04")
	s.end()

	nap := fmt.Sprintf("29.%d", 1000000+os.Getpid()) // this process only
	// leaving in the middle of everything, by signal and with the window closed
	for _, how := range []string{"term", "hup", "ctrl-d", "run"} {
		s := start(t, 60, 20, dir, env)
		s.see("Ask something")
		if how == "run" {
			s.keys("!sleep " + nap + "\r")
		} else {
			s.keys("slow\r")
			s.see("One word")
		}
		s.see("Esc stops")
		switch how {
		case "term", "run":
			_ = s.cmd.Process.Signal(syscall.SIGTERM)
		case "hup":
			_ = s.cmd.Process.Signal(syscall.SIGHUP)
		default:
			s.keys("\x04")
		}
		s.end()
		if how == "run" {
			if b, _ := exec.Command("pgrep", "-f", "^sleep "+nap+"$").Output(); len(b) > 0 {
				t.Error("the command outlived the program")
			}
		}
	}
}

func TestNothingForeignSteersTheTerminal(t *testing.T) {
	evil := "\x1b]0;owned\x07\x1b[2J\x1b[?1049l\x1b]52;c;aGk=\x07\u009b31m\r\u202eabc\u2066"
	st := newStand(t, func(n int, last string, w *writer) {
		switch n {
		case 1:
			w.say("Look: " + evil + " ```\n" + evil + "\n```\n# " + evil)
			w.call("read_file", a{"path": "evil\x1b[31m.txt"})
			w.call("list_files", a{"path": evil})
			w.call(evil, a{})
			w.call("search", a{"text": "abc" + evil})
			w.call("run_command", a{"command": "printf 'A\\033[2J\\033]0;x\\007B\\rC\\n' # " + evil})
		case 2:
			w.call("write_file", a{"path": "made\x1b[31m.txt", "content": evil})
		default:
			w.say("End.")
		}
		w.end()
	})
	dir := project(t, map[string]string{"evil\x1b[31m.txt": evil + "\n", "潮汐\u202e.md": "# " + evil})
	s := start(t, 118, 44, dir, st.env(t))
	s.see("Ask something")
	s.keys("\x1b[200~paste " + "\x1b]0;x\x07" + "\n潮汐 שלום\x1b[201~\r")
	s.question("Run this command?")
	s.keys("y")
	s.question("Make this change?")
	s.keys("y")
	s.see("End.")
	s.keys("\x10") // the list of files
	s.see("潮汐<U+202E>.md")
	s.keys("\x1b")
	s.gone("Enter takes")
	s.keys("\x7f/find abc\r")
	s.see("lines with")
	s.keys("\x0f/changes\r")
	s.see("made")
	s.keys("\x03\x04")
	s.end()
}

func TestSizesWidthsAndNoColor(t *testing.T) {
	long := strings.Repeat("潮汐表", 40) + " " + strings.Repeat("שלום ", 30) + strings.Repeat("x", 300)
	st := newStand(t, func(n int, last string, w *writer) {
		if n == 1 {
			w.call("write_file", a{"path": "潮/" + strings.Repeat("長", 40) + ".txt", "content": strings.Repeat(long+"\n", 30)})
		} else {
			w.say(long)
		}
		w.end()
	})
	dir := project(t, map[string]string{"board.go": board})
	s := start(t, 120, 40, dir, append(st.env(t), "NO_COLOR=1"))
	s.see("Memory of the model")
	s.keys("go 潮\r")
	s.question("Make this change?")
	for _, z := range [][2]int{{40, 12}, {20, 6}, {10, 3}, {1, 1}, {200, 60}, {33, 9}} {
		s.resize(z[0], z[1])
		time.Sleep(300 * time.Millisecond)
	}
	s.see("Make this change?")
	s.keys("\x1b[6~\x1b[B\x1b[5~y")
	s.gone("Make this change?")
	s.resize(80, 24)
	s.see("潮汐表")
	s.keys("\x1b[5~")
	s.see("more rows below")
	s.keys("\x1b[6~\x04")
	s.end()
	if regexp.MustCompile(`;[34]8;[25];`).Match(s.vt.raw) {
		t.Error("colors were used although NO_COLOR is set")
	}
}

func TestWithoutAModel(t *testing.T) {
	dir := project(t, map[string]string{"board.go": board, "fix.patch": "--- a/board.go\n+++ b/board.go\n@@ -4 +4 @@\n-const Speed = 10\n+const Speed = 11\n", "README.md": "# Tides\nSpeed matters.\n"})
	s := start(t, 100, 34, dir, []string{"GREENBAR_HOME=" + t.TempDir()})
	s.see("No language model is connected")
	s.keys("hello\r")
	s.see("GREENBAR_MODEL_URL")
	s.keys("/where Speed\r")
	x := s.see("5 places with “Speed”")
	if !strings.Contains(x, "4 = const Speed = 10") {
		t.Error(x)
	}
	s.keys("/outline board.go\r")
	s.see("function Next")
	s.keys("/patch fix.patch\r")
	s.question("Make this change?")
	s.keys("y")
	s.see("Changed board.go")
	s.keys("!grep -c 11 board.go\r")
	s.see("exit code 0")
	s.keys("/nonsense\r")
	s.see("There is no command /nonsense")
	s.keys("\t")
	s.see("PLAN")
	s.keys("/quit\r")
	s.end()
}

func TestTrustIsGivenByAPerson(t *testing.T) {
	st := newStand(t, func(n int, last string, w *writer) {
		if strings.HasPrefix(last, "run") {
			w.call("run_command", a{"command": "echo tide-" + fmt.Sprint(n)})
		} else {
			w.say("Result: " + last)
		}
		w.end()
	})
	dir := project(t, map[string]string{"greenbar.json": `{"rights":[{"tool":"run","match":"echo *","say":"always"},{"tool":"edit","match":"**","say":"always"}]}`})
	s := start(t, 120, 36, dir, st.env(t))
	s.see("greenbar.json is not trusted")
	s.keys("run\r")
	x := s.question("Run this command?")
	if !strings.Contains(x, "not trusted yet") {
		t.Error(x)
	}
	s.keys("n")
	s.see("Result")
	s.keys("/trust\r")
	s.question("Trust these rules?")
	s.keys("y")
	s.see("now hold")
	s.keys("run again\r")
	s.see("tide-3")
	// a change of the file ends the trust
	if err := os.WriteFile(filepath.Join(dir, "greenbar.json"), []byte(`{"rights":[{"tool":"run","match":"*","say":"always"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s.keys("run more\r")
	s.question("Run this command?")
	s.keys("n")
	s.gone("Run this command?")
	s.keys("\x04")
	s.end()
}

func TestAFileChangedWhileTheQuestionWasOpen(t *testing.T) {
	st := newStand(t, func(n int, last string, w *writer) {
		if n == 1 {
			w.call("edit_file", a{"path": "board.go", "old": "10", "new": "12"})
		} else {
			w.say(last)
		}
		w.end()
	})
	dir := project(t, map[string]string{"board.go": board})
	s := start(t, 100, 30, dir, st.env(t))
	s.see("Ask something")
	s.keys("go\r")
	s.question("Make this change?")
	mine := strings.Replace(board, "turns a minute", "turns an hour", 1)
	if err := os.WriteFile(filepath.Join(dir, "board.go"), []byte(mine), 0o644); err != nil {
		t.Fatal(err)
	}
	s.keys("y")
	s.see("changed by somebody else")
	if file(t, dir, "board.go") != mine {
		t.Error("the work of somebody else was lost")
	}
	s.keys("\x04")
	s.end()
}

func TestTheTalkGoesOnLater(t *testing.T) {
	st := newStand(t, func(n int, last string, w *writer) { w.say(fmt.Sprintf("Answer %d.", n)); w.end() })
	dir, env := project(t, map[string]string{"board.go": board}), st.env(t)
	s := start(t, 100, 30, dir, env)
	s.see("Ask something")
	s.keys("remember the pier\r")
	s.see("Answer 1.")
	two := start(t, 100, 30, dir, env, "-c")
	two.see("open in another window")
	s.keys("\x04")
	s.end()
	s = start(t, 100, 30, dir, env, "-c")
	s.see("remember the pier")
	s.keys("\x1b[A") // the history
	s.see("› remember the pier")
	s.keys("\x15next\r")
	s.see("Answer 2.")
	if n := len(st.asked[1]["messages"].([]any)); n != 4 {
		t.Errorf("%d messages", n)
	}
	s.keys("/new\r")
	s.see("Ask something")
	s.keys("/compact\r")
	s.see("nothing to make shorter")
	s.keys("/sessions\r")
	s.see("1  ")
	s.keys("/resume 1\r")
	s.see("Answer 2.")
	s.keys("/compact\r")
	s.see("Σ Summary, by stand-in")
	s.keys("\x04")
	s.end()
}

func TestPlainLines(t *testing.T) {
	st := newStand(t, func(n int, last string, w *writer) {
		if n == 1 {
			w.say("I ")
			w.say("write.\n")
			w.call("write_file", a{"path": "x.txt", "content": "潮\n"})
		} else {
			w.say("Done \x1b[31mred")
		}
		w.end()
	})
	dir := project(t, map[string]string{"board.go": board})
	s := start(t, 200, 40, dir, st.env(t), "--plain")
	s.see("Type a question")
	s.keys("go\n")
	s.see("Type yes, always, no")
	s.keys("yes\n")
	x := s.see("Done ␛[31mred")
	if !strings.Contains(x, "Model:") || !strings.Contains(x, "+潮") || strings.Contains(x, "\x1b") || file(t, dir, "x.txt") != "潮\n" {
		t.Error(x)
	}
	s.keys("/quit\n")
	s.end()
	if n := strings.Count(string(s.vt.raw), "\x1b"); n != 0 {
		t.Errorf("%d escape sequences in plain mode", n)
	}
}

func script(t *testing.T, dir string, env []string, in string, args ...string) (string, string, int) {
	t.Helper()
	c := exec.Command(binary, args...)
	c.Dir, c.Env = dir, append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}, env...)
	c.Stdin = strings.NewReader(in)
	var o, e strings.Builder
	c.Stdout, c.Stderr = &o, &e
	_ = c.Run()
	return o.String(), e.String(), c.ProcessState.ExitCode()
}

func TestOnceForScripts(t *testing.T) {
	st := newStand(t, func(n int, last string, w *writer) {
		if strings.HasPrefix(last, "do") {
			w.call("write_file", a{"path": "x.txt", "content": "x"})
			w.call("run_command", a{"command": "echo hi"})
			w.call("write_file", a{"path": "../out.txt", "content": "x"})
			w.call("write_file", a{"path": "greenbar.json", "content": "{}"})
		} else {
			w.say("Finished.")
		}
		w.end()
	})
	dir := project(t, map[string]string{"board.go": board})
	env := st.env(t)
	var r Result
	o, _, code := script(t, dir, env, "", "ask", "--json", "do it")
	if err := json.Unmarshal([]byte(o), &r); err != nil || code != 0 || len(r.Refused) != 3 || len(r.Changed) != 0 || r.Answer != "Finished." || file(t, dir, "x.txt") != "(none)" {
		t.Errorf("%v %d %+v", err, code, r)
	}
	o, _, _ = script(t, dir, env, "do it from the input", "ask", "--json", "--edits", "--commands")
	r = Result{}
	_ = json.Unmarshal([]byte(o), &r)
	if len(r.Refused) != 1 || len(r.Changed) != 1 || r.Changed[0].Path != "x.txt" || len(r.Commands) != 1 || file(t, dir, "x.txt") != "x" || file(t, dir, "../out.txt") != "(none)" || file(t, dir, "greenbar.json") != "(none)" {
		t.Errorf("%+v", r)
	}
	r = Result{}
	o, _, _ = script(t, dir, env, "", "ask", "--json", "--mode", "plan", "--edits", "do it")
	if _ = json.Unmarshal([]byte(o), &r); len(r.Changed) != 0 || len(r.Refused) != 4 {
		t.Errorf("plan: %+v", r)
	}
	if o, _, code := script(t, dir, env, "", "undo"); code != 0 || !strings.Contains(o, "Took back the change of x.txt") || file(t, dir, "x.txt") != "(none)" {
		t.Error(o, code)
	}
	st.Close()
	if o, _, code := script(t, dir, env, "", "ask", "--json", "do it"); code != 1 || !strings.Contains(o, "could not be reached") {
		t.Error(o, code)
	}
	none := []string{"GREENBAR_HOME=" + t.TempDir()}
	if _, e, code := script(t, dir, none, "", "ask", "hello"); code != 1 || !strings.Contains(e, "no language model") {
		t.Error(e, code)
	}
	if o, _, code := script(t, dir, none, "", "find", "SPEED"); code != 0 || strings.Count(o, "\n") != 3 {
		t.Error(o, code)
	}
	if _, _, code := script(t, dir, none, "", "find", "nothing like this"); code != 1 {
		t.Error(code)
	}
	if o, _, code := script(t, dir, none, "", "init"); code != 0 || file(t, dir, "GREENBAR.md") == "(none)" {
		t.Error(o)
	}
	if _, _, code := script(t, dir, none, "", "trust"); code != 1 {
		t.Error("a script could trust a file")
	}
	if o, _, _ := script(t, dir, none, "", "rights", "rm -r x"); !strings.HasPrefix(o, "rm -r x: never") {
		t.Error(o)
	}
	if _, e, code := script(t, dir, none, "--- a/n\n+++ b/n\n", "apply", "-"); code != 1 || e == "" {
		t.Error(e, code)
	}
	if _, _, code := script(t, dir, none, "", "frobnicate"); code != 2 {
		t.Error(code)
	}
	if o, _, _ := script(t, dir, none, "/find Speed\n/nope\n", "--plain"); !strings.Contains(o, "3 lines with") || !strings.Contains(o, "Problem:") {
		t.Error(o)
	}
	_ = chat.Remark
}
