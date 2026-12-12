package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// bashCompletionFile is bash-completion's main script, where it is
// installed: the cases run with it loaded too.
const bashCompletionFile = "/usr/share/bash-completion/bash_completion"

// completionDriver sources the script (and bash-completion first when $2
// is 1), sets the variables bash sets for a completion function, calls the
// function $3 for the command $4 and prints COMPREPLY, one per line.
const completionDriver = `script=$1 bc=$2 fn=$3 cmd=$4 line=$5
shift 5
if [[ $bc == 1 ]]; then
    source ` + bashCompletionFile + `
fi
source "$script"
COMP_WORDS=("$@")
COMP_CWORD=$(($# - 1))
COMP_LINE=$line
COMP_POINT=${#line}
"$fn" "$cmd"
for c in "${COMPREPLY[@]}"; do
    printf '<%s>\n' "$c"
done
`

// completionStub stands in for claude-profile: it logs its arguments and
// answers by the last one.
const completionStub = `#!/bin/sh
printf '%s|' "$@" >> "$STUB_LOG"
echo >> "$STUB_LOG"
for last; do :; done
case "$last" in
sh) echo show ;;
me@ex) echo me@example.com ;;
--profile=wo) printf '%s\n' --profile=work --profile=work2 ;;
--profile=) echo --profile=work ;;
a) echo __file__ ;;
my) echo "my session" ;;
--mo) echo --model ;;
fail) echo oops >&2; exit 1 ;;
esac
`

func TestBashScript(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	f := newFixture(t)
	if code := f.run("claude-profile", "completion", "bash"); code != 0 {
		t.Fatalf("completion bash: exit %d: %s", code, f.errb)
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "completion.bash")
	f.write(script, f.out.String(), 0o644)
	driver := filepath.Join(dir, "driver.bash")
	f.write(driver, completionDriver, 0o644)
	stub := filepath.Join(dir, "claude-profile")
	f.write(stub, completionStub, 0o755)
	files := filepath.Join(dir, "files")
	f.write(filepath.Join(files, "alpha.txt"), "", 0o644)
	f.write(filepath.Join(files, "beta.txt"), "", 0o644)
	log := filepath.Join(dir, "stub.log")

	cases := []struct {
		name, fn, cmd, line string
		words               []string
		want                string
		args                string // what the stub was given, when checked
	}{
		{"subcommand", "_claude_profile_complete", "claude-profile", "claude-profile sh",
			[]string{"claude-profile", "sh"}, "<show>\n", "__complete|--|claude-profile|sh|"},
		// readline replaces "@ex" (bash keeps @ in the text it replaces);
		// bash-completion takes @ out of COMP_WORDBREAKS, and then it
		// replaces the whole word (see TestReadlineCompletion).
		{"at", "_claude_profile_complete", "claude-profile", "claude-profile show me@ex",
			[]string{"claude-profile", "show", "me", "@", "ex"}, "<@example.com>\n", "__complete|--|claude-profile|show|me@ex|"},
		{"equals", "_claude_profile_complete", "claude-profile", "claude-profile run --profile=wo",
			[]string{"claude-profile", "run", "--profile", "=", "wo"}, "<work>\n<work2>\n", "__complete|--|claude-profile|run|--profile=wo|"},
		{"equals alone", "_claude_profile_complete", "claude-profile", "claude-profile run --profile=",
			[]string{"claude-profile", "run", "--profile", "="}, "<work>\n", "__complete|--|claude-profile|run|--profile=|"},
		{"empty", "_claude_profile_complete", "claude-profile", "claude-profile show ",
			[]string{"claude-profile", "show", ""}, "", "__complete|--|claude-profile|show||"},
		{"file", "_claude_profile_complete", "claude-profile", "claude-profile x a",
			[]string{"claude-profile", "x", "a"}, "<alpha.txt>\n", ""},
		{"space", "_claude_profile_complete", "claude-profile", "claude-profile resume my",
			[]string{"claude-profile", "resume", "my"}, "<my\\ session>\n", ""},
		{"failure", "_claude_profile_complete", "claude-profile", "claude-profile fail",
			[]string{"claude-profile", "fail"}, "", ""},
		{"launcher", "_claude_launcher_complete", "claude-work", "claude-work --mo",
			[]string{"claude-work", "--mo"}, "<--model>\n", "__complete-launcher|claude-work|--|claude-work|--mo|"},
	}
	for _, bc := range []string{"0", "1"} {
		if bc == "1" {
			if _, err := os.Stat(bashCompletionFile); err != nil {
				t.Logf("no %s: the cases with it are skipped", bashCompletionFile)
				continue
			}
		}
		for _, c := range cases {
			os.Remove(log)
			cmd := exec.Command(bash, append([]string{"--norc", "--noprofile", driver, script, bc, c.fn, c.cmd, c.line}, c.words...)...)
			cmd.Dir = files
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "STUB_LOG=" + log, "_claude_profile_bin=" + stub}
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Run(); err != nil {
				t.Errorf("%s (bash-completion %s): %v: %s", c.name, bc, err, stderr.String())
				continue
			}
			want := c.want
			if c.name == "at" && bc == "1" {
				want = "<me@example.com>\n"
			}
			if got := stdout.String(); got != want {
				t.Errorf("%s (bash-completion %s): COMPREPLY %q, want %q", c.name, bc, got, want)
			}
			if stderr.Len() != 0 {
				t.Errorf("%s (bash-completion %s): stderr %q", c.name, bc, stderr.String())
			}
			if c.args != "" {
				data, _ := os.ReadFile(log)
				if got := strings.TrimSpace(string(data)); got != c.args {
					t.Errorf("%s (bash-completion %s): the program was given %q, want %q", c.name, bc, got, c.args)
				}
			}
		}
	}
}

func TestCompletionCommand(t *testing.T) {
	f := newFixture(t)
	if code := f.run("claude-profile", "completion", "zsh"); code != exitUsage {
		t.Errorf("completion zsh: exit %d, want %d", code, exitUsage)
	}
	if code := f.run("claude-profile", "completion"); code != exitUsage {
		t.Errorf("completion: exit %d, want %d", code, exitUsage)
	}
	f.run("claude-profile", "help")
	if strings.Contains(f.out.String(), "complet") {
		t.Errorf("help lists the completion commands:\n%s", f.out)
	}
}
