package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/setup"
)

// readlineShell is an interactive bash on a pseudo-terminal, completing
// through readline as a person's Tab does. claude-profile in it is this
// test binary (TestMain), over a fake home.
type readlineShell struct {
	t    *testing.T
	term *terminal
	read int // how much of the terminal's output has been looked at
}

// lineMark is what Ctrl-X p makes the shell print: readline's line.
var lineMark = regexp.MustCompile(`<<line:(.*?)>>\r?\n`)

func startReadlineShell(t *testing.T, home, rc string) *readlineShell {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	term := openTerminal(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, filepath.Join(bin, "claude-profile")); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	rcFile := filepath.Join(home, "rc.bash")
	head := "PS1='$ '\nbind 'set bell-style none'\nbind -x '\"\\C-xp\": printf \"<<line:%s>>\\n\" \"$READLINE_LINE\"'\n"
	if err := os.WriteFile(rcFile, []byte(head+rc+"\nprintf '<<ready>>\\n'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bash, "--noprofile", "--rcfile", rcFile, "-i")
	cmd.Dir = home
	cmd.Env = []string{"HOME=" + home, "PATH=" + bin + ":/usr/bin:/bin", "TERM=xterm", "INPUTRC=/dev/null",
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"),
		runAsToolEnv + "=1"}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = term.tty, term.tty, term.tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	s := &readlineShell{t: t, term: term}
	if !term.shown("<<ready>>", nil) {
		t.Fatalf("the shell did not start:\n%s", lastFrame(term.screen()))
	}
	s.read = len(term.screen())
	return s
}

// complete types text, then tabs Tabs, and returns readline's line; the
// line is cleared after.
func (s *readlineShell) complete(text string, tabs int) string {
	s.t.Helper()
	keys := text + strings.Repeat("\t", tabs) + "\x18p"
	if _, err := s.term.master.Write([]byte(keys)); err != nil {
		s.t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		out := s.term.screen()
		if m := lineMark.FindStringSubmatchIndex(out[s.read:]); m != nil {
			line := out[s.read+m[2] : s.read+m[3]]
			s.read += m[1]
			// Ctrl-A Ctrl-K: an empty line for the next case.
			s.term.master.Write([]byte("\x01\x0b"))
			return line
		}
	}
	s.t.Fatalf("%q: readline's line was never printed:\n%s", text, lastFrame(s.term.screen()[s.read:]))
	return ""
}

// readlineHome is a fake home with the profiles work and me@example.com,
// and three sessions in work, one named with a colon.
func readlineHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, ".claude-work", ".claude.json"), `{"oauthAccount": {"emailAddress": "work@example.org"}}`)
	write(filepath.Join(home, ".claude-me@example.com", ".claude.json"), `{"oauthAccount": {"emailAddress": "me@example.com"}}`)
	for i, name := range []string{"fix the build", "fix the tests", "release:v2", "it's $(touch PWNED)"} {
		id := fmt.Sprintf("%08d-0000-4000-8000-000000000000", i)
		write(filepath.Join(home, ".claude-work", "projects", "-src", id+".jsonl"),
			`{"type":"custom-title","customTitle":"`+name+`","sessionId":"`+id+`"}`+"\n")
	}
	// A file for the redirections to complete (the shell runs in home).
	write(filepath.Join(home, "afile.txt"), "")
	write(filepath.Join(home, "my notes.md"), "")
	write(filepath.Join(home, "pre:dir", "file"), "")
	return home
}

// What a Tab leaves on readline's line, in a real interactive bash, with
// and without bash-completion loaded.
func TestReadlineCompletion(t *testing.T) {
	script := completionScriptFile(t)
	cases := []struct{ typed, want string }{
		// What readline replaces after = and : is empty: nothing doubles.
		{"claude-profile sessions --state=", "claude-profile sessions --state="},
		{"claude-profile sessions --state=r", "claude-profile sessions --state=running "},
		{"claude-profile doctor --configs=s", "claude-profile doctor --configs=skip "},
		{"claude-work --resume release:", "claude-work --resume release:v2 "},
		// readline replaces @ex, not ex (bash's special prefix).
		{"claude-profile show me@ex", "claude-profile show me@example.com "},
		{"claude-profile show me@", "claude-profile show me@example.com "},
		{"claude-profile run --profile=me@", "claude-profile run --profile=me@example.com "},
		// Names with spaces: escaped, quoted, and step by step.
		{"claude-work --resume fix\\ the\\ b", "claude-work --resume fix\\ the\\ build "},
		{"claude-work --resume 'fix the b", "claude-work --resume 'fix the build' "},
		{"claude-work --resume \"fix the b", "claude-work --resume \"fix the build\" "},
		{"claude-work --resume fi", "claude-work --resume fix\\ the\\ "},
		{"claude-work --resume fix\\ the\\ t", "claude-work --resume fix\\ the\\ tests "},
		// A name with ' and $( ): quoted, never run.
		{"claude-work --resume it", "claude-work --resume it\\'s\\ \\$\\(touch\\ PWNED\\) "},
		{"claude-work --resume 'it", "claude-work --resume 'it'\\''s $(touch PWNED)' "},
		{"claude-work --resume \"it", "claude-work --resume \"it's \\$(touch PWNED)\" "},
		{"claude-work --resume 'it'\\''s $(t", "claude-work --resume 'it'\\''s $(touch PWNED)' "},
		// After a redirection: file names, whatever the command takes
		// there, and the redirection is no argument of the command.
		{"claude -p x > af", "claude -p x > afile.txt "},
		{"claude -p x < af", "claude -p x < afile.txt "},
		{"claude -p x >> af", "claude -p x >> afile.txt "},
		{"claude -p x >af", "claude -p x >afile.txt "},
		{"claude -p x 2>af", "claude -p x 2>afile.txt "},
		{"claude -p x 2> af", "claude -p x 2> afile.txt "},
		{"claude -p x <af", "claude -p x <afile.txt "},
		{"claude-profile list --json > af", "claude-profile list --json > afile.txt "},
		{"claude-work -p x > out.md --eff", "claude-work -p x > out.md --effort "},
		{"claude-work -p x 2>err.txt --eff", "claude-work -p x 2>err.txt --effort "},
		{"claude-profile show < in.txt --j", "claude-profile show < in.txt --json "},
		{"claude -p x > my\\ n", "claude -p x > my\\ notes.md "},
		{"claude -p x > 'my n", "claude -p x > 'my notes.md' "},
		// > inside quotes or after \\ is no redirection.
		{"claude-profile show 'a > b' --j", "claude-profile show 'a > b' --j"},
		{"claude-profile show a\\>b --j", "claude-profile show a\\>b --j"},
		// <(…) and >(…) are words (process substitutions), spaces and
		// redirections inside them included.
		{"claude --settings <(cat) --mo", "claude --settings <(cat) --model "},
		{"claude --mcp-config <(cat) --mo", "claude --mcp-config <(cat) --model "},
		{"claude-profile show > >(tee log) --j", "claude-profile show > >(tee log) --json "},
		{"claude -p x > >(tee log) --mo", "claude -p x > >(tee log) --model "},
		{"claude --settings <(cat (a b) < c) --mo", "claude --settings <(cat (a b) < c) --model "},
		// Quoted digits are a word, not a descriptor.
		{"claude --max-budget-usd \"2\">err --mo", "claude --max-budget-usd \"2\">err --model "},
		{"claude --max-budget-usd \\2>err --mo", "claude --max-budget-usd \\2>err --model "},
		// Here bash completes the file itself, and after them no flag.
		{"claude -p x >|af", "claude -p x >|afile.txt "},
		{"claude -p x >& af", "claude -p x >& afile.txt "},
		{"claude -p x &> af", "claude -p x &> afile.txt "},
		{"claude -p x &>> af", "claude -p x &>> afile.txt "},
		{"claude -p x 2>&1 --mo", "claude -p x 2>&1 --mo"},
		// A directory after a break character is still a directory.
		{"claude -p x > pre:d", "claude -p x > pre:dir/"},
		// A free-text value gets no file names.
		{"claude -p af", "claude -p af"},
		{"claude-profile li", "claude-profile li"},
		{"claude-profile lis", "claude-profile list "},
	}
	for _, bc := range []bool{false, true} {
		rc := ""
		if bc {
			if _, err := os.Stat(bashCompletionFile); err != nil {
				t.Logf("no %s: the cases with it are skipped", bashCompletionFile)
				continue
			}
			rc = "source " + bashCompletionFile + "\n"
		}
		rc += "source " + script + "\ncomplete -F _claude_launcher_complete claude-work\n"
		home := readlineHome(t)
		sh := startReadlineShell(t, home, rc)
		for _, c := range cases {
			if got := sh.complete(c.typed, 1); got != c.want {
				t.Errorf("bash-completion %v: %q then Tab: %q, want %q", bc, c.typed, got, c.want)
			}
		}
		if _, err := os.Stat(filepath.Join(home, "PWNED")); err == nil {
			t.Errorf("bash-completion %v: a Tab ran the $( ) of a session's name", bc)
		}
	}
}

// The README's lines for cc work in a shell where nothing has loaded the
// script yet, as with the package's lazily loaded copy.
func TestReadlineCompletionCC(t *testing.T) {
	data, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	var snippet string
	for _, block := range strings.Split(string(data), "```") {
		if strings.Contains(block, "complete -F _cc_complete cc") {
			snippet = block
		}
	}
	if snippet == "" {
		t.Fatal("the README has no lines that complete cc (complete -F _cc_complete cc)")
	}
	sh := startReadlineShell(t, readlineHome(t), snippet)
	if got := sh.complete("cc --mo", 1); got != "cc --model " {
		t.Errorf("cc --mo then Tab: %q", got)
	}
	if got := sh.complete("cc --resume fix\\ the\\ b", 1); got != "cc --resume fix\\ the\\ build " {
		t.Errorf("cc --resume: %q", got)
	}
}

// completionScriptFile is completion bash's output, in a file.
func completionScriptFile(t *testing.T) string {
	t.Helper()
	f := newFixture(t)
	if code := f.run("claude-profile", "completion", "bash"); code != 0 {
		t.Fatalf("completion bash: exit %d", code)
	}
	path := filepath.Join(t.TempDir(), "completion.bash")
	if err := os.WriteFile(path, f.out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// A launcher's file from setup install works when the program it names
// has gone: the claude-profile on PATH answers. claude-profile's own Tab
// never uses that program.
func TestReadlineCompletionSetupFile(t *testing.T) {
	home := readlineHome(t)
	gone := filepath.Join(home, "gone", "claude-profile")
	file := filepath.Join(home, "claude-work.bash")
	if err := os.WriteFile(file, []byte(setup.CompletionFiles(gone, []string{"claude-work"})["claude-work"]), 0o644); err != nil {
		t.Fatal(err)
	}
	sh := startReadlineShell(t, home, "source "+file+"\n")
	if got := sh.complete("claude-work --mo", 1); got != "claude-work --model " {
		t.Errorf("claude-work --mo then Tab: %q", got)
	}
	if got := sh.complete("claude-work --resume fix\\ the\\ b", 1); got != "claude-work --resume fix\\ the\\ build " {
		t.Errorf("claude-work --resume: %q", got)
	}
	// With the script loaded already (the package's), and a program that
	// is there but answers nothing: claude-profile's Tab goes to the one
	// on PATH all the same.
	if err := os.MkdirAll(filepath.Dir(gone), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gone, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	sh = startReadlineShell(t, home, "source "+completionScriptFile(t)+"\nsource "+file+"\n")
	if got := sh.complete("claude-profile lis", 1); got != "claude-profile list " {
		t.Errorf("claude-profile lis then Tab: %q", got)
	}
}
