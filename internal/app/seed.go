package app

import (
	"fmt"
	"time"

	"github.com/imranbru99/opencode-alternative-source-code/internal/change"
	"github.com/imranbru99/opencode-alternative-source-code/internal/platform"
)

const (
	dueOld = `package letters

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
	dueNew = `package letters

import "time"

// SendDay is the day a reminder goes out: two weeks after the book was due,
// or the next day on which somebody is at the desk.
func SendDay(due time.Time) time.Time {
	d := due.AddDate(0, 0, 14)
	for closed(d) {
		d = d.AddDate(0, 0, 1)
	}
	return d
}

// closed reports whether the library is shut on a day.
func closed(d time.Time) bool {
	return d.Weekday() == time.Sunday || d.Weekday() == time.Monday
}

// Fee is what a late book costs, in cents.
func Fee(days int) int {
	return days * 10
}
`
	testNew = `package letters

import (
	"testing"
	"time"
)

func TestSendDay(t *testing.T) {
	sat := time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC)
	for days, want := range map[int]string{0: "Saturday", 1: "Tuesday", 2: "Tuesday", 3: "Tuesday"} {
		if got := SendDay(sat.AddDate(0, 0, days)).Weekday().String(); got != want {
			t.Errorf("due %d days after Saturday: %s, want %s", days, got, want)
		}
	}
}
`
)

type sample struct{ kind, title, text, detail, state string }

// Seed fills the demo workspace. Everything in it is invented.
func Seed(a *platform.App, ws, owner int64) error {
	now := time.Now()
	ago := func(d time.Duration) int64 { return now.Add(-d).Unix() }
	who := func(n string) int64 { return a.DB.Int("SELECT id FROM users WHERE email=?", n+"@demo.test") }
	olivia, mahin, elena, victor := owner, who("manager"), who("editor"), who("viewer")
	var bad error
	put := func(table string, r Row) int64 {
		if bad != nil {
			return 0
		}
		id, err := a.DB.Insert(table, r)
		if err != nil {
			bad = fmt.Errorf("demo data for %s: %w", table, err)
		}
		return id
	}
	rec := func(table string, by int64, d time.Duration, r Row) int64 {
		r["workspace_id"], r["created_by"], r["created_at"], r["updated_at"] = ws, by, ago(d), ago(d)
		return put(table, r)
	}
	const day = 24 * time.Hour
	con := rec("connections", mahin, 40*day, Row{"title": "Rented models", "url": "https://models.example.com/v1", "secret": "", "state": "active"})
	own := rec("connections", mahin, 38*day, Row{"title": "Machine in the cellar", "url": "https://cellar.example.com/v1", "secret": "", "state": "active"})
	rec("models", mahin, 40*day, Row{"label": "thorough", "connection": con, "model": "large-coder", "about": "Changes over several files", "window": 200000, "max_out": 16000, "price_in": 300, "price_out": 1500, "state": "active"})
	rec("models", mahin, 40*day, Row{"label": "quick", "connection": con, "model": "small-coder", "about": "Questions and small edits", "window": 128000, "max_out": 8000, "price_in": 25, "price_out": 125, "state": "active"})
	rec("models", mahin, 38*day, Row{"label": "cellar", "connection": own, "model": "open-coder-30b", "about": "For code that must not leave the house", "window": 32000, "max_out": 4000, "price_in": 0, "price_out": 0, "state": "active"})
	for i, r := range [][4]string{
		{"git push *", "run", "ask", "Others see it at once"},
		{"rm -rf *", "run", "never", "Delete by hand if it has to be"},
		{"**/.env", "read", "never", "Secrets do not go to a model"},
		{"deploy/**", "edit", "ask", "Two people look at a change here"},
		{"migrations/*.sql", "edit", "never", "Written by hand, they cannot be taken back"},
		{"psql *", "run", "never", "This reaches the real loans"},
	} {
		rec("rules", mahin, time.Duration(39-i)*day, Row{"pattern": r[0], "tool": r[1], "say": r[2], "note": r[3]})
	}

	recipe := func(kind, name string, by int64, d time.Duration, live int64) int64 {
		return put("recipes", Row{"workspace_id": ws, "user_id": by, "kind": kind, "name": name, "live": live, "created_at": ago(d)})
	}
	version := func(id, n, by, dec int64, d time.Duration, status, about, tools, say, text string) {
		r := Row{"recipe_id": id, "n": n, "user_id": by, "about": about, "tools": tools, "text": text, "status": status, "say": say, "created_at": ago(d)}
		if dec > 0 {
			r["decided_by"], r["decided_at"] = dec, ago(d-3*time.Hour)
		}
		put("versions", r)
	}
	rv := recipe("command", "review", elena, 30*day, 2)
	version(rv, 1, elena, mahin, 30*day, "approved", "Looks through what changed since main", "read run", "", "Look at the output of git diff main and tell me what could go wrong. Do not change anything.")
	version(rv, 2, elena, mahin, 12*day, "approved", "Looks through what changed since main", "read run", "Good that it asks for the line.", "Look at the output of git diff main.\n\nGo through the removed lines first. Then name what could go wrong, the worst first, with file and line. Say what a test would have to look like that fails today. Do not change anything, and do not praise.\n\nThis part matters most to me: $INPUT")
	version(rv, 3, elena, 0, 5*time.Hour, "waiting", "Looks through what changed since main", "read run", "", "Look at the output of git diff main.\n\nGo through the removed lines first. Then name what could go wrong, the worst first, with file and line. At most five things. Say what a test would have to look like that fails today. Do not change anything, and do not praise.\n\nIf letters to readers are touched, check the wording against docs/letters.md.\n\nThis part matters most to me: $INPUT")
	ts := recipe("command", "failing-test", mahin, 26*day, 1)
	version(ts, 1, mahin, olivia, 26*day, "approved", "Writes a test that shows a mistake, and nothing else", "read edit run", "", "Write one test that fails because of this mistake: $INPUT\n\nPut it next to the tests that exist and use their style. Run it and show that it fails for the right reason. Do not repair anything yet.")
	lb := recipe("agent", "librarian", olivia, 20*day, 1)
	version(lb, 1, olivia, mahin, 20*day, "approved", "Knows the words of the loan desk, only reads", "read", "", "You explain this project to somebody who works at the loan desk and does not write programs.\n\nUse the words of the desk: reader, loan, reminder, reservation. Name the file a statement comes from. If the code does something different from docs/rules.md, say so plainly.")
	nt := recipe("command", "release-notes", elena, 2*day, 0)
	version(nt, 1, elena, 0, 2*day, "draft", "Collects what readers will notice", "read run", "", "Read git log since the last tag and list only what a reader or the loan desk will notice. One sentence for each.")

	talk := func(by int64, d time.Duration, title, device, seen string, hidden int, es []sample) int64 {
		id := put("talks", Row{"workspace_id": ws, "user_id": by, "title": title, "device": device, "seen": seen, "hidden": hidden, "created_at": ago(d)})
		for i, e := range es {
			put("entries", Row{"talk_id": id, "n": i + 1, "kind": e.kind, "at": ago(d + time.Duration(len(es)-i)*time.Minute), "title": e.title, "text": e.text, "detail": e.detail, "state": e.state})
		}
		return id
	}
	talk(victor, 9*day, "What the fee would be for a year", "victor-laptop", "me", 0, []sample{
		{"you", "", "What would the fee be for a book that is a year late?", "", ""},
		{"model", "", "36.50 dollars. `Fee` in letters/due.go counts 10 cents for each day and has no upper limit.", "", ""},
	})
	talk(mahin, 6*day, "Where do we decide that a reader is blocked?", "mahin-desk", "team", 1, []sample{
		{"you", "", "Where do we decide that a reader is blocked?", "", ""},
		{"tool", "search “blocked” (7 lines)", "", "", "done"},
		{"tool", "read loans/reader.go", "", "", "done"},
		{"model", "", "In one place, `Reader.MayBorrow` in loans/reader.go. A reader is blocked when\n\n- the open fees are above 20 dollars, or\n- a book is more than 60 days late.\n\nThe page for the loan desk does its own check in desk/search.go, line 88. It only looks at the fees, so a reader with a very late book is shown as free there.", "", ""},
		{"you", "", "Then the desk should use MayBorrow as well. Leave it for now, I want to ask Olivia about the 60 days first.", "", ""},
	})
	id := talk(elena, 3*time.Hour, "Reminders go out on a Sunday", "elena-laptop", "team", 0, []sample{
		{"you", "", "A reader got a reminder dated on a Sunday, when nobody is at the desk. Letters should go out on the next open day. We are closed on Sunday and Monday.", "", ""},
		{"tool", "where is SendDay (3 places)", "", "", "done"},
		{"tool", "read letters/due.go", "", "", "done"},
		{"model", "", "`SendDay` adds 14 days and never looks at the weekday. It is called in one place, letters/run.go, so the change stays small. I write the test first.", "", ""},
		{"tool", "write letters/due_test.go", "", change.Unified("", "letters/due_test.go", "", testNew), "done"},
		{"tool", "run go test ./letters, exit code 1 after 1.4s", "", "--- FAIL: TestSendDay (0.00s)\n    due_test.go:12: due 1 days after Saturday: Sunday, want Tuesday\n    due_test.go:12: due 2 days after Saturday: Monday, want Tuesday\nFAIL\tlending/letters\t0.003s", "done"},
		{"model", "", "It fails for the right reason. Now the repair.", "", ""},
		{"tool", "edit letters/due.go", "", change.Unified("letters/due.go", "letters/due.go", dueOld, dueNew), "done"},
		{"tool", "run go test ./letters, exit code 0 after 1.2s", "", "ok  \tlending/letters\t0.002s", "done"},
		{"tool", "edit loans/calendar.go", "The developer said no. Reason: the calendar of the reading room is something else", "", "refused"},
		{"model", "", "Understood, I leave the calendar alone. Reminders now move to Tuesday when they would fall on a Sunday or a Monday. **Public holidays are not covered**: the project has no list of them.", "", ""},
	})
	put("remarks", Row{"talk_id": id, "n": 8, "user_id": mahin, "text": "Good. Can closed() live in loans/calendar.go later? The reservations need it too.", "created_at": ago(2 * time.Hour)})
	put("remarks", Row{"talk_id": id, "n": 11, "user_id": olivia, "text": "I bring the list of holidays to the meeting on Thursday.", "created_at": ago(80 * time.Minute)})

	for i, d := range []struct {
		by   int64
		name string
		seen time.Duration
	}{{mahin, "mahin-desk", 40 * time.Minute}, {elena, "elena-laptop", 6 * time.Minute}, {elena, "elena-home", 5 * day}, {olivia, "olivia-laptop", 27 * time.Hour}} {
		put("devices", Row{"workspace_id": ws, "user_id": d.by, "name": d.name, "key": platform.Hash(platform.Token(24)), "created_at": ago(time.Duration(39-i) * day), "seen_at": ago(d.seen)})
	}
	put("policies", Row{"workspace_id": ws, "ceiling": 2500, "public_links": 1, "most_days": 30})
	put("ceilings", Row{"workspace_id": ws, "user_id": elena, "amount": 4000})

	// questions of this month, also on its first day
	from := time.Date(now.UTC().Year(), now.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	span := now.Sub(from)
	n := 0
	for _, x := range []struct {
		by           int64
		model        string
		times        int
		in, out      int64
		cin, cout    int64
		device, step int64
	}{{elena, "thorough", 34, 41000, 1900, 300, 1500, 2, 1700}, {elena, "quick", 61, 14000, 600, 25, 125, 2, 310}, {mahin, "thorough", 12, 38000, 1400, 300, 1500, 1, 2300}, {mahin, "cellar", 25, 9000, 700, 0, 0, 1, 90}, {olivia, "quick", 9, 11000, 500, 25, 125, 4, 260}} {
		for i := range x.times {
			n++
			in, out := x.in+int64(i*37%23)*x.step, x.out+int64(i*29%17)*43
			at := from.Add(span * time.Duration(i+1) / time.Duration(x.times+1)).Unix()
			cost := price(in, x.cin) + price(out, x.cout)
			put("asks", Row{"workspace_id": ws, "user_id": x.by, "device_id": x.device, "rid": fmt.Sprintf("demo-question-%06d", n), "month": month(now), "model": x.model, "status": "done", "reserved": cost, "cost": cost, "tokens_in": in, "tokens_out": out, "created_at": at, "ended_at": at + 20})
		}
	}
	if bad == nil {
		a.Meter(ws, "requests", int64(n))
	}
	return bad
}
