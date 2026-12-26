package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// opened are the files xdg-open was run on. It is started in a session of
// its own (RunDetached): a browser it starts is not ended by the Ctrl-C
// that ends monitor --serve, and through Run it would be.
func opened(f *fixture) []string {
	f.runMu.Lock()
	defer f.runMu.Unlock()
	for _, argv := range f.runs {
		if len(argv) > 0 && filepath.Base(argv[0]) == "xdg-open" {
			f.t.Errorf("xdg-open was run in claude-profile's own process group: %q", argv)
		}
	}
	var out []string
	for _, argv := range f.detached {
		if len(argv) > 0 && filepath.Base(argv[0]) == "xdg-open" {
			out = append(out, strings.Join(argv[1:], " "))
		}
	}
	return out
}

// monitor --html writes one reading as a page that only its user can
// read, says where, and opens it in the browser.
func TestMonitorHTMLWritesAndOpens(t *testing.T) {
	f := monitorWorld(t)
	if code := f.run("claude-profile", "monitor", "--html"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	path := filepath.Join(f.home, ".local", "state", "claude-profile", "monitor.html")
	if f.out.String() != path+"\n" {
		t.Errorf("stdout is %q, want the path %q", f.out, path)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("the page's mode is %v", fi.Mode().Perm())
	}
	data, _ := os.ReadFile(path)
	for _, want := range []string{"<!DOCTYPE html>", "running-one", "b@example.com", "1.0G/8.0G", "opus-5-5", ">0%<", "claude monitor: 1 running, 1 busy"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("the page has no %q", want)
		}
	}
	if strings.Contains(string(data), `fetch("table"`) {
		t.Error("the one-shot page fetches")
	}
	if got := opened(f); len(got) != 1 || got[0] != path {
		t.Errorf("xdg-open was run on %q", got)
	}
	if names := dirNames(t, filepath.Dir(path)); len(names) != 1 {
		t.Errorf("left beside the page: %q", names)
	}
	// Again: the page is replaced, not refused.
	if code := f.run("claude-profile", "monitor", "--html", "--sample", "0"); code != exitOK {
		t.Fatalf("a second time: exit %d: %s", code, f.errb)
	}
}

// The columns are the ones the screen was left with.
func TestMonitorHTMLColumns(t *testing.T) {
	f := monitorWorld(t)
	if err := saveMonitorColumns(monitorStatePath(f.d.Env, f.home), monitorColumns{Columns: []string{"model", "state"}, Hidden: []string{"state", "cpu"}}); err != nil {
		t.Fatal(err)
	}
	if code := f.run("claude-profile", "monitor", "--html", "--output", "-"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	out := f.out.String()
	if strings.Contains(out, ">STATE<") || strings.Contains(out, ">CPU<") || !strings.Contains(out, ">MODEL<") || strings.Index(out, ">MODEL<") > strings.Index(out, ">MEM/MAX<") {
		t.Errorf("the remembered columns are not the page's")
	}
}

func TestMonitorHTMLNoOpen(t *testing.T) {
	f := monitorWorld(t)
	if code := f.run("claude-profile", "monitor", "--html", "--no-open"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got := opened(f); len(got) != 0 {
		t.Errorf("xdg-open was run on %q", got)
	}
	if _, err := os.Stat(strings.TrimSpace(f.out.String())); err != nil {
		t.Errorf("the page printed is not there: %v", err)
	}
}

// --output - is the page on standard output: nothing is written or opened.
func TestMonitorHTMLOutputStdout(t *testing.T) {
	f := monitorWorld(t)
	if code := f.run("claude-profile", "monitor", "--html", "--output", "-"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if !strings.HasPrefix(f.out.String(), "<!DOCTYPE html>") || !strings.Contains(f.out.String(), "running-one") {
		t.Errorf("stdout is not the page: %.200s", f.out)
	}
	if got := opened(f); len(got) != 0 {
		t.Errorf("xdg-open was run on %q", got)
	}
	if _, err := os.Stat(filepath.Join(f.home, ".local", "state", "claude-profile", "monitor.html")); err == nil {
		t.Error("a file was written too")
	}
}

func TestMonitorHTMLOutputFile(t *testing.T) {
	f := monitorWorld(t)
	path := filepath.Join(f.root, "pages", "m.html")
	if code := f.run("claude-profile", "monitor", "--html", "--output", path); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "running-one") {
		t.Fatalf("the page at --output: %v", err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("its mode is %v", fi.Mode().Perm())
	}
	if got := opened(f); len(got) != 1 || got[0] != path || f.out.String() != path+"\n" {
		t.Errorf("opened %q, printed %q", got, f.out)
	}
}

// Without xdg-open, or with one that fails, the page is still written and
// said: only the opening is missing, and that is said too.
func TestMonitorHTMLOpenFails(t *testing.T) {
	for name, breakIt := range map[string]func(f *fixture){
		"missing": func(f *fixture) {
			f.d.LookPath = func(name string) (string, error) { return "", errors.New("not found") }
		},
		"fails": func(f *fixture) {
			f.d.RunDetached = func(argv, env []string) error { return errors.New("exit status 3") }
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := monitorWorld(t)
			breakIt(f)
			if code := f.run("claude-profile", "monitor", "--html"); code != exitOK {
				t.Fatalf("exit %d: %s", code, f.errb)
			}
			path := strings.TrimSpace(f.out.String())
			if _, err := os.Stat(path); err != nil {
				t.Errorf("the page is not written: %v", err)
			}
			if !strings.Contains(f.errb.String(), "not opened") {
				t.Errorf("stderr does not say the page was not opened: %q", f.errb)
			}
		})
	}
}

func TestMonitorHTMLUsage(t *testing.T) {
	f := monitorWorld(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"monitor", "--html", "--once"}, "give one"},
		{[]string{"monitor", "--html", "--json"}, "give one"},
		{[]string{"monitor", "--html", "--serve"}, "give one"},
		{[]string{"monitor", "--serve", "--json"}, "give one"},
		{[]string{"monitor", "--once", "--output", "x.html"}, "--output goes with --html"},
		{[]string{"monitor", "--output", "x.html"}, "--output goes with --html"},
		{[]string{"monitor", "--html", "--listen", "127.0.0.1:0"}, "--listen goes with --serve"},
		{[]string{"monitor", "--json", "--no-open"}, "--no-open goes with --html or --serve"},
		{[]string{"monitor", "--no-open"}, "--no-open goes with --html or --serve"},
		{[]string{"monitor", "--serve", "--sample", "2s"}, "--sample does not go with --serve"},
		{[]string{"monitor", "--html", "--sample", "-1s"}, "--sample must not be negative"},
	} {
		if code := f.run("claude-profile", tc.args...); code != exitUsage || !strings.Contains(f.errb.String(), tc.want) {
			t.Errorf("%v: exit %d, stderr %q", tc.args, code, f.errb)
		}
		if got := opened(f); len(got) != 0 {
			t.Errorf("%v: xdg-open was run on %q", tc.args, got)
		}
	}
}
