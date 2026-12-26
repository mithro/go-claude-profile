package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

type execCall struct {
	path      string
	argv, env []string
}

type fixture struct {
	t     *testing.T
	root  string
	home  string
	bin   string // on PATH; holds a fake claude
	d     Deps
	out   *bytes.Buffer
	errb  *bytes.Buffer
	execs []execCall
	runMu sync.Mutex
	runs  [][]string
	// chdirs are the directories changed to; runOut is what a program run
	// through Deps.Run prints, by the first words of its command line.
	chdirs []string
	runOut map[string]string
	// detached are the programs started through Deps.RunDetached.
	detached [][]string
	tty      string // what OpenTTY gives to read, which is no terminal; "" means it fails
}

var errExecRecorded = errors.New("exec recorded")

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	// A fake that writes through an unset variable (a path relative to the
	// working directory) would leave files in the package directory.
	before := dirNames(t, ".")
	t.Cleanup(func() {
		if after := dirNames(t, "."); !slices.Equal(before, after) {
			t.Errorf("the test changed the package directory: %q, now %q", before, after)
		}
	})
	f := &fixture{t: t, root: root, home: filepath.Join(root, "home"), bin: filepath.Join(root, "bin"),
		out: &bytes.Buffer{}, errb: &bytes.Buffer{}}
	f.write(filepath.Join(f.bin, "claude"), "#!/bin/sh\nexit 0\n", 0o755)
	f.write(filepath.Join(root, "claude-profile"), "#!/bin/sh\nexit 0\n", 0o755)
	if err := os.MkdirAll(f.home, 0o755); err != nil {
		t.Fatal(err)
	}
	f.d = Deps{
		Env: map[string]string{
			"HOME":            f.home,
			"PATH":            f.bin,
			"XDG_CONFIG_HOME": filepath.Join(f.home, ".config"),
			"XDG_STATE_HOME":  filepath.Join(f.home, ".local", "state"),
		},
		UID:        1000,
		Stdin:      strings.NewReader(""),
		Stdout:     f.out,
		Stderr:     f.errb,
		Self:       filepath.Join(root, "claude-profile"),
		ProcRoot:   filepath.Join(root, "proc"),
		CgroupRoot: filepath.Join(root, "cgroup"),
		Exec: func(path string, argv, env []string) error {
			f.execs = append(f.execs, execCall{path, argv, env})
			return errExecRecorded
		},
		Run: func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
			// The picker's loaders run programs from several goroutines.
			f.runMu.Lock()
			defer f.runMu.Unlock()
			f.runs = append(f.runs, argv)
			return f.ran(argv, stdout)
		},
		RunIn: func(ctx context.Context, dir string, argv, env []string, stdout, stderr io.Writer) error {
			f.runMu.Lock()
			defer f.runMu.Unlock()
			f.runs = append(f.runs, argv)
			return f.ran(argv, stdout)
		},
		RunDetached: func(argv, env []string) error {
			f.runMu.Lock()
			defer f.runMu.Unlock()
			f.detached = append(f.detached, argv)
			return nil
		},
		Hostname: func() string { return "testhost" },
		LookPath: func(name string) (string, error) { return "/usr/bin/" + name, nil },
		// Stdin is not a terminal, as under go test: see pickerRun.
		StdinTTY:  func() bool { return false },
		StdoutTTY: func() bool { return false },
		StderrTTY: func() bool { return false },
		OpenTTY: func() (io.ReadCloser, error) {
			if f.tty == "" {
				return nil, errors.New("no terminal")
			}
			return io.NopCloser(strings.NewReader(f.tty)), nil
		},
		Chdir:    func(dir string) error { f.chdirs = append(f.chdirs, dir); return nil },
		CheckTmp: func(string, int) error { return nil },
	}
	return f
}

// ran prints what a program run through Deps.Run or Deps.RunIn prints,
// from runOut.
func (f *fixture) ran(argv []string, stdout io.Writer) error {
	line := strings.Join(argv, " ")
	for prefix, out := range f.runOut {
		if strings.HasPrefix(line, prefix) && stdout != nil {
			io.WriteString(stdout, out)
		}
	}
	return nil
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names
}

func (f *fixture) write(path, body string, mode fs.FileMode) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		f.t.Fatal(err)
	}
}

// profile creates a logged-in profile ("" email: logged out).
func (f *fixture) profile(name, email string) string {
	f.t.Helper()
	body := `{}`
	if email != "" {
		body = `{"oauthAccount": {"emailAddress": "` + email + `"}}`
	}
	if name == "default" {
		dir := filepath.Join(f.home, ".claude")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			f.t.Fatal(err)
		}
		f.write(filepath.Join(f.home, ".claude.json"), body, 0o644)
		return dir
	}
	dir := filepath.Join(f.home, ".claude-"+name)
	f.write(filepath.Join(dir, ".claude.json"), body, 0o644)
	return dir
}

func (f *fixture) config(body string) {
	f.t.Helper()
	f.write(filepath.Join(f.home, ".config", "claude-profile", "config.local.json"), body, 0o644)
}

// layerPath is the path of a file in the config directory, given relative to
// it.
func (f *fixture) layerPath(path string) string {
	return filepath.Join(f.home, ".config", "claude-profile", path)
}

// layer writes a file under the config directory: a settings file a profile
// lists, say.
func (f *fixture) layer(path, body string) {
	f.t.Helper()
	f.write(f.layerPath(path), body, 0o644)
}

func (f *fixture) run(argv0 string, args ...string) int {
	f.t.Helper()
	f.out.Reset()
	f.errb.Reset()
	return RunMultiCall(argv0, args, f.d)
}
