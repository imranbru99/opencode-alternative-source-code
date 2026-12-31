package veil

import (
	"strings"
	"testing"
)

func TestSecretsAreHidden(t *testing.T) {
	j := strings.Join // the examples are put together so that no scanner takes them for real ones
	for _, c := range [][2]string{
		{"key " + j([]string{"sk", "proj", "abcdefghijklmnop1234"}, "-"), "abcdefghijklmnop"},
		{j([]string{"ghp", "abcdefghijklmnopqrstuv12"}, "_"), "abcdefgh"},
		{"AKIA" + "ABCDEFGHIJKLMNOP", "ABCDEFGHIJ"},
		{"-----BEGIN RSA PRIVATE KEY-----\nMIIabc\n-----END RSA PRIVATE KEY-----", "MIIabc"},
		{"-----BEGIN PRIVATE KEY-----\ncut off MIIabc", "MIIabc"},
		{"postgres://app:hunter22@db/x", "hunter22"},
		{"Authorization: Bearer abcdef123456", "abcdef123456"},
		{`"password": "correct horse"`, "horse"},
		{`dbPassword := "pa\"ss word"`, "ss word"},
		{"api_key='abcd1234'", "abcd1234"},
		{"export DB_PASSWORD=tide22", "tide22"},
		{"STRIPE_SECRET=abcd", "abcd"},
		{"x = Zk3bQ9vLm2Tn8Rw5Yp1Xc7Ha4Jd6", "Zk3bQ9"},
		{"eyJhbGciOiJI.eyJzdWIiOiIx.abc_def", "eyJzdWIi"},
	} {
		got, n := Text(c[0])
		if n == 0 || strings.Contains(got, c[1]) || !strings.Contains(got, Mark) {
			t.Errorf("%q -> %q (%d)", c[0], got, n)
		}
		if again, m := Text(got); again != got || m != 0 {
			t.Errorf("hiding twice changes %q to %q", got, again)
		}
	}
}

func TestOrdinaryTextStays(t *testing.T) {
	for _, s := range []string{
		"func Token(n int) string { return hex(n) }",
		"commit 9f1c2ab34de56f7890123456789abcdef0123456",
		"internal/platform/authentication_middleware_test.go",
		"password: required", "token = os.Getenv(\"TOKEN\")", "PASSWORD=$OTHER", "the secret of a good tide table",
		"https://imrandev.bd/contact", "TestEveryDifferenceCanBeReadAndApplied",
	} {
		if got, n := Text(s); n != 0 || got != s {
			t.Errorf("%q -> %q", s, got)
		}
	}
	if got := Paths("/home/mira/code/tides/a.go /home/mira/x", "/home/mira/code/tides", "/home/mira"); got != "./a.go ~/x" {
		t.Error(got)
	}
}
