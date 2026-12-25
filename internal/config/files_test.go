package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/layers"
)

// configFiles writes the named files into a fresh configuration directory
// and gives the local file's path and the home folder.
func configFiles(t *testing.T, files map[string]string) (path, home string) {
	t.Helper()
	home = t.TempDir()
	path = Path(nil, home)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(filepath.Dir(path), name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return path, home
}

func mustLoad(t *testing.T, files map[string]string) *File {
	t.Helper()
	path, home := configFiles(t, files)
	f, err := Load(path, home)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestPathIsTheLocalFile(t *testing.T) {
	for env, want := range map[string]string{
		"":     "/h/.config/claude-profile/config.local.json",
		"/xdg": "/xdg/claude-profile/config.local.json",
	} {
		vars := map[string]string{"XDG_CONFIG_HOME": env}
		if got := Path(vars, "/h"); got != want {
			t.Errorf("Path = %q, want %q", got, want)
		}
		if got := Dir(vars, "/h"); got != filepath.Dir(want) {
			t.Errorf("Dir = %q, want %q", got, filepath.Dir(want))
		}
	}
}

func TestLoadNoFilesIsDefaults(t *testing.T) {
	path, home := configFiles(t, nil)
	f, err := Load(path, home)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.SessionLimits, DefaultSessionLimits()) || f.TmpDir != Expand(home, DefaultTmpDir) ||
		f.LinkDir != Expand(home, DefaultLinkDir) || f.Display.Mode != DisplayAuto || len(f.Accounts) != 0 {
		t.Errorf("not the defaults: %+v", f)
	}
	if f.Dir != filepath.Dir(path) || f.OldFile != "" {
		t.Errorf("Dir %q, OldFile %q", f.Dir, f.OldFile)
	}
}

func TestLoadMergesBaseHostLocal(t *testing.T) {
	f := mustLoad(t, map[string]string{
		BaseFile: `{"_comment": "base", "session_limits": {"MemoryMax": "8G", "TasksMax": "100"}, "ignore_profiles": ["a"],
			"profiles": {"work": {"account": "w@example.com"}},
			"accounts": ["a@example.com", {"email": "b@example.com", "color": {"light": "#eb6834", "dark": "#f07a4a", "xterm": 208}}]}`,
		HostFile: `{"session_limits": {"MemoryMax": "32G"}, "ignore_profiles": ["b", "a"]}`,
		LocalFile: `{"_comment": "local", "profiles": {"work": {"chromes": ["x"]}}, "chromes": {"x": {"account": "w@example.com"}},
			"accounts": [{"email": "B@example.com", "color": {"light": "#1f6feb", "dark": "#58a6ff", "xterm": 33}}]}`,
	})
	if f.SessionLimits["MemoryMax"] != "32G" || f.SessionLimits["TasksMax"] != "100" {
		t.Errorf("session_limits = %v", f.SessionLimits)
	}
	if !reflect.DeepEqual(f.IgnoreProfiles, []string{"a", "b"}) {
		t.Errorf("ignore_profiles = %v", f.IgnoreProfiles)
	}
	if p := f.Profiles["work"]; p.Account != "w@example.com" || !reflect.DeepEqual(p.Chromes, []string{"x"}) {
		t.Errorf("profiles.work = %+v", p)
	}
	if got := f.AccountEmails(); !reflect.DeepEqual(got, []string{"a@example.com", "B@example.com"}) {
		t.Errorf("accounts = %v", got)
	}
	if c, _ := f.ColourFor("b@example.com"); c.Xterm != 33 {
		t.Errorf("the colour of b = %+v, want the local one", c)
	}
}

func TestLoadMergeRules(t *testing.T) {
	f := mustLoad(t, map[string]string{
		BaseFile: `{"Profiles": {"p": {"chromes": ["x", "y"], "slice_limits": {"MemoryMax": "1G"}}},
			"chromes": {"x": {"account": "w@example.com"}, "y": {"account": "w@example.com"}},
			"configs": {"c": {"from": "clean", "plugins": ["a@m", "b@m"], "trusted_folders": ["~/a"], "links": {"skills/a": "~/a"}}},
			"extra_profiles": {"one": "~/one"}, "display": {"Mode": "vnc", "limits": {"MemoryMax": "1G"}}, "tmp_dir": "/base"}`,
		HostFile: `{"profiles": {"p": {"slice_limits": {"TasksMax": "5"}}},
			"configs": {"c": {"plugins": ["c@m", "a@m"], "trusted_folders": ["~/b"], "links": {"skills/b": "~/b"}}},
			"extra_profiles": {"two": "~/two"}, "display": {"mode": "auto", "limits": {"TasksMax": "5"}}}`,
		LocalFile: `{"profiles": {"p": {"Chromes": ["y"]}}, "tmp_dir": "/local"}`,
	})
	p, c := f.Profiles["p"], f.Configs["c"]
	for what, pair := range map[string][2]any{
		"profiles.p.chromes":        {p.Chromes, []string{"y"}},
		"profiles.p.slice_limits":   {p.SliceLimits, Limits{"MemoryMax": "1G", "TasksMax": "5"}},
		"configs.c.from":            {c.From, "clean"},
		"configs.c.plugins":         {c.Plugins, []string{"a@m", "b@m", "c@m"}},
		"configs.c.trusted_folders": {len(c.TrustedFolders), 2},
		"configs.c.links":           {len(c.Links), 2},
		"extra_profiles":            {len(f.ExtraProfiles), 2},
		"display.mode":              {f.Display.Mode, DisplayAuto},
		"display.limits":            {f.Display.Limits, Limits{"MemoryMax": "1G", "TasksMax": "5"}},
		"tmp_dir":                   {f.TmpDir, "/local"},
	} {
		if !reflect.DeepEqual(pair[0], pair[1]) {
			t.Errorf("%s = %v, want %v", what, pair[0], pair[1])
		}
	}
}

func TestLoadErrorNamesTheFile(t *testing.T) {
	for name, tc := range map[string]struct {
		files map[string]string
		file  string
		want  string
	}{
		"unknown key": {map[string]string{HostFile: `{"nope": 1}`, LocalFile: `{}`}, HostFile, `unknown field "nope"`},
		"not JSON":    {map[string]string{BaseFile: `{`, LocalFile: `{}`}, BaseFile, "not a JSON object"},
		"bad value":   {map[string]string{BaseFile: `{}`, HostFile: `{"session_limits": {"Nope": "1"}}`, LocalFile: `{}`}, HostFile, `"Nope" is not one of`},
		"twice in one file": {map[string]string{HostFile: `{"accounts": ["a@example.com", "A@example.com"]}`, LocalFile: `{}`},
			HostFile, "list each account once"},
		"two cases of a key": {map[string]string{LocalFile: `{"tmp_dir": "/a", "Tmp_Dir": "/b"}`}, LocalFile, "twice"},
	} {
		t.Run(name, func(t *testing.T) {
			path, home := configFiles(t, tc.files)
			_, err := Load(path, home)
			want := filepath.Join(filepath.Dir(path), tc.file) + ": "
			if err == nil || !strings.HasPrefix(err.Error(), want) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to start %q and have %q", err, want, tc.want)
			}
		})
	}
}

func TestLoadBrokenLinkIsAnError(t *testing.T) {
	for _, name := range []string{BaseFile, HostFile, LocalFile} {
		path, home := configFiles(t, nil)
		if err := os.Symlink("nowhere", filepath.Join(filepath.Dir(path), name)); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path, home); !errors.Is(err, layers.ErrBrokenLink) || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestLoadDoesNotReadConfigJSON(t *testing.T) {
	old := `{"accounts": ["a@example.com"]}`
	for _, files := range []map[string]string{
		{OldFile: old},
		{OldFile: old, LocalFile: `{}`},
		{OldFile: "not JSON"},
	} {
		path, home := configFiles(t, files)
		f, err := Load(path, home)
		if err != nil {
			t.Fatal(err)
		}
		if len(f.Accounts) != 0 || f.OldFile != filepath.Join(filepath.Dir(path), OldFile) {
			t.Errorf("accounts %v, OldFile %q", f.Accounts, f.OldFile)
		}
	}
}
