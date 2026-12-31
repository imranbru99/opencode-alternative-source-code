package chat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/imranbru99/opencode-alternative-source-code/internal/plain"
	"github.com/imranbru99/opencode-alternative-source-code/internal/veil"
)

// Outcome is what a command left behind.
type Outcome struct {
	Code    int
	Output  string // without escape sequences, long ones shortened in the middle
	Hidden  int    // things that looked like secrets
	Stopped string // why it was ended early
	Took    time.Duration
}

func (o Outcome) String() string {
	s := fmt.Sprintf("exit code %d after %s", o.Code, o.Took.Round(100*time.Millisecond))
	if o.Stopped != "" {
		s = o.Stopped + " after " + o.Took.Round(100*time.Millisecond).String()
	}
	return s
}

const (
	headKeep = 16 << 10
	tailKeep = 32 << 10
)

// keeper holds the beginning and the end of an output of any length.
type keeper struct {
	mu   sync.Mutex
	head []byte
	tail []byte
	lost int64
}

func (k *keeper) Write(p []byte) (int, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	n := len(p)
	if room := headKeep - len(k.head); room > 0 {
		t := min(room, len(p))
		k.head = append(k.head, p[:t]...)
		p = p[t:]
	}
	k.tail = append(k.tail, p...)
	if over := len(k.tail) - tailKeep; over > tailKeep {
		k.lost += int64(over)
		k.tail = append([]byte(nil), k.tail[over:]...)
	}
	return n, nil
}

func (k *keeper) String() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	h, t, lost := string(k.head), k.tail, k.lost
	if over := len(t) - tailKeep; over > 0 {
		lost += int64(over)
		t = t[over:]
	}
	if lost == 0 {
		return h + string(t)
	}
	for len(t) > 0 && !utf8.RuneStart(t[0]) {
		t = t[1:]
	}
	return h + fmt.Sprintf("\n… %d bytes left out …\n", lost) + string(t)
}

// clean takes variables that look like keys out of the surroundings of commands.
func cleanEnv(env []string) (out []string) {
	for _, e := range env {
		n, _, _ := strings.Cut(e, "=")
		u := strings.ToUpper(n)
		secret := strings.HasPrefix(u, "GREENBAR_")
		for _, w := range []string{"SECRET", "TOKEN", "PASSWORD", "PASSWD", "API_KEY", "APIKEY", "ACCESS_KEY", "PRIVATE_KEY", "CREDENTIAL"} {
			secret = secret || strings.Contains(u, w)
		}
		if !secret {
			out = append(out, e)
		}
	}
	return append(out, "GIT_TERMINAL_PROMPT=0", "PAGER=cat", "GIT_PAGER=cat")
}

// RunLine runs a line in the shell of the system, without input and without a terminal.
func RunLine(ctx context.Context, dir, l string, most time.Duration) Outcome {
	c := shell(l)
	c.Dir, c.Env = dir, cleanEnv(os.Environ())
	k := &keeper{}
	c.Stdout, c.Stderr = k, k
	c.WaitDelay = 2 * time.Second // a program left in the background must not hold the output open
	at := time.Now()
	o := Outcome{}
	if err := c.Start(); err != nil {
		return Outcome{Code: -1, Output: "the command could not be started", Stopped: "it did not start"}
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	t := time.NewTimer(most)
	defer t.Stop()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		o.Stopped = "it was stopped"
	case <-t.C:
		o.Stopped = "it took too long and was stopped"
	}
	if o.Stopped != "" {
		kill(c)
		err = <-done
	}
	o.Took = time.Since(at)
	if err != nil {
		o.Code = -1
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			o.Code = ee.ExitCode()
		} else if errors.Is(err, exec.ErrWaitDelay) {
			o.Code = 0
			kill(c)
		}
	}
	o.Output, o.Hidden = veil.Text(strings.TrimRight(plain.Strip(k.String()), "\n\t "))
	return o
}
