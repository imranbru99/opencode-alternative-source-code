//go:build linux

package tui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/imranbru99/opencode-alternative-source-code/internal/home"
)

const due = `package letters

import "time"

// SendDay is the day a reminder goes out: two weeks after the book was due.
func SendDay(due time.Time) time.Time {
	return due.AddDate(0, 0, 14)
}

// Fee is what a late book costs, in cents.
func Fee(days int) int {
	return days * 10
}
`

// TestPictures draws the real screen for the documentation: GREENBAR_PICTURES=folder go test -run Pictures ./internal/tui
func TestPictures(t *testing.T) {
	out := os.Getenv("GREENBAR_PICTURES")
	if out == "" {
		t.Skip("GREENBAR_PICTURES is not set")
	}
	st := newStand(t, func(n int, last string, w *writer) {
		switch n {
		case 1:
			w.call("where_used", a{"name": "SendDay"})
			w.call("read_file", a{"path": "letters/due.go"})
		case 2:
			w.say("`SendDay` adds 14 days and never looks at the weekday. It is called in one place, **letters/run.go**, so the change stays small.")
			w.call("edit_file", a{"path": "letters/due.go", "old": "	return due.AddDate(0, 0, 14)\n}", "new": "	d := due.AddDate(0, 0, 14)\n	for closed(d) {\n		d = d.AddDate(0, 0, 1)\n	}\n	return d\n}\n\n// closed reports whether the library is shut on a day.\nfunc closed(d time.Time) bool {\n	return d.Weekday() == time.Sunday || d.Weekday() == time.Monday\n}"})
		case 3:
			w.say("Now the tests, together with a build.")
			w.call("run_command", a{"command": "go vet ./letters && go test ./letters"})
		default:
			w.say("Reminders now move to Tuesday when they would fall on a Sunday or a Monday.\n\n- `closed` is new, in letters/due.go\n- **public holidays are not covered**: the project has no list of them")
		}
		w.end()
	})
	files := map[string]string{
		"go.mod": "module lending\n\ngo 1.24\n", "letters/due.go": due,
		"letters/run.go":      "package letters\n\nimport \"time\"\n\n// Due lists the reminders for a day.\nfunc Due(all []time.Time, today time.Time) (n int) {\n	for _, d := range all {\n		if SendDay(d).Equal(today) {\n			n++\n		}\n	}\n	return n\n}\n",
		"loans/reader.go":     "package loans\n\n// Reader borrows books.\ntype Reader struct{ Fees, Late int }\n\n// MayBorrow says no above 20 dollars or 60 days.\nfunc (r Reader) MayBorrow() bool { return r.Fees <= 2000 && r.Late <= 60 }\n",
		"letters/due_test.go": "package letters\n\nimport \"testing\"\n\nfunc TestFee(t *testing.T) {\n	if Fee(3) != 30 {\n		t.Fail()\n	}\n}\n",
		"docs/rules.md":       "# Rules\n", "README.md": "# Lending\n", "GREENBAR.md": "The library is closed on Sunday and Monday. Run the tests with go test ./...\n",
		"greenbar.json": `{"rights":[{"tool":"edit","match":"docs/**","say":"always"},{"tool":"run","match":"go vet *","say":"always"},{"tool":"run","match":"git push *","say":"never"}]}`,
	}
	dir := filepath.Join(filepath.Dir(project(t, files)), "lending")
	if err := os.Rename(filepath.Join(filepath.Dir(dir), "tides"), dir); err != nil {
		t.Fatal(err)
	}
	// a server of a team that only knows its settings
	team := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"team": "City library", "person": "Elena", "rules": []any{map[string]string{"tool": "run", "match": "psql *", "say": "never", "note": "This reaches the real loans"}}, "recipes": []any{map[string]any{"kind": "command", "name": "review", "version": 2, "about": "Looks through what changed since main", "text": "x", "tools": []string{"read"}}}, "models": []any{}, "spent": 6340000, "ceiling": 40000000})
	}))
	defer team.Close()
	env := append(st.env(t), "GREENBAR_MODEL=thorough", "GOCACHE="+t.TempDir(), "GOFLAGS=-mod=mod")
	h := home.Home{Dir: env[0][len("GREENBAR_HOME="):]}
	if err := h.Save("server.json", home.Server{URL: team.URL, Key: "gb_test", Team: "City library"}); err != nil {
		t.Fatal(err)
	}
	picture := func(s *session, name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(out, name+".svg"), []byte(s.vt.svg()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := start(t, 124, 38, dir, env)
	s.see("City library")
	s.keys("A reminder went out on a Sunday, when nobody is at the desk. Move it to the next open day.\r")
	s.question("Make this change?")
	picture(s, "terminal-edit")
	s.keys("y")
	s.question("Run this command?")
	picture(s, "terminal-command")
	s.keys("y")
	s.see("public holidays")
	s.gone("Esc stops")
	s.keys("/where SendDay\r")
	s.see("places with “SendDay”")
	picture(s, "terminal-done")
	s.keys("/")
	s.see("Enter takes")
	picture(s, "terminal-words")
	s.keys("\x1b\x7f\x04")
	s.end()
	s = start(t, 124, 34, dir, []string{"GREENBAR_HOME=" + t.TempDir()})
	s.see("No language model")
	s.keys("/theme paper\r")
	time.Sleep(400 * time.Millisecond)
	s.keys("/outline letters/due.go\r")
	s.see("function Fee")
	s.keys("/find days\r")
	s.see("lines with")
	picture(s, "terminal-paper")
	s.keys("\x04")
	s.end()
	s = start(t, 48, 30, dir, env, "-c")
	s.see("SendDay")
	picture(s, "terminal-narrow")
	s.keys("\x04")
	s.end()
}
