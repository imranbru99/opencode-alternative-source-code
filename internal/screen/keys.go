// Package screen draws in a terminal and reads its keys, with nothing but the standard library and x/term.
package screen

import (
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Code names a key that is not a character.
type Code int

// The keys this program knows.
const (
	Rune Code = iota
	Enter
	Tab
	BackTab
	Back
	Esc
	Up
	Down
	Left
	Right
	Home
	End
	PageUp
	PageDown
	Delete
	Paste
	Closed // the terminal is gone
	Other
)

// Key is one key press. Control characters come as a Rune with Ctrl, for example Ctrl-C as c.
type Key struct {
	Code Code
	Rune rune
	Ctrl bool
	Alt  bool
	Text string // what was pasted
}

const (
	pasteOn  = "\x1b[200~"
	pasteOff = "\x1b[201~"
	most     = 1 << 20
)

// Read turns bytes into keys until the reader ends. An Esc alone is told from
// the beginning of a sequence by the pause after it.
func Read(r io.Reader, out chan<- Key) {
	in := make(chan []byte)
	go func() {
		defer close(in)
		for {
			b := make([]byte, 4096)
			n, err := r.Read(b)
			if n > 0 {
				in <- b[:n]
			}
			if err != nil {
				return
			}
		}
	}()
	var buf []byte
	open := true
	for open || len(buf) > 0 {
		if len(buf) == 0 {
			b, ok := <-in
			if !ok {
				break
			}
			buf = b
		}
		k, n := next(buf, !open)
		if n > 0 {
			buf = buf[n:]
			if k.Code != Other {
				out <- k
			}
			continue
		}
		wait := 40 * time.Millisecond
		if strings.HasPrefix(string(buf), pasteOn) {
			wait = 2 * time.Second // a long text comes in pieces
		}
		t := time.NewTimer(wait)
		select {
		case b, ok := <-in:
			if buf = append(buf, b...); !ok {
				open = false
			}
		case <-t.C:
			k, n = next(buf, true)
			buf = buf[max(n, 1):]
			if k.Code != Other {
				out <- k
			}
		}
		t.Stop()
	}
	out <- Key{Code: Closed}
}

// next takes one key from the beginning of b. It returns 0 when more bytes are needed, unless there will be none.
func next(b []byte, last bool) (Key, int) {
	c := b[0]
	switch {
	case c == 0x1b:
		return escape(b, last)
	case c == '\r':
		return Key{Code: Enter}, 1
	case c == '\n':
		return Key{Rune: 'j', Ctrl: true}, 1
	case c == '\t':
		return Key{Code: Tab}, 1
	case c == 0x7f || c == 8:
		return Key{Code: Back}, 1
	case c == 0:
		return Key{Rune: ' ', Ctrl: true}, 1
	case c < 0x20:
		return Key{Rune: rune(c) + 0x60, Ctrl: true}, 1
	}
	if !utf8.FullRune(b) && !last {
		return Key{}, 0
	}
	r, n := utf8.DecodeRune(b)
	if r == utf8.RuneError && n <= 1 || r < 0xa0 && r >= 0x7f {
		return Key{Code: Other}, n
	}
	return Key{Rune: r}, n
}

func escape(b []byte, last bool) (Key, int) {
	if len(b) == 1 {
		if last {
			return Key{Code: Esc}, 1
		}
		return Key{}, 0
	}
	switch b[1] {
	case 0x1b:
		return Key{Code: Esc}, 1
	case 'O': // keys of the application mode
		if len(b) < 3 {
			if last {
				return Key{Code: Esc}, 1
			}
			return Key{}, 0
		}
		return Key{Code: letter(b[2])}, 3
	case '[':
	case ']', 'P', '_', '^':
		// an answer of the terminal, never a key: skip it whole
		for i := 2; i < len(b); i++ {
			if b[i] == 7 {
				return Key{Code: Other}, i + 1
			}
			if b[i] == 0x1b && i+1 < len(b) && b[i+1] == '\\' {
				return Key{Code: Other}, i + 2
			}
		}
		if !last && len(b) < 4096 {
			return Key{}, 0
		}
		return Key{Code: Other}, len(b)
	default:
		k, n := next(b[1:], last)
		if n == 0 {
			return k, 0
		}
		k.Alt = true
		return k, n + 1
	}
	i := 2
	for i < len(b) && b[i] >= 0x20 && b[i] < 0x40 {
		i++
	}
	if i >= len(b) {
		if last {
			return Key{Code: Other}, len(b)
		}
		return Key{}, 0
	}
	if b[i] < 0x40 || b[i] > 0x7e {
		return Key{Code: Other}, i
	}
	args := strings.Split(string(b[2:i]), ";")
	k := Key{}
	if len(args) > 1 {
		if m, err := strconv.Atoi(args[1]); err == nil && m > 1 {
			k.Alt, k.Ctrl = (m-1)&2 != 0, (m-1)&4 != 0
		}
	}
	switch b[i] {
	case '~':
		switch args[0] {
		case "1", "7":
			k.Code = Home
		case "4", "8":
			k.Code = End
		case "3":
			k.Code = Delete
		case "5":
			k.Code = PageUp
		case "6":
			k.Code = PageDown
		case "200":
			end := strings.Index(string(b), pasteOff)
			if end < 0 {
				if !last && len(b) < most {
					return Key{}, 0
				}
				return Key{Code: Paste, Text: strings.ToValidUTF8(string(b[i+1:]), "")}, len(b)
			}
			return Key{Code: Paste, Text: strings.ToValidUTF8(string(b[i+1:end]), "")}, end + len(pasteOff)
		default:
			k.Code = Other
		}
	case 'Z':
		k.Code = BackTab
	default:
		k.Code = letter(b[i])
	}
	return k, i + 1
}

func letter(c byte) Code {
	switch c {
	case 'A':
		return Up
	case 'B':
		return Down
	case 'C':
		return Right
	case 'D':
		return Left
	case 'H':
		return Home
	case 'F':
		return End
	case 'M':
		return Enter
	}
	return Other
}
