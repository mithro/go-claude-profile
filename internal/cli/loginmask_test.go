package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/tui"
)

// Issue #91: new's login names the account before it starts, and the code
// pasted into it is read here, echoed as * but its last 5 characters, and
// passed to `claude auth login` through a pipe.

// loginCode is a made-up code of the shape Claude Code asks for.
const loginCode = "AbCdEfGhIjKlMnOp#QrStUvWxYz"

// loginCodeShown is how it is echoed.
var loginCodeShown = strings.Repeat("*", len(loginCode)-5) + loginCode[len(loginCode)-5:]

// fakeLoginClaude is a claude whose `auth login` does what Claude Code
// 2.1.340's was seen to do with its stdin a pipe: it prompts, reads a
// line, and asks again for one without a # in it. Each line it reads is
// appended to $FAKE_CODES. A line with a # logs the profile in as
// w@example.com. With $FAKE_BROWSER set it reads nothing: the browser
// handed the sign-in back by itself.
const fakeLoginClaude = `#!/bin/sh
signin() {
	printf '{"oauthAccount": {"emailAddress": "w@example.com"}}' > "$CLAUDE_CONFIG_DIR/.claude.json"
	echo 'Login successful.'
	exit 0
}
[ -n "$FAKE_BROWSER" ] && signin
printf 'Paste code here if prompted > '
while IFS= read -r code; do
	printf '%s\n' "$code" >> "$FAKE_CODES"
	case "$code" in
	*'#'*) signin ;;
	esac
	printf "That doesn't look like the full code. Copy all of it, including the # in the middle.\nPaste code here if prompted > "
done
exit 1
`

// cliKeyboard is a tui.Keyboard the test types on.
type cliKeyboard struct {
	keys   chan []term.Key
	mu     sync.Mutex
	echo   bytes.Buffer
	closed bool
}

func (k *cliKeyboard) Write(b []byte) (int, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.echo.Write(b)
}
func (k *cliKeyboard) Keys() <-chan []term.Key { return k.keys }
func (k *cliKeyboard) Width() int              { return 80 }
func (k *cliKeyboard) Close() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.closed = true
	return nil
}

func (k *cliKeyboard) state() (echo string, closed bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.echo.String(), k.closed
}

// type_ sends what is typed, in one read.
func (k *cliKeyboard) type_(s string) { k.keys <- term.Parse([]byte(s)) }

// maskedLoginFixture is a fixture whose stdin is a terminal, typed on
// through the returned keyboard, and whose login runs the real fake claude
// script above with its stdin a real pipe. codes is the file the script
// records each line it reads in.
func maskedLoginFixture(t *testing.T) (f *fixture, kb *cliKeyboard, codes string) {
	t.Helper()
	f = bareFixture(t)
	f.write(filepath.Join(f.bin, "claude"), fakeLoginClaude, 0o755)
	codes = filepath.Join(f.root, "codes")
	f.d.Env["FAKE_CODES"] = codes
	kb = &cliKeyboard{keys: make(chan []term.Key, 16)}
	f.d.StdinTTY = func() bool { return true }
	f.d.Keyboard = func() (tui.Keyboard, error) { return kb, nil }
	f.d.RunCtx = OSDeps().RunCtx
	return f, kb, codes
}

func readCodes(t *testing.T, codes string) string {
	t.Helper()
	b, err := os.ReadFile(codes)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

// runNew runs new in the background, for the test to type meanwhile.
func runNew(f *fixture, args ...string) <-chan int {
	done := make(chan int, 1)
	go func() { done <- f.run("claude-profile", append([]string{"new"}, args...)...) }()
	return done
}

func ended(t *testing.T, done <-chan int) int {
	t.Helper()
	select {
	case code := <-done:
		return code
	case <-time.After(20 * time.Second):
		t.Fatal("new did not return")
		return -1
	}
}

// noCode checks the code is in nothing printed and in no echo, but as
// its last 5 characters.
func noCode(t *testing.T, f *fixture, kb *cliKeyboard) {
	t.Helper()
	hidden := loginCode[:len(loginCode)-5]
	echo, _ := kb.state()
	for what, s := range map[string]string{"stdout": f.out.String(), "stderr": f.errb.String(), "the echo": echo} {
		if strings.Contains(s, hidden) || strings.Contains(s, loginCode[len(loginCode)-12:]) {
			t.Errorf("%s holds the code: %q", what, s)
		}
	}
}

func TestNewLoginCodeIsReadMaskedAndPiped(t *testing.T) {
	f, kb, codes := maskedLoginFixture(t)
	done := runNew(f, "--account", "w@example.com", "fresh")
	kb.type_("\x1b[200~" + loginCode + "\x1b[201~\r")
	if code := ended(t, done); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got := readCodes(t, codes); got != loginCode+"\n" {
		t.Errorf("the login read %q, want the code and a line's end", got)
	}
	echo, closed := kb.state()
	if !closed {
		t.Error("the terminal was not put back")
	}
	if !strings.Contains(echo, loginCodeShown+"\r\n") {
		t.Errorf("the echo is not %q: %q", loginCodeShown, echo)
	}
	if !strings.Contains(f.out.String(), "Paste code here if prompted > ") {
		t.Errorf("the login's prompt is not on its stdout: %q", f.out)
	}
	if !strings.Contains(f.errb.String(), "Profile fresh is logged in as w@example.com.") {
		t.Errorf("stderr: %q", f.errb)
	}
	noCode(t, f, kb)
}

// The line editor's keys work on the code.
func TestNewLoginCodeIsEdited(t *testing.T) {
	f, kb, codes := maskedLoginFixture(t)
	done := runNew(f, "--account", "w@example.com", "fresh")
	// A stray Z before the last three characters, taken out with Left
	// three times and Backspace; then End and Enter.
	n := len(loginCode) - 3
	kb.type_("\x1b[200~" + loginCode[:n] + "Z" + loginCode[n:] + "\x1b[201~")
	kb.type_("\x1b[D\x1b[D\x1b[D\x7f\x1b[F\r")
	if code := ended(t, done); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got := readCodes(t, codes); got != loginCode+"\n" {
		t.Errorf("the login read %q", got)
	}
	noCode(t, f, kb)
}

// A code Claude Code does not take: it asks again, and the next line is
// read the same way.
func TestNewLoginCodeIsAskedAgain(t *testing.T) {
	f, kb, codes := maskedLoginFixture(t)
	done := runNew(f, "--account", "w@example.com", "fresh")
	kb.type_("\x1b[200~AbCdEfGhIjKlMnOp\x1b[201~\r")
	for end := time.Now().Add(10 * time.Second); !strings.Contains(readCodes(t, codes), "\n") && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
	}
	kb.type_("\x1b[200~" + loginCode + "\x1b[201~\r")
	if code := ended(t, done); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got, want := readCodes(t, codes), "AbCdEfGhIjKlMnOp\n"+loginCode+"\n"; got != want {
		t.Errorf("the login read %q, want %q", got, want)
	}
	if !strings.Contains(f.out.String(), "That doesn't look like the full code.") {
		t.Errorf("the login did not ask again: %q", f.out)
	}
	echo, _ := kb.state()
	if !strings.Contains(echo, "***********lMnOp\r\n") || !strings.Contains(echo, loginCodeShown+"\r\n") {
		t.Errorf("echo: %q", echo)
	}
	noCode(t, f, kb)
}

// A login that ends with nothing typed (the browser handed the sign-in
// back) ends the reading, and the terminal is put back.
func TestNewLoginEndsWithNothingTyped(t *testing.T) {
	f, kb, codes := maskedLoginFixture(t)
	f.d.Env["FAKE_BROWSER"] = "1"
	if code := ended(t, runNew(f, "--account", "w@example.com", "fresh")); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if _, closed := kb.state(); !closed {
		t.Error("the terminal was not put back")
	}
	if got := readCodes(t, codes); got != "" {
		t.Errorf("the login read %q", got)
	}
}

// Ctrl-C ends the login: the login is stopped, nothing typed reaches it,
// the terminal is put back, and new fails, taking back what it made.
func TestNewLoginCtrlC(t *testing.T) {
	f, kb, codes := maskedLoginFixture(t)
	done := runNew(f, "--account", "w@example.com", "fresh")
	kb.type_("AbCdEfGhIj\x03")
	if code := ended(t, done); code != exitFail {
		t.Fatalf("exit %d, want %d: %s", code, exitFail, f.errb)
	}
	if _, closed := kb.state(); !closed {
		t.Error("the terminal was not put back")
	}
	if got := readCodes(t, codes); got != "" {
		t.Errorf("the login read %q", got)
	}
	if want := "claude-profile: login for profile fresh failed: it was stopped with Ctrl-C ("; !strings.Contains(f.errb.String(), want) {
		t.Errorf("stderr does not hold %q: %q", want, f.errb)
	}
	if strings.Contains(f.errb.String(), "AbCdEfGhIj") {
		t.Errorf("what was typed is printed: %q", f.errb)
	}
}

// Where stdin is not a terminal, it is the login's own, as before: the
// keyboard is never opened.
func TestNewLoginStdinNotATerminal(t *testing.T) {
	f, _, codes := maskedLoginFixture(t)
	f.d.StdinTTY = func() bool { return false }
	f.d.Keyboard = func() (tui.Keyboard, error) {
		t.Error("the keyboard was opened")
		return nil, errors.New("no")
	}
	f.d.RunCtx = nil
	f.d.Stdin = strings.NewReader(loginCode + "\n")
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		if len(argv) > 2 && argv[1] == "auth" {
			return OSDeps().Run(argv, env, stdin, stdout, stderr)
		}
		return nil
	}
	if code := f.run("claude-profile", "new", "--account", "w@example.com", "fresh"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got := readCodes(t, codes); got != loginCode+"\n" {
		t.Errorf("the login read %q", got)
	}
}

// The line before the login names the account to sign in with, or says
// there is none.
func TestNewLoginNamesTheAccount(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"with an account": {[]string{"--account", "w@example.com", "fresh"},
			") as w@example.com: sign in with that account.\n"},
		"without one": {[]string{"fresh"},
			"): no account is set for it; the one you sign in with becomes its account.\n"},
	} {
		t.Run(name, func(t *testing.T) {
			f := bareFixture(t)
			f.fakeLogin()
			if code := f.run("claude-profile", append([]string{"new"}, tc.args...)...); code != exitOK {
				t.Fatalf("exit %d: %s", code, f.errb)
			}
			want := "Logging in profile fresh (" + filepath.Join(f.home, ".claude-fresh") + tc.want
			if !strings.Contains(f.errb.String(), want) {
				t.Errorf("stderr does not hold %q:\n%s", want, f.errb)
			}
		})
	}
}

func TestLoginLineIsPrintable(t *testing.T) {
	if got := loginLine("x", "/d", "a\x1b[2Jb@example.com"); strings.Contains(got, "\x1b") {
		t.Errorf("%q", got)
	}
}
