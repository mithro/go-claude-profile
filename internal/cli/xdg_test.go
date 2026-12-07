package cli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// relativeConfigHome is a fixture run from an empty directory with
// XDG_CONFIG_HOME set to a relative path, and a Chdir that really changes
// directory (the session's directory is where a relative path would then
// lead). It returns the directory the program is run from.
func relativeConfigHome(t *testing.T, f *fixture) string {
	t.Helper()
	from := filepath.Join(f.root, "from")
	if err := os.MkdirAll(from, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(from) // restores the directory when the test ends
	f.d.Chdir = func(dir string) error { f.chdirs = append(f.chdirs, dir); return os.Chdir(dir) }
	f.d.Env["XDG_CONFIG_HOME"] = "relcfg"
	return from
}

// A relative XDG_CONFIG_HOME is ignored: a resume, which changes to the
// session's directory before it brings the slice units up to date, writes
// them under the home directory, where systemd reads them, and no unit
// file in the project the session is started in.
func TestARelativeXDGConfigHomeIsIgnoredForTheSliceUnits(t *testing.T) {
	f := rememberFixture(t)
	session := filepath.Join(f.root, "src", "past")
	if err := os.MkdirAll(session, 0o755); err != nil {
		t.Fatal(err)
	}
	from := relativeConfigHome(t, f)
	f.terminalRun("claude-profile", "resume", sidPast)
	if len(f.execs) != 1 {
		t.Fatalf("execs = %+v; stderr %s", f.execs, f.errb)
	}
	if !slices.Equal(f.chdirs, []string{session}) {
		t.Fatalf("chdirs = %q, want the session's directory", f.chdirs)
	}
	for _, unit := range []string{"claude.slice", "claude-work.slice"} {
		if _, err := os.Stat(filepath.Join(f.home, ".config", "systemd", "user", unit)); err != nil {
			t.Errorf("%s under the home directory: %v; stderr %s", unit, err, f.errb)
		}
	}
	for _, dir := range []string{session, from} {
		if names := dirNames(t, dir); len(names) != 0 {
			t.Errorf("%s holds %q, want nothing", dir, names)
		}
	}
}

// With a relative XDG_CONFIG_HOME the configuration file is the one under
// the home directory, not one looked for below the current directory.
func TestARelativeXDGConfigHomeIsIgnoredForTheConfigFile(t *testing.T) {
	f := rememberFixture(t)
	f.config(`{"profiles": {"work": {"session_limits": {"TasksMax": "77"}}}}`)
	from := relativeConfigHome(t, f)
	f.run("claude-profile", "run", "--profile", "work")
	if len(f.execs) != 1 {
		t.Fatalf("execs = %+v; stderr %s", f.execs, f.errb)
	}
	if argv := f.execs[0].argv; !slices.Contains(argv, "TasksMax=77") {
		t.Errorf("argv = %q, want the limit config.json sets for work", argv)
	}
	if names := dirNames(t, from); len(names) != 0 {
		t.Errorf("%s holds %q, want nothing", from, names)
	}
}

// setup install with a relative XDG_CONFIG_HOME writes the tmpfiles.d rule
// and the units under the home directory.
func TestARelativeXDGConfigHomeIsIgnoredBySetup(t *testing.T) {
	f := bareFixture(t)
	from := relativeConfigHome(t, f)
	if code := f.run("claude-profile", "setup", "install"); code != 0 {
		t.Fatalf("setup install = %d; stderr %s", code, f.errb)
	}
	for _, p := range []string{"user-tmpfiles.d/claude-profile.conf", "systemd/user/claude.slice"} {
		if _, err := os.Stat(filepath.Join(f.home, ".config", p)); err != nil {
			t.Errorf("%s under the home directory: %v", p, err)
		}
	}
	if names := dirNames(t, from); len(names) != 0 {
		t.Errorf("%s holds %q, want nothing", from, names)
	}
}
