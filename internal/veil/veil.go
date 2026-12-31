// Package veil hides what looks like a secret. It runs on the computer of the
// developer before anything is shared, and once more on the server.
//
// It works with fixed forms and with the measure of disorder in a word. It cannot
// find every secret, which is why a person sees the text before it is sent.
package veil

import (
	"math"
	"regexp"
	"strings"
)

// Mark stands in place of a secret.
const Mark = "[hidden]"

var forms = []*regexp.Regexp{
	regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----|\z)`),
	regexp.MustCompile(`\b(?:sk|pk|rk)[-_](?:[A-Za-z0-9]+[-_])*[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{16,}|gb_[0-9a-f]{40,})`),
	regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}`),
	regexp.MustCompile(`\bxox[abeprs]-[0-9A-Za-z-]{10,}`),
	regexp.MustCompile(`\bwhsec_[0-9A-Za-z]{16,}`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*`),
	regexp.MustCompile(`https://hooks\.slack\.com/services/[A-Za-z0-9/]+`),
}

// the part in the second group goes
var named = []*regexp.Regexp{
	regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^\s/:@"'<>]*:)([^\s/@"'<>]+)(@)`),
	regexp.MustCompile(`(?i)(\bauthorization["']?\s*[:=]\s*["']?(?:bearer|basic|token)\s+)([^\s"',;]{6,})()`),
	regexp.MustCompile(`(?i)(\bbearer\s+)([a-z0-9._~+/-]{16,}=*)()`),
	regexp.MustCompile(`(?i)((?:^|[^a-z])[a-z0-9_.-]*(?:passwo?r?d|passwd|passphrase|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|client[_-]?secret|credential)s?["']?\s*(?::=|=>|[:=])\s*")((?:[^"\\\n]|\\.){4,})(")`),
	regexp.MustCompile(`(?i)((?:^|[^a-z])[a-z0-9_.-]*(?:passwo?r?d|passwd|passphrase|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|client[_-]?secret|credential)s?["']?\s*(?::=|=>|[:=])\s*')((?:[^'\\\n]|\\.){4,})(')`),
	regexp.MustCompile(`(?im)(^\s*(?:export\s+)?[A-Z0-9_]*(?:PASSWORD|PASSWD|PASS|SECRET|TOKEN|API_?KEY|ACCESS_KEY|PRIVATE_KEY|CREDENTIALS?)[A-Z0-9_]*\s*=\s*)([^\s"'#$(]{4,})([ \t]*(?:$|[#;]))`),
}

var word = regexp.MustCompile(`[A-Za-z0-9+/_=-]{24,}`)

// Text returns a text with secrets replaced, and how many there were.
func Text(s string) (string, int) {
	n := 0
	for _, f := range forms {
		s = f.ReplaceAllStringFunc(s, func(string) string { n++; return Mark })
	}
	for _, f := range named {
		s = f.ReplaceAllStringFunc(s, func(m string) string {
			g := f.FindStringSubmatch(m)
			if strings.Contains(g[2], Mark) || harmless(g[2]) {
				return m
			}
			n++
			return g[1] + Mark + g[3]
		})
	}
	s = word.ReplaceAllStringFunc(s, func(w string) string {
		if !random(w) {
			return w
		}
		n++
		return Mark
	})
	return s, n
}

func harmless(v string) bool {
	switch strings.ToLower(v) {
	case "true", "false", "null", "none", "string", "required", "optional", "password", "secret", "token", "changeme", "example", "undefined":
		return true
	}
	return strings.HasPrefix(v, "$") || strings.HasPrefix(v, "<") || strings.HasPrefix(v, "{{") || strings.Trim(v, "*.x…") == ""
}

// random reports long words of mixed signs without a pattern. Fingerprints of
// files and commits (only hexadecimal) and paths stay.
func random(w string) bool {
	var low, up, dig, slash int
	count := map[rune]int{}
	for _, r := range w {
		count[r]++
		switch {
		case r >= 'a' && r <= 'z':
			low++
		case r >= 'A' && r <= 'Z':
			up++
		case r >= '0' && r <= '9':
			dig++
		case r == '/':
			slash++
		}
	}
	if low < 4 || up < 4 || dig < 3 || slash > len(w)/16 {
		return false
	}
	h := 0.0
	for _, c := range count {
		p := float64(c) / float64(len(w))
		h -= p * math.Log2(p)
	}
	return h > 4
}

// Paths replaces the folder of the project and the home folder by short signs, because both tell names of people.
func Paths(s, project, home string) string {
	for _, x := range [][2]string{{project, "."}, {home, "~"}} {
		if len(x[0]) > 3 {
			s = strings.ReplaceAll(s, x[0], x[1])
		}
	}
	return s
}
