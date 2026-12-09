package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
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

// fakeSignals makes the login's signals arrive on the returned channel,
// as the test sends them.
func fakeSignals(f *fixture) chan os.Signal {
	sigs := make(chan os.Signal, 4)
	f.d.LoginSignals = func() (<-chan os.Signal, func()) { return sigs, func() {} }
	return sigs
}

// A signal ends the login, which fails new, by the signal's name.
func TestNewLoginEndedBySignal(t *testing.T) {
	f, kb, codes := maskedLoginFixture(t)
	sigs := fakeSignals(f)
	done := runNew(f, "--account", "w@example.com", "fresh")
	kb.type_("AbCdEf")
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if echo, _ := kb.state(); strings.Contains(echo, "*bCdEf") {
			break
		}
	}
	sigs <- syscall.SIGTERM
	if code := ended(t, done); code != exitFail {
		t.Fatalf("exit %d, want %d: %s", code, exitFail, f.errb)
	}
	if want := "claude-profile: login for profile fresh failed: it was stopped by SIGTERM ("; !strings.Contains(f.errb.String(), want) {
		t.Errorf("stderr does not hold %q: %q", want, f.errb)
	}
	echo, closed := kb.state()
	if !closed {
		t.Error("the terminal was not put back")
	}
	if !strings.HasSuffix(echo, "\x1b8*bCdEf\r\n") {
		t.Errorf("the row of what was typed was not ended: %q", echo)
	}
	if got := readCodes(t, codes); got != "" {
		t.Errorf("the login read %q", got)
	}
}

// A signal that came before the terminal was read, and was not taken,
// fails the login too: with the terminal read here, and where it could
// not be and the login would read it itself.
func TestNewLoginSignalPendingBeforeTheKeyboard(t *testing.T) {
	for name, kbErr := range map[string]error{"masked": nil, "not masked": errors.New("no terminal to echo on")} {
		t.Run(name, func(t *testing.T) {
			f, kb, codes := maskedLoginFixture(t)
			sigs := fakeSignals(f)
			f.d.Keyboard = func() (tui.Keyboard, error) {
				sigs <- syscall.SIGHUP
				if kbErr != nil {
					return nil, kbErr
				}
				return kb, nil
			}
			run := f.d.Run
			f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
				if len(argv) > 2 && argv[1] == "auth" {
					t.Errorf("the login was run on the terminal")
				}
				return run(argv, env, stdin, stdout, stderr)
			}
			if code := ended(t, runNew(f, "--account", "w@example.com", "fresh")); code != exitFail {
				t.Fatalf("exit %d, want %d: %s", code, exitFail, f.errb)
			}
			if want := "it was stopped by SIGHUP"; !strings.Contains(f.errb.String(), want) {
				t.Errorf("stderr does not hold %q: %q", want, f.errb)
			}
			if got := readCodes(t, codes); got != "" {
				t.Errorf("the login read %q", got)
			}
		})
	}
}

// fakeWrapperClaude is a claude that is a wrapper which does not exec what
// it runs: two children, one of which ignores SIGTERM. Their pids go to
// $FAKE_CHILDREN.
const fakeWrapperClaude = `#!/bin/sh
/bin/sleep 60 &
echo $! >> "$FAKE_CHILDREN"
(trap '' TERM; exec /bin/sleep 60) &
echo $! >> "$FAKE_CHILDREN"
printf 'Paste code here if prompted > '
wait
`

// alive reports whether pid is a process that has not ended.
func alive(pid string) bool {
	b, err := os.ReadFile(filepath.Join("/proc", pid, "stat"))
	if err != nil {
		return false
	}
	_, rest, _ := strings.Cut(string(b), ") ")
	return !strings.HasPrefix(rest, "Z")
}

// Ending the login ends what it started: SIGTERM to its process group,
// then SIGKILL to what is left of it.
func TestNewLoginEndsItsWholeGroup(t *testing.T) {
	f, kb, _ := maskedLoginFixture(t)
	f.write(filepath.Join(f.bin, "claude"), fakeWrapperClaude, 0o755)
	children := filepath.Join(f.root, "children")
	f.d.Env["FAKE_CHILDREN"] = children
	defer func(w time.Duration) { loginKillWait = w }(loginKillWait)
	loginKillWait = 300 * time.Millisecond
	done := runNew(f, "--account", "w@example.com", "fresh")
	var pids []string
	for end := time.Now().Add(10 * time.Second); len(pids) < 2 && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		pids = strings.Fields(readCodes(t, children))
	}
	if len(pids) < 2 {
		t.Fatalf("the wrapper did not start its children: %q", pids)
	}
	t.Cleanup(func() {
		for _, p := range pids {
			if alive(p) {
				t.Errorf("process %s of the login is still running", p)
			}
		}
	})
	kb.type_("\x03")
	if code := ended(t, done); code != exitFail {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if !alive(pids[0]) && !alive(pids[1]) {
			return
		}
	}
}

// A second signal while the login is being ended kills it at once, not
// loginKillWait later.
func TestNewLoginSecondSignalKills(t *testing.T) {
	f, kb, _ := maskedLoginFixture(t)
	f.write(filepath.Join(f.bin, "claude"), "#!/bin/sh\ntrap '' TERM\nprintf 'Paste code here if prompted > '\nwhile read -r l; do :; done\n", 0o755)
	sigs := fakeSignals(f)
	defer func(w time.Duration) { loginKillWait = w }(loginKillWait)
	loginKillWait = time.Minute
	done := runNew(f, "--account", "w@example.com", "fresh")
	start := time.Now()
	kb.type_("ab")
	sigs <- syscall.SIGTERM
	time.Sleep(100 * time.Millisecond)
	sigs <- syscall.SIGTERM
	if code := ended(t, done); code != exitFail {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("the login took %v to end", d)
	}
	if want := "it was stopped by SIGTERM"; !strings.Contains(f.errb.String(), want) {
		t.Errorf("stderr does not hold %q: %q", want, f.errb)
	}
}
