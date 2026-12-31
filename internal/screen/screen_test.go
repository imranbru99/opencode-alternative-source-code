package screen

import (
	"io"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func keys(t *testing.T, r io.Reader) []Key {
	t.Helper()
	c := make(chan Key, 1000)
	go Read(r, c)
	out := []Key{}
	for {
		select {
		case k := <-c:
			if k.Code == Closed {
				return out
			}
			out = append(out, k)
		case <-time.After(5 * time.Second):
			t.Fatal("no end")
		}
	}
}

func TestKeys(t *testing.T) {
	in := "aé潮\r\n\t\x7f\x03\x1b[A\x1bOB\x1b[1;5C\x1b[Z\x1b[3~\x1b\r\x1bx" + pasteOn + "two\nlines\x1b[A" + pasteOff + "\x1b]11;rgb:1/2/3\x07z\x1b[?62;c\x1b[<0;1;1M"
	want := []Key{{Rune: 'a'}, {Rune: 'é'}, {Rune: '潮'}, {Code: Enter}, {Rune: 'j', Ctrl: true}, {Code: Tab}, {Code: Back}, {Rune: 'c', Ctrl: true}, {Code: Up}, {Code: Down}, {Code: Right, Ctrl: true}, {Code: BackTab}, {Code: Delete}, {Code: Enter, Alt: true}, {Rune: 'x', Alt: true}, {Code: Paste, Text: "two\nlines\x1b[A"}, {Rune: 'z'}, {Code: Enter}}
	if got := keys(t, strings.NewReader(in)); !slices.Equal(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if got := keys(t, iotest.OneByteReader(strings.NewReader(in))); !slices.Equal(got, want) {
		t.Errorf("byte by byte: %+v", got)
	}
	if got := keys(t, strings.NewReader("\x1b")); len(got) != 1 || got[0].Code != Esc {
		t.Errorf("%+v", got)
	}
}

func TestEscAloneComesAfterAPause(t *testing.T) {
	r, w := io.Pipe()
	c := make(chan Key, 10)
	go Read(r, c)
	_, _ = w.Write([]byte("\x1b"))
	select {
	case k := <-c:
		if k.Code != Esc {
			t.Error(k)
		}
	case <-time.After(2 * time.Second):
		t.Error("nothing came")
	}
	_ = w.Close()
}

func FuzzKeys(f *testing.F) {
	f.Add("\x1b[200~x")
	f.Fuzz(func(t *testing.T, s string) {
		for b := []byte(s); len(b) > 0; {
			_, n := next(b, true)
			if n <= 0 || n > len(b) {
				t.Fatalf("%q takes %d bytes", b, n)
			}
			b = b[n:]
		}
	})
}

func TestPaintLetsNothingThrough(t *testing.T) {
	var b strings.Builder
	p := NewPainter(&b, Mono)
	bad := "\x1b]0;x\x07\x1b[2J\r\n\u009b1mabc"
	if err := p.Paint([]Line{L(None, Span{bad, Style{Ink: None, Paper: None}}), L(None, Span{Text: "潮汐潮汐"})}, 7, 2, 1); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	if strings.Contains(s, "\x1b]0") || strings.ContainsAny(s, "\r\n\a\u009b") || strings.Count(s, "\x1b[2J") != 1 {
		t.Errorf("%q", s)
	}
	if !strings.Contains(s, "潮汐潮…") {
		t.Errorf("a wide sign was cut in half: %q", s)
	}
	b.Reset()
	_ = p.Paint([]Line{L(None, Span{bad, Style{Ink: None, Paper: None}}), L(None, Span{Text: "x"})}, 7, -1, 0)
	if s := b.String(); strings.Contains(s, "abc") || !strings.Contains(s, "\x1b[2;1H") {
		t.Errorf("rows that did not change were drawn: %q", s)
	}
}
