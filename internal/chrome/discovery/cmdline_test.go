package discovery

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseCmdline(t *testing.T) {
	spaced := filepath.Join(t.TempDir(), "my dir")
	if err := os.MkdirAll(spaced, 0o755); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		raw     string
		cwd     string
		browser bool
		opts    map[string]string
	}{
		{"NUL separated browser",
			"/opt/x/chrome\x00--user-data-dir=/a/b\x00--remote-debugging-port=0\x00about:blank\x00", "",
			true, map[string]string{"--user-data-dir": "/a/b", "--remote-debugging-port": "0"}},
		{"space separated, path with spaces, trailing URL",
			"/opt/x/chrome --user-data-dir=" + spaced + " --no-first-run --remote-debugging-port=9222 about:blank", "",
			true, map[string]string{"--user-data-dir": spaced, "--remote-debugging-port": "9222"}},
		{"space separated, URL straight after --user-data-dir",
			"/opt/x/chrome --user-data-dir=" + spaced + " https://example.invalid/a b --no-first-run", "",
			true, map[string]string{"--user-data-dir": spaced}},
		{"space separated, missing dir keeps the whole value",
			"/opt/x/chrome --user-data-dir=/nonexistent/a b", "",
			true, map[string]string{"--user-data-dir": "/nonexistent/a b"}},
		{"child process", "/opt/x/chrome --type=renderer --user-data-dir=/a/b", "",
			false, map[string]string{"--type": "renderer", "--user-data-dir": "/a/b"}},
		{"no options", "/opt/x/chrome\x00", "", true, map[string]string{}},
		{"NUL separated, URL after --user-data-dir",
			"/opt/x/chrome\x00--user-data-dir=/a/b\x00https://example.invalid/\x00", "",
			true, map[string]string{"--user-data-dir": "/a/b"}},
		{"relative --user-data-dir is taken from the cwd",
			"/opt/x/chrome\x00--user-data-dir=rel/p\x00", "/base",
			true, map[string]string{"--user-data-dir": "/base/rel/p"}},
		{"port cut to its digits", "/opt/x/chrome --remote-debugging-port=9222 about:blank", "",
			true, map[string]string{"--remote-debugging-port": "9222"}},
		{"password store flag cut at a space", "/opt/x/chrome --password-store=basic https://example.invalid/", "",
			true, map[string]string{"--password-store": "basic https://example.invalid/"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			browser, opts := ParseCmdline(tc.raw, tc.cwd)
			if browser != tc.browser || !reflect.DeepEqual(opts, tc.opts) {
				t.Errorf("got %v %q, want %v %q", browser, opts, tc.browser, tc.opts)
			}
		})
	}
}

func TestDefaultUserDataDir(t *testing.T) {
	r := Roots{Home: "/h", ConfigHome: "/h/.config"}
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
		{"beta", "/opt/google/chrome-beta/chrome", nil, "/h/.config/google-chrome-beta"},
		{"chromium", "/usr/lib/chromium/chromium", nil, "/h/.config/chromium"},
		{"snap common", snap, map[string]string{"HOME": "/h/snap/chromium/1", "SNAP_USER_COMMON": "/h/snap/chromium/common"}, "/h/snap/chromium/common/chromium"},
		{"snap real home", snap, map[string]string{"HOME": "/h/snap/chromium/1", "SNAP_REAL_HOME": "/h"}, "/h/snap/chromium/common/chromium"},
		{"snap, nothing set", snap, nil, "/h/snap/chromium/common/chromium"},
		{"unknown", "/opt/other/chrome", nil, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := DefaultUserDataDir(tc.exe, tc.env, r); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
