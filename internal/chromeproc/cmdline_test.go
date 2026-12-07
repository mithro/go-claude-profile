package chromeproc

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseCmdline(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		browser bool
		spaced  bool
		opts    map[string]string
	}{
		{"NUL separated browser",
			"/opt/x/chrome\x00--user-data-dir=/a/b\x00--remote-debugging-port=0\x00about:blank\x00",
			true, false, map[string]string{"--user-data-dir": "/a/b", "--remote-debugging-port": "0"}},
		{"space separated: a value keeps its spaces and swallows a trailing URL",
			"/opt/x/chrome --user-data-dir=/a/my dir about:blank --no-first-run --remote-debugging-port=9222 about:blank",
			true, true, map[string]string{"--user-data-dir": "/a/my dir about:blank", "--remote-debugging-port": "9222"}},
		{"child process", "/opt/x/chrome --type=renderer --user-data-dir=/a/b",
			false, true, map[string]string{"--type": "renderer", "--user-data-dir": "/a/b"}},
		{"no options", "/opt/x/chrome\x00", true, true, map[string]string{}},
		{"NUL separated, URL after --user-data-dir",
			"/opt/x/chrome\x00--user-data-dir=/a/b\x00https://example.invalid/\x00",
			true, false, map[string]string{"--user-data-dir": "/a/b"}},
		{"relative --user-data-dir is left as it is", "/opt/x/chrome\x00--user-data-dir=rel/p\x00",
			true, false, map[string]string{"--user-data-dir": "rel/p"}},
		{"port cut to its digits", "/opt/x/chrome --remote-debugging-port=9222 about:blank",
			true, true, map[string]string{"--remote-debugging-port": "9222"}},
		{"runs of spaces before an option", "/opt/x/chrome   --a=1    --b=2 x",
			true, true, map[string]string{"--a": "1", "--b": "2 x"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseCmdline(tc.raw)
			if got.Browser != tc.browser || got.Spaced != tc.spaced || !reflect.DeepEqual(got.Opts, tc.opts) {
				t.Errorf("got %+v, want %v %v %q", got, tc.browser, tc.spaced, tc.opts)
			}
		})
	}
}

func TestResolveUserDataDir(t *testing.T) {
	spaced := filepath.Join(t.TempDir(), "my dir")
	if err := os.MkdirAll(spaced, 0o755); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, raw, cwd, want string
	}{
		{"space separated, path with spaces, trailing URL",
			"/opt/x/chrome --user-data-dir=" + spaced + " --no-first-run about:blank", "", spaced},
		{"space separated, URL straight after --user-data-dir",
			"/opt/x/chrome --user-data-dir=" + spaced + " https://example.invalid/a b --no-first-run", "", spaced},
		{"space separated, missing dir keeps the whole value",
			"/opt/x/chrome --user-data-dir=/nonexistent/a b", "", "/nonexistent/a b"},
		{"NUL separated is never cut", "/opt/x/chrome\x00--user-data-dir=" + spaced + " x\x00", "", spaced + " x"},
		{"relative --user-data-dir is taken from the browser's cwd",
			"/opt/x/chrome\x00--user-data-dir=rel/p\x00", "/base", "/base/rel/p"},
		{"relative, no cwd: stays relative", "/opt/x/chrome\x00--user-data-dir=rel/p\x00", "", "rel/p"},
		{"no --user-data-dir", "/opt/x/chrome\x00", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveUserDataDir(ParseCmdline(tc.raw), tc.cwd); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// A command line of 128 KiB of space separated words: parsing and resolving
// it is linear, with a bounded number of directory checks and allocations.
func TestResolveUserDataDirBounded(t *testing.T) {
	dir := t.TempDir()
	raw := "/opt/x/chrome --user-data-dir=" + dir + strings.Repeat(" b", 64<<10)
	if len(raw) < 128<<10 {
		t.Fatalf("only %d bytes", len(raw))
	}
	start := time.Now()
	checks := 0
	isDir := func(p string) bool {
		checks++
		return isDirectory(p)
	}
	c := ParseCmdline(raw)
	if got := resolveUserDataDir(c.Opts["--user-data-dir"], c.Spaced, "", isDir); got != c.Opts["--user-data-dir"] {
		t.Errorf("got %d bytes, want the whole value", len(got))
	}
	if checks > maxCandidates {
		t.Errorf("%d directory checks", checks)
	}
	allocs := testing.AllocsPerRun(5, func() {
		c := ParseCmdline(raw)
		ResolveUserDataDir(c, "")
	})
	if allocs > 1000 {
		t.Errorf("%v allocations", allocs)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %v", d)
	}
	// A directory a few words back is found; one more than maxCandidates
	// words back is not looked for.
	near := ParseCmdline("/opt/x/chrome --user-data-dir=" + dir + strings.Repeat(" b", 10))
	if got := ResolveUserDataDir(near, ""); got != dir {
		t.Errorf("near: got %q", got)
	}
	far := "/opt/x/chrome --user-data-dir=" + dir + strings.Repeat(" b", maxCandidates+1)
	c = ParseCmdline(far)
	if got := ResolveUserDataDir(c, ""); got != c.Opts["--user-data-dir"] {
		t.Errorf("far: got %d bytes", len(got))
	}
}

func TestDefaultUserDataDir(t *testing.T) {
	home, configHome := "/h", "/h/.config"
	snap := "/snap/chromium/1/usr/lib/chromium-browser/chrome"
	tests := []struct {
		name string
		exe  string
		env  map[string]string
		want string
	}{
		{"chrome, empty environment: this tool's config home", "/opt/google/chrome/chrome", nil, "/h/.config/google-chrome"},
		{"chrome, XDG_CONFIG_HOME", "/opt/google/chrome/chrome", map[string]string{"XDG_CONFIG_HOME": "/x"}, "/x/google-chrome"},
		{"chrome, HOME", "/opt/google/chrome/chrome", map[string]string{"HOME": "/o"}, "/o/.config/google-chrome"},
		// The deliberate exception to xdg.Dir: the browser's own relative
		// XDG_CONFIG_HOME is used as it is, as Chrome uses it.
		{"chrome, relative XDG_CONFIG_HOME", "/opt/google/chrome/chrome", map[string]string{"XDG_CONFIG_HOME": "rel", "HOME": "/o"}, "rel/google-chrome"},
		{"beta", "/opt/google/chrome-beta/chrome", nil, "/h/.config/google-chrome-beta"},
		{"chromium", "/usr/lib/chromium/chromium", nil, "/h/.config/chromium"},
		{"snap common", snap, map[string]string{"HOME": "/h/snap/chromium/1", "SNAP_USER_COMMON": "/h/snap/chromium/common"}, "/h/snap/chromium/common/chromium"},
		{"snap real home", snap, map[string]string{"HOME": "/h/snap/chromium/1", "SNAP_REAL_HOME": "/h"}, "/h/snap/chromium/common/chromium"},
		{"snap, nothing set", snap, nil, "/h/snap/chromium/common/chromium"},
		{"unknown", "/opt/other/chrome", nil, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := DefaultUserDataDir(tc.exe, tc.env, home, configHome); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
