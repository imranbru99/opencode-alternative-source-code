package plain

import (
	"strings"
	"testing"
)

func TestLineHoldsNothingThatSteersATerminal(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                 "plain",
		"a\x1b[2Jb":             "a␛[2Jb",
		"a\rb\nc":               "a␍b␊c",
		"\x9b31mred":            `\x9b31mred`,
		"\u009b31mred":          `\x9b31mred`,
		"tab\there":             "tab    here",
		"if a\u202e } \u2066b":  "if a<U+202E> } <U+2066>b",
		"zero\u200bwidth\ufeff": "zero<U+200B>width<U+FEFF>",
		"می\u200cخواهم":         "می\u200cخواهم",
		"\xff\xfe":              `\xff\xfe`,
	} {
		if got := Line(in); got != want {
			t.Errorf("Line(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Text("a\r\nb\x07"); got != "a\nb␇" {
		t.Errorf("Text: %q", got)
	}
}

func FuzzLine(f *testing.F) {
	f.Add("a\x1b]52;c;aGk=\x07b")
	f.Fuzz(func(t *testing.T, s string) {
		for _, r := range Line(s) + Strip(s) {
			if r < 0x20 && r != '\n' && r != '\t' || r >= 0x7f && r < 0xa0 {
				t.Fatalf("%q leaves %U", s, r)
			}
		}
		if strings.Join(Wrap(Line(s), 7), "") != Line(s) {
			t.Fatalf("wrapping %q loses text", s)
		}
		for _, p := range Wrap(Line(s), 7) {
			if Width(p) > 7 {
				t.Fatalf("%q is wider than 7", p)
			}
		}
	})
}

func TestStripReadsOutputLikeAPerson(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b[1;32mok\x1b[0m  done\n":              "ok  done\n",
		"10%\r50%\r100%\nend":                      "100%\nend",
		"\x1b]0;title\x07text":                     "text",
		"\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\": "link",
		"ab\bc":          "ac",
		"\x1b]52;c;x\nA": "\nA",
		"a\x00b":         "ab",
	} {
		if got := Strip(in); got != want {
			t.Errorf("Strip(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWidths(t *testing.T) {
	for s, want := range map[string]int{"abc": 3, "潮汐": 4, "é": 1, "e\u0301": 1, "🌊": 2, "שלום": 4, "ｆ": 2} {
		if Width(s) != want {
			t.Errorf("Width(%q) = %d, want %d", s, Width(s), want)
		}
	}
	if got := Cut("潮汐表です", 6); got != "潮汐…" || Width(got) > 6 {
		t.Errorf("Cut: %q", got)
	}
	if got := CutLeft("internal/tide/table.go", 12); got != "…de/table.go" {
		t.Errorf("CutLeft: %q", got)
	}
}

func TestFindGivesPlacesInTheOriginal(t *testing.T) {
	for _, c := range [][3]string{
		{"İstanbul ferry", "FERRY", "ferry"}, // İ is two characters in lower case
		{"ȺȾ Harbour", "harbour", "Harbour"}, // these grow by a byte in lower case
		{"\u212a elvin", "k", "\u212a"},      // the Kelvin sign
		{"Straße", "STRASSE", ""},
		{"broken \xff Pier", "pier", "Pier"},
	} {
		a, b := Find(c[0], c[1])
		got := ""
		if a >= 0 {
			got = c[0][a:b]
		}
		if got != c[2] {
			t.Errorf("Find(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
