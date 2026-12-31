// Package tui is what the developer sees: a full screen, or plain lines for
// screen readers, pipes and terminals that cannot do more.
package tui

import "github.com/imranbru99/opencode-alternative-source-code/internal/screen"

// theme is a set of colors. Rows of the talk stand on two papers in turn, like a long printout.
type theme struct {
	name                                     string
	paper, band, bar, box                    screen.Color
	ink, dim, green, red, amber, blue, barIn screen.Color
	add, addMark, del, delMark               screen.Color
}

var themes = []theme{
	{name: "night", paper: 0x0f1512, band: 0x15211a, bar: 0x1f3227, box: 0x18241d, ink: 0xdde6de, dim: 0x8b9c90, green: 0x86d69c, red: 0xff8474, amber: 0xe6c26c, blue: 0x8fbbea, barIn: 0xe8f2ea, add: 0x12381f, addMark: 0x1f6b39, del: 0x431c1c, delMark: 0x812f2d},
	{name: "paper", paper: 0xfcfdfa, band: 0xe4f1e3, bar: 0x1f5a37, box: 0xeef4ec, ink: 0x18231c, dim: 0x5b6b60, green: 0x1a7039, red: 0xb1251b, amber: 0x835600, blue: 0x1c5a99, barIn: 0xf4fbf4, add: 0xcdeccf, addMark: 0x93d49b, del: 0xfadcd8, delMark: 0xf0aaa2},
	{name: "plain", paper: screen.None, band: screen.None, bar: screen.None, box: screen.None, ink: screen.None, dim: screen.None, green: screen.None, red: screen.None, amber: screen.None, blue: screen.None, barIn: screen.None, add: screen.None, addMark: screen.None, del: screen.None, delMark: screen.None},
}

func themeOf(name string, d screen.Depth) theme {
	if d == screen.Mono {
		return themes[2]
	}
	for _, t := range themes {
		if t.name == name {
			return t
		}
	}
	return themes[0]
}

func (t theme) say(s string) screen.Span { return t.in(t.ink, s) }
func (t theme) in(c screen.Color, s string) screen.Span {
	return screen.Span{Text: s, Style: screen.Style{Ink: c, Paper: screen.None, Dim: c == t.dim && c == screen.None}}
}
func (t theme) soft(s string) screen.Span {
	return screen.Span{Text: s, Style: screen.Style{Ink: t.dim, Paper: screen.None, Dim: true}}
}
func (t theme) bold(c screen.Color, s string) screen.Span {
	return screen.Span{Text: s, Style: screen.Style{Ink: c, Paper: screen.None, Bold: true}}
}
