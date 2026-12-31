package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/imranbru99/opencode-alternative-source-code/internal/link"
	"github.com/imranbru99/opencode-alternative-source-code/internal/plain"
	"github.com/imranbru99/opencode-alternative-source-code/internal/platform"
	"github.com/imranbru99/opencode-alternative-source-code/internal/veil"
)

// seen is the condition for talks t that a person can read. A private talk belongs to one person; not even the owner sees that it exists.
const seen = "(t.seen='team' OR t.user_id=?)"

func (s *service) talk(c *ctx) (Row, error) {
	t, err := s.a.DB.One("SELECT t.*, u.name AS person FROM talks t JOIN users u ON u.id=t.user_id WHERE t.id=? AND t.workspace_id=? AND "+seen, c.ID("id"), c.WSID(), c.UID())
	if err == nil && t == nil {
		err = platform.ErrNotFound
	}
	return t, err
}

// mine finds a talk only for the person who shared it.
func (s *service) mine(c *ctx) (Row, error) {
	t, err := s.talk(c)
	if err == nil && t.I("user_id") != c.UID() {
		err = platform.ErrForbidden
	}
	return t, err
}

var entryKinds = []string{"you", "model", "tool", "shell", "summary"}
var states = []string{"", "done", "refused", "failed", "stopped"}

func (s *service) entries(id int64) ([]Row, error) {
	return s.a.DB.All("SELECT * FROM entries WHERE talk_id=? ORDER BY n", id)
}

func fence(b *strings.Builder, kind, t string) {
	f := "```"
	for strings.Contains(t, f) {
		f += "`"
	}
	b.WriteString(f + kind + "\n" + strings.TrimRight(t, "\n") + "\n" + f + "\n\n")
}

func markdown(t Row, es []Row) string {
	var b strings.Builder
	b.WriteString("# " + t.S("title") + "\n\n")
	b.WriteString("Shared on " + time.Unix(t.I("created_at"), 0).UTC().Format("2 January 2006") + " from Greenbar.\n\n")
	for _, e := range es {
		switch e.S("kind") {
		case "you":
			b.WriteString("## Question\n\n" + e.S("text") + "\n\n")
		case "model":
			b.WriteString("### Answer\n\n" + e.S("text") + "\n\n")
		case "summary":
			b.WriteString("### Summary of what came before\n\n" + e.S("text") + "\n\n")
		default:
			fence(&b, "text", e.S("state")+": "+e.S("title"))
			if x := e.S("text"); x != "" {
				fence(&b, "text", x)
			}
			if d := e.S("detail"); strings.HasPrefix(d, "--- ") {
				fence(&b, "diff", d)
			} else if d != "" {
				fence(&b, "text", d)
			}
		}
	}
	return b.String()
}

type found struct {
	ID                                int64
	Title, Person, Before, Hit, After string
}

// search looks through what the person can read. Positions are those of the original text, also where a small letter is longer than its large one.
func (s *service) search(c *ctx, q string) ([]found, bool, error) {
	ts, err := s.a.DB.All("SELECT t.id,t.title,u.name AS person FROM talks t JOIN users u ON u.id=t.user_id WHERE t.workspace_id=? AND "+seen+" ORDER BY t.id DESC LIMIT 2000", c.WSID(), c.UID())
	if err != nil {
		return nil, false, err
	}
	out := []found{}
	for _, t := range ts {
		es, err := s.a.DB.All("SELECT title,text,detail FROM entries WHERE talk_id=? ORDER BY n", t.I("id"))
		if err != nil {
			return nil, false, err
		}
		texts := []string{t.S("title")}
		for _, e := range es {
			texts = append(texts, e.S("title"), e.S("text"), e.S("detail"))
		}
		for _, x := range texts {
			a, b := plain.Find(x, q)
			if a < 0 {
				continue
			}
			f := found{ID: t.I("id"), Title: t.S("title"), Person: t.S("person"), Hit: x[a:b], After: plain.Cut(plain.Line(x[b:min(len(x), b+400)]), 90)}
			f.Before = plain.CutLeft(plain.Line(strings.ToValidUTF8(x[max(0, a-300):a], "")), 60)
			f.After = strings.ReplaceAll(f.After, "\uFFFD", "")
			out = append(out, f)
			break
		}
		if len(out) == 50 {
			return out, true, nil
		}
	}
	return out, len(ts) == 2000, nil
}

func (s *service) talkRoutes() {
	a := s.a
	s.device("POST /api/v1/device/share", "editor", func(c *ctx, d device) error {
		var in struct {
			Title   string
			Entries []link.Entry
			Seen    string `json:"seen_by"`
		}
		if err := read(c, mostQuestion, &in); err != nil {
			return err
		}
		if !a.Allow("share:"+c.User.S("id"), 30, time.Hour) {
			return tell(c, 429, "Thirty talks in an hour are the most.")
		}
		if in.Seen != "me" && in.Seen != "team" {
			return userErr("Say who can read it: me or team.")
		}
		if len(in.Entries) == 0 || len(in.Entries) > 5000 {
			return userErr("There is nothing to share, or it has more than 5,000 entries.")
		}
		hidden := 0
		clean := func(t string) string { // the program did this already; the server does not rely on it
			t, n := veil.Text(plain.Text(t))
			hidden += n
			return t
		}
		title := plain.Cut(plain.Line(clean(in.Title)), 120)
		if title == "" {
			title = "A talk without a title"
		}
		now := platform.Now()
		var id int64
		err := s.in(func(tx store) error {
			var err error
			if id, err = tx.Insert("talks", Row{"workspace_id": c.WSID(), "user_id": c.UID(), "title": title, "device": d.name, "seen": in.Seen, "created_at": now}); err != nil {
				return err
			}
			for i, e := range in.Entries {
				if !slices.Contains(entryKinds, e.Kind) || !slices.Contains(states, e.State) {
					return userErr("The talk has an entry this server does not know. One of the two programs is older than the other.")
				}
				if e.At < 0 || e.At > now+86400 {
					e.At = now
				}
				if _, err := tx.Insert("entries", Row{"talk_id": id, "n": i + 1, "kind": e.Kind, "at": e.At, "title": plain.Line(clean(e.Title)), "text": clean(e.Text), "detail": clean(e.Detail), "state": e.State}); err != nil {
					return err
				}
			}
			return tx.Run("UPDATE talks SET hidden=? WHERE id=?", hidden, id)
		})
		if err != nil {
			return err
		}
		c.Audit("talk.share", "number "+fmt.Sprint(id)) // the title of a private talk is private as well
		return c.JSON(201, Row{"url": fmt.Sprintf("%s/app/talks/%d", a.Cfg.BaseURL, id), "id": id})
	})
	a.Member("GET /app/talks", "viewer", func(c *ctx) error {
		d := Row{"Title": "Shared talks", "Q": c.F("q")}
		if q := c.F("q"); q != "" {
			if len(q) > 200 {
				return userErr("Search for something shorter.")
			}
			fs, more, err := s.search(c, q)
			if err != nil {
				return err
			}
			d["Found"], d["More"] = fs, more
			return c.Render("talks", d)
		}
		rs, err := a.DB.All("SELECT t.id,t.title,t.seen,t.user_id,t.created_at,u.name AS person,(SELECT COUNT(*) FROM remarks r WHERE r.talk_id=t.id) AS remarks,(SELECT COUNT(*) FROM entries e WHERE e.talk_id=t.id AND e.kind='tool' AND e.state='done' AND e.detail LIKE '--- %') AS edits,(SELECT COUNT(*) FROM links l WHERE l.talk_id=t.id AND l.expires_at>?) AS links FROM talks t JOIN users u ON u.id=t.user_id WHERE t.workspace_id=? AND "+seen+" ORDER BY t.id DESC LIMIT 300", platform.Now(), c.WSID(), c.UID())
		if err != nil {
			return err
		}
		d["Rows"] = rs
		return c.Render("talks", d)
	})
	a.Member("GET /app/talks/{id}", "viewer", func(c *ctx) error {
		t, err := s.talk(c)
		if err != nil {
			return err
		}
		es, err := s.entries(t.I("id"))
		if err != nil {
			return err
		}
		ns, err := a.DB.All("SELECT r.*, u.name AS person FROM remarks r JOIN users u ON u.id=r.user_id WHERE r.talk_id=? ORDER BY r.id", t.I("id"))
		if err != nil {
			return err
		}
		d := Row{"Title": t.S("title"), "T": t, "Entries": show(es, ns), "Mine": t.I("user_id") == c.UID(), "Policy": s.policy(c.WSID())}
		if t.I("user_id") == c.UID() {
			ls, err := a.DB.All("SELECT * FROM links WHERE talk_id=? AND expires_at>? ORDER BY id", t.I("id"), platform.Now())
			if err != nil {
				return err
			}
			for _, l := range ls {
				l["url"] = a.Cfg.BaseURL + "/s/" + a.Open(l.S("sealed"))
			}
			d["Links"] = ls
			days := []int64{}
			for _, n := range []int64{1, 7, 30} {
				if n <= s.policy(c.WSID()).Days {
					days = append(days, n)
				}
			}
			d["Days"] = days
		}
		return c.Render("talk", d)
	})
	a.Member("GET /app/talks/{id}/export.md", "viewer", func(c *ctx) error {
		t, err := s.talk(c)
		if err != nil {
			return err
		}
		es, err := s.entries(t.I("id"))
		if err != nil {
			return err
		}
		c.W.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		c.W.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="talk-%d.md"`, t.I("id")))
		_, err = c.W.Write([]byte(markdown(t, es)))
		return err
	})
	a.Member("POST /app/talks/{id}/remark", "editor", func(c *ctx) error {
		t, err := s.talk(c)
		if err != nil {
			return err
		}
		x := c.F("text")
		if x == "" || len([]rune(x)) > 4000 {
			return userErr("Write a comment with at most 4,000 characters.")
		}
		n := Row{"n": c.F("n")}.I("n")
		if a.DB.Int("SELECT COUNT(*) FROM entries WHERE talk_id=? AND n=?", t.I("id"), n) == 0 {
			return platform.ErrNotFound
		}
		if _, err := a.DB.Insert("remarks", Row{"talk_id": t.I("id"), "n": n, "user_id": c.UID(), "text": x, "created_at": platform.Now()}); err != nil {
			return err
		}
		here := fmt.Sprintf("/app/talks/%d#e%d", t.I("id"), n)
		if t.I("user_id") != c.UID() {
			a.Notify(t.I("user_id"), c.User.S("name")+" wrote about “"+t.S("title")+"”", here)
		}
		return c.Go(here, "")
	})
	a.Member("POST /app/talks/{id}/remark/{r}/delete", "editor", func(c *ctx) error {
		t, err := s.talk(c)
		if err != nil {
			return err
		}
		n, err := a.DB.Changed("DELETE FROM remarks WHERE id=? AND talk_id=? AND (user_id=? OR ?)", c.ID("r"), t.I("id"), c.UID(), c.Can("manager"))
		if err == nil && n == 0 {
			err = platform.ErrNotFound
		}
		if err != nil {
			return err
		}
		return c.Go(fmt.Sprintf("/app/talks/%d", t.I("id")), "The comment is gone.")
	})
	a.Member("POST /app/talks/{id}/seen", "editor", func(c *ctx) error {
		t, err := s.mine(c)
		if err != nil {
			return err
		}
		to := c.F("seen")
		if to != "me" && to != "team" {
			return platform.ErrNotFound
		}
		if _, err := a.DB.Run("UPDATE talks SET seen=? WHERE id=?", to, t.I("id")); err != nil {
			return err
		}
		return c.Go(fmt.Sprintf("/app/talks/%d", t.I("id")), map[string]string{"me": "Only you can read it now. Links you have given out go on until they end.", "team": "Everybody in the workspace can read it now."}[to])
	})
	a.Member("POST /app/talks/{id}/link", "editor", func(c *ctx) error {
		t, err := s.mine(c)
		if err != nil {
			return err
		}
		p := s.policy(c.WSID())
		if !p.Links {
			return userErr("Links for people outside are switched off in this workspace.")
		}
		days := Row{"n": c.F("days")}.I("n")
		if days < 1 || days > p.Days {
			return userErr(fmt.Sprintf("A link can be open for 1 to %d days.", p.Days))
		}
		if a.DB.Int("SELECT COUNT(*) FROM links WHERE talk_id=?", t.I("id")) >= 20 {
			return userErr("This talk has 20 links already.")
		}
		k := platform.Token(20)
		if _, err := a.DB.Insert("links", Row{"talk_id": t.I("id"), "token": platform.Hash(k), "sealed": a.Seal(k), "expires_at": platform.Now() + days*86400, "created_at": platform.Now()}); err != nil {
			return err
		}
		c.Audit("talk.link", fmt.Sprintf("number %d, %d days", t.I("id"), days))
		return c.Go(fmt.Sprintf("/app/talks/%d#links", t.I("id")), "The link is ready. Whoever has it can read this talk until it ends.")
	})
	a.Member("POST /app/talks/{id}/unlink", "editor", func(c *ctx) error {
		t, err := s.talk(c) // a manager can end the links of a talk the team can see
		if err != nil {
			return err
		}
		if t.I("user_id") != c.UID() && !c.Can("manager") {
			return platform.ErrForbidden
		}
		if _, err := a.DB.Run("DELETE FROM links WHERE talk_id=?", t.I("id")); err != nil {
			return err
		}
		c.Audit("talk.unlink", fmt.Sprintf("number %d", t.I("id")))
		return c.Go(fmt.Sprintf("/app/talks/%d", t.I("id")), "All links to this talk have ended.")
	})
	a.Member("POST /app/talks/{id}/delete", "editor", func(c *ctx) error {
		t, err := s.talk(c)
		if err != nil {
			return err
		}
		if t.I("user_id") != c.UID() && !c.Can("manager") {
			return platform.ErrForbidden
		}
		if _, err := a.DB.Run("DELETE FROM talks WHERE id=?", t.I("id")); err != nil {
			return err
		}
		c.Audit("talk.delete", fmt.Sprintf("number %d", t.I("id")))
		return c.Go("/app/talks", "Deleted, with its comments and links.")
	})
	a.Public("GET /s/{token}", func(c *ctx) error {
		h := c.W.Header()
		h.Set("X-Robots-Tag", "noindex, nofollow")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		if !a.Allow("link:"+c.IP(), 120, time.Minute) {
			return userErr("Too many requests. Wait a minute.")
		}
		t, err := a.DB.One("SELECT t.*, l.expires_at FROM links l JOIN talks t ON t.id=l.talk_id JOIN workspaces w ON w.id=t.workspace_id AND w.status='active' JOIN members m ON m.workspace_id=t.workspace_id AND m.user_id=t.user_id WHERE l.token=? AND l.expires_at>?", platform.Hash(c.R.PathValue("token")), platform.Now())
		if err != nil {
			return err
		}
		if t == nil || !s.policy(t.I("workspace_id")).Links {
			return platform.ErrNotFound
		}
		es, err := s.entries(t.I("id"))
		if err != nil {
			return err
		}
		return c.Render("open_talk", Row{"Title": t.S("title"), "T": t, "Entries": show(es, nil)})
	})
	// Programs with a key see what the whole team sees, never what is private to the person who made the key.
	a.API("GET /api/v1/talks", "viewer", func(c *ctx) error {
		rs, err := a.DB.All("SELECT t.id,t.title,t.created_at,u.name AS person FROM talks t JOIN users u ON u.id=t.user_id WHERE t.workspace_id=? AND t.seen='team' ORDER BY t.id DESC LIMIT 200", c.WSID())
		if err != nil {
			return err
		}
		return c.JSON(200, Row{"talks": rs})
	})
	a.API("GET /api/v1/talks/{id}", "viewer", func(c *ctx) error {
		t, err := a.DB.One("SELECT t.id,t.title,t.created_at,u.name AS person FROM talks t JOIN users u ON u.id=t.user_id WHERE t.id=? AND t.workspace_id=? AND t.seen='team'", c.ID("id"), c.WSID())
		if err != nil {
			return err
		}
		if t == nil {
			return platform.ErrNotFound
		}
		es, err := a.DB.All("SELECT n,kind,at,title,text,detail,state FROM entries WHERE talk_id=? ORDER BY n", t.I("id"))
		if err != nil {
			return err
		}
		t["entries"] = es
		return c.JSON(200, t)
	})
}
