package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/imranbru99/opencode-alternative-source-code/internal/change"
	"github.com/imranbru99/opencode-alternative-source-code/internal/platform"
)

var kinds = []string{"command", "agent"}

func goodName(s string) bool {
	if s == "" || len(s) > 30 || s[0] == '-' {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

type draft struct{ kind, name, about, text, tools, model string }

func (d *draft) check() error {
	if !slices.Contains(kinds, d.kind) {
		return userErr("Choose a command or an agent.")
	}
	d.name = strings.TrimPrefix(strings.TrimSpace(d.name), "/")
	if !goodName(d.name) {
		return userErr("The name may have small letters from a to z, digits and hyphens, at most 30.")
	}
	var err error
	if d.about, err = single(d.about, "The description", 120); err != nil {
		return err
	}
	d.text = strings.TrimSpace(strings.ReplaceAll(d.text, "\r\n", "\n"))
	if d.text == "" || len(d.text) > 20000 {
		return userErr("Write the instructions, with at most 20,000 characters.")
	}
	ts := []string{}
	for _, t := range []string{"read", "edit", "run"} {
		if slices.Contains(strings.Fields(d.tools), t) {
			ts = append(ts, t)
		}
	}
	d.tools = strings.Join(ts, " ")
	return nil
}

// write adds a version. Nothing changes on any computer until somebody has approved it.
func (s *service) write(c *ctx, id int64, d draft) (rid, n int64, err error) {
	if id > 0 {
		r, err := s.a.Record("recipes", c.WSID(), id)
		if err != nil {
			return 0, 0, err
		}
		d.kind, d.name = r.S("kind"), r.S("name")
	}
	if err := d.check(); err != nil {
		return 0, 0, err
	}
	err = s.in(func(tx store) error {
		if id == 0 {
			if tx.Int("SELECT COUNT(*) FROM recipes WHERE workspace_id=? AND kind=? AND name=?", c.WSID(), d.kind, d.name) > 0 {
				return userErr("There is " + map[string]string{"command": "a command", "agent": "an agent"}[d.kind] + " with this name already. Open it and write a new version.")
			}
			if tx.Int("SELECT COUNT(*) FROM recipes WHERE workspace_id=?", c.WSID()) >= 500 {
				return userErr("There is room for 500 commands and agents.")
			}
			var err error
			if id, err = tx.Insert("recipes", Row{"workspace_id": c.WSID(), "user_id": c.UID(), "kind": d.kind, "name": d.name, "created_at": platform.Now()}); err != nil {
				return err
			}
		}
		n = tx.Int("SELECT MAX(n) FROM versions WHERE recipe_id=?", id) + 1
		_, err := tx.Insert("versions", Row{"recipe_id": id, "n": n, "user_id": c.UID(), "about": d.about, "text": d.text, "tools": d.tools, "model": strings.TrimSpace(d.model), "created_at": platform.Now()})
		return err
	})
	if err == nil {
		c.Audit("command.write", fmt.Sprintf("%s, version %d", d.name, n))
	}
	return id, n, err
}

// deciders are the people who can approve a version somebody else wrote.
func (s *service) deciders(ws, author int64) []Row {
	rs, _ := s.a.DB.All("SELECT m.user_id FROM members m JOIN users u ON u.id=m.user_id AND u.status='active' WHERE m.workspace_id=? AND m.role IN ('manager','owner') AND m.user_id<>?", ws, author)
	return rs
}

// mayDecide lets nobody approve their own text, unless there is nobody else who could.
func (s *service) mayDecide(c *ctx, author int64) bool {
	return c.Can("manager") && (author != c.UID() || len(s.deciders(c.WSID(), author)) == 0)
}

func (s *service) recipeRoutes() {
	a := s.a
	list := func(c *ctx) ([]Row, error) {
		return a.DB.All(`SELECT r.*, u.name AS person, v.about, v.tools, v.n, v.status, l.about AS live_about, l.tools AS live_tools FROM recipes r JOIN users u ON u.id=r.user_id
 JOIN versions v ON v.recipe_id=r.id AND v.n=(SELECT MAX(n) FROM versions WHERE recipe_id=r.id) LEFT JOIN versions l ON l.recipe_id=r.id AND l.n=r.live WHERE r.workspace_id=? ORDER BY r.kind DESC, r.name`, c.WSID())
	}
	form := func(c *ctx, title string, r Row) error {
		ms, err := a.DB.All("SELECT label FROM models WHERE workspace_id=? AND state='active' ORDER BY id", c.WSID())
		if err != nil {
			return err
		}
		return c.Render("recipe_form", Row{"Title": title, "R": r, "Models": ms})
	}
	a.Member("GET /app/recipes", "viewer", func(c *ctx) error {
		rs, err := list(c)
		if err != nil {
			return err
		}
		return c.Render("recipes", Row{"Title": "Commands and agents", "Rows": rs})
	})
	a.Member("GET /app/recipes/write", "editor", func(c *ctx) error {
		return form(c, "Write a command or an agent", Row{"kind": "command", "tools": "read"})
	})
	a.Member("GET /app/recipes/{id}/write", "editor", func(c *ctx) error {
		r, err := a.Record("recipes", c.WSID(), c.ID("id"))
		if err != nil {
			return err
		}
		v, err := a.DB.One("SELECT about,text,tools,model FROM versions WHERE recipe_id=? ORDER BY n DESC LIMIT 1", r.I("id"))
		if err != nil {
			return err
		}
		for k, x := range v {
			r[k] = x
		}
		return form(c, "New version of "+r.S("name"), r)
	})
	save := func(c *ctx) error {
		d := draft{kind: c.F("kind"), name: c.F("name"), about: c.F("about"), text: c.F("text"), model: c.F("model")}
		d.tools = strings.Join(c.R.Form["tools"], " ")
		id, n, err := s.write(c, c.ID("id"), d)
		if err != nil {
			return err
		}
		return c.Go(fmt.Sprintf("/app/recipes/%d?v=%d", id, n), "Saved as a draft. It reaches the terminals after somebody has approved it.")
	}
	a.Member("POST /app/recipes/write", "editor", save)
	a.Member("POST /app/recipes/{id}/write", "editor", save)
	a.Member("GET /app/recipes/{id}", "viewer", func(c *ctx) error {
		r, err := a.Record("recipes", c.WSID(), c.ID("id"))
		if err != nil {
			return err
		}
		vs, err := a.DB.All("SELECT v.*, u.name AS person, d.name AS decider FROM versions v JOIN users u ON u.id=v.user_id LEFT JOIN users d ON d.id=v.decided_by WHERE v.recipe_id=? ORDER BY v.n DESC", r.I("id"))
		if err != nil || len(vs) == 0 {
			return err
		}
		at := vs[0]
		for _, v := range vs {
			if v.S("n") == c.F("v") {
				at = v
			}
		}
		data := Row{"Title": r.S("name"), "R": r, "V": at, "Versions": vs, "May": s.mayDecide(c, at.I("user_id")), "Mine": at.I("user_id") == c.UID()}
		if live := r.I("live"); live > 0 && live != at.I("n") {
			for _, v := range vs {
				if v.I("n") == live {
					data["Lines"] = lines(change.Diff(v.S("text")+"\n", at.S("text")+"\n", 3), 0, 0)
				}
			}
		}
		return c.Render("recipe", data)
	})
	a.Member("POST /app/recipes/{id}/v/{n}", "editor", func(c *ctx) error {
		r, err := a.Record("recipes", c.WSID(), c.ID("id"))
		if err != nil {
			return err
		}
		id, n := r.I("id"), c.ID("n")
		v, err := a.DB.One("SELECT * FROM versions WHERE recipe_id=? AND n=?", id, n)
		if err != nil {
			return err
		}
		if v == nil {
			return platform.ErrNotFound
		}
		here := fmt.Sprintf("/app/recipes/%d?v=%d", id, n)
		say := []rune(c.F("say"))
		if len(say) > 1000 {
			return userErr("The remark has room for 1,000 characters.")
		}
		from, to, done := "", "", ""
		switch c.F("do") {
		case "submit":
			if v.I("user_id") != c.UID() && !c.Can("manager") {
				return userErr("The person who wrote this version submits it.")
			}
			from, to, done = "draft", "waiting", "Submitted. A manager can approve it now."
		case "approve", "refuse":
			if !c.Can("manager") {
				return platform.ErrForbidden
			}
			if !s.mayDecide(c, v.I("user_id")) {
				return userErr("You wrote this version, so somebody else decides about it.")
			}
			from, to, done = "waiting", "approved", "Approved. The terminals get it the next time they ask for the settings."
			if c.F("do") == "refuse" {
				if len(say) == 0 {
					return userErr("Write what should be different.")
				}
				to, done = "refused", "Refused. The author sees your remark."
			}
		case "live":
			if !c.Can("manager") {
				return platform.ErrForbidden
			}
			if v.S("status") != "approved" {
				return userErr("Only an approved version can be used.")
			}
			if _, err := a.DB.Run("UPDATE recipes SET live=? WHERE id=?", n, id); err != nil {
				return err
			}
			c.Audit("command.live", fmt.Sprintf("%s, version %d", r.S("name"), n))
			return c.Go(here, fmt.Sprintf("Version %d is in use.", n))
		default:
			return platform.ErrNotFound
		}
		err = s.in(func(tx store) error {
			q, args := "UPDATE versions SET status=?, say=?", []any{to, string(say)}
			if to != "waiting" {
				q, args = q+", decided_by=?, decided_at=?", append(args, c.UID(), platform.Now())
			}
			k, err := tx.Changed(q+" WHERE id=? AND status=?", append(args, v.I("id"), from)...)
			if err != nil {
				return err
			}
			if k == 0 {
				return userErr("Somebody was faster. Look at the page again.")
			}
			if to == "approved" {
				return tx.Run("UPDATE recipes SET live=? WHERE id=?", n, id)
			}
			return nil
		})
		if err != nil {
			return err
		}
		c.Audit("command."+c.F("do"), fmt.Sprintf("%s, version %d", r.S("name"), n))
		if to == "waiting" {
			for _, d := range s.deciders(c.WSID(), v.I("user_id")) {
				a.Notify(d.I("user_id"), fmt.Sprintf("“%s” version %d waits for a decision", r.S("name"), n), here)
			}
		} else if v.I("user_id") != c.UID() {
			a.Notify(v.I("user_id"), fmt.Sprintf("“%s” version %d was %s", r.S("name"), n, to), here)
		}
		return c.Go(here, done)
	})
	a.Member("POST /app/recipes/{id}/off", "manager", func(c *ctx) error {
		r, err := a.Record("recipes", c.WSID(), c.ID("id"))
		if err != nil {
			return err
		}
		if _, err := a.DB.Run("UPDATE recipes SET live=0 WHERE id=?", r.I("id")); err != nil {
			return err
		}
		c.Audit("command.off", r.S("name"))
		return c.Go(fmt.Sprintf("/app/recipes/%d", r.I("id")), "The terminals no longer get it.")
	})
	a.Member("POST /app/recipes/{id}/delete", "manager", func(c *ctx) error {
		r, err := a.Record("recipes", c.WSID(), c.ID("id"))
		if err != nil {
			return err
		}
		if _, err := a.DB.Run("DELETE FROM recipes WHERE id=?", r.I("id")); err != nil {
			return err
		}
		c.Audit("command.delete", r.S("name"))
		return c.Go("/app/recipes", "Deleted with all versions.")
	})

	a.API("GET /api/v1/recipes", "viewer", func(c *ctx) error {
		rs, err := list(c)
		if err != nil {
			return err
		}
		out := []Row{}
		for _, r := range rs {
			out = append(out, Row{"id": r.I("id"), "kind": r.S("kind"), "name": r.S("name"), "about": r.S("about"), "newest": r.I("n"), "newest_status": r.S("status"), "in_use": r.I("live")})
		}
		return c.JSON(200, Row{"recipes": out})
	})
	a.API("POST /api/v1/recipes", "editor", func(c *ctx) error {
		var in struct {
			Kind, Name, About, Text, Model string
			Tools                          []string
		}
		if err := read(c, 100<<10, &in); err != nil {
			return err
		}
		var id int64
		if r, err := a.DB.One("SELECT id FROM recipes WHERE workspace_id=? AND kind=? AND name=?", c.WSID(), in.Kind, in.Name); err != nil {
			return err
		} else if r != nil {
			id = r.I("id")
		}
		id, n, err := s.write(c, id, draft{in.Kind, in.Name, in.About, in.Text, strings.Join(in.Tools, " "), in.Model})
		if err != nil {
			return err
		}
		return c.JSON(201, Row{"id": id, "version": n, "status": "draft"})
	})
}
