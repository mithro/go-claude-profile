package launch

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/usage"
)

func base() Request {
	return Request{
		Env:        map[string]string{"HOME": "/home/u", "PATH": "/usr/bin", "CLAUDE_CONFIG_DIR": "/inherited"},
		Profile:    profile.Profile{Name: "west-corp", Dir: "/home/u/.claude-west-corp", Account: "w@example.com"},
		Args:       []string{"--resume", "abc"},
		Claude:     "/usr/bin/claude",
		SystemdRun: "/usr/bin/systemd-run",
		TmpDir:     "/home/u/.claude-tmp",
		Limits:     config.Limits{"TasksMax": "4096", "MemoryMax": "8G"},
	}
}

func envOf(p Plan) map[string]string {
	m := map[string]string{}
	for _, kv := range p.Env {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	return m
}

func TestBuildScope(t *testing.T) {
	plan, err := Build(base())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/usr/bin/systemd-run", "--user", "--scope", "--collect", "--quiet", "--same-dir",
		`--slice=claude-west\x2dcorp.slice`, "--description=Claude west-corp",
		"-p", "MemoryMax=8G", "-p", "TasksMax=4096", "--", "/usr/bin/claude", "--resume", "abc"}
	if !reflect.DeepEqual(plan.Argv, want) {
		t.Errorf("Argv:\n got %q\nwant %q", plan.Argv, want)
	}
	env := envOf(plan)
	for k, v := range map[string]string{
		"CLAUDE_CONFIG_DIR":  "/home/u/.claude-west-corp",
		"CLAUDE_PROFILE":     "west-corp",
		"CLAUDE_CODE_TMPDIR": "/home/u/.claude-tmp",
		"TMPDIR":             "/home/u/.claude-tmp",
		"PATH":               "/usr/bin",
		"HOME":               "/home/u",
	} {
		if env[k] != v {
			t.Errorf("env %s = %q, want %q", k, env[k], v)
		}
	}
	if len(plan.Warnings) != 0 {
		t.Errorf("Warnings = %q", plan.Warnings)
	}
}

func TestBuildDefaultProfileUnsetsConfigDir(t *testing.T) {
	r := base()
	r.Profile = profile.Profile{Name: "default", Dir: "/home/u/.claude", Default: true}
	plan, err := Build(r)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := envOf(plan)["CLAUDE_CONFIG_DIR"]; ok {
		t.Errorf("CLAUDE_CONFIG_DIR = %q, want it unset", v)
	}
}

func TestBuildConfig(t *testing.T) {
	r := base()
	r.Env["CLAUDE_CODE_SUBAGENT_MODEL"] = "haiku"
	r.ConfigName = "claude-ac-coordinator"
	r.Config = &config.Config{
		Profile:     "west-corp",
		Args:        []string{"--model", "fable", "--name", "ac-coord"},
		Env:         map[string]string{"AC_SESSION": "ac-coord"},
		EnvDefault:  map[string]string{"CLAUDE_CODE_SUBAGENT_MODEL": "opus", "OTHER": "x"},
		PathPrepend: []string{"/home/u/wrappers"},
	}
	plan, err := Build(r)
	if err != nil {
		t.Fatal(err)
	}
	tail := plan.Argv[len(plan.Argv)-7:]
	if want := []string{"/usr/bin/claude", "--model", "fable", "--name", "ac-coord", "--resume", "abc"}; !reflect.DeepEqual(tail, want) {
		t.Errorf("claude argv = %q, want %q", tail, want)
	}
	if !strings.Contains(strings.Join(plan.Argv, " "), "--description=Claude west-corp [claude-ac-coordinator]") {
		t.Errorf("description missing from %q", plan.Argv)
	}
	env := envOf(plan)
	if env["AC_SESSION"] != "ac-coord" || env["CLAUDE_CODE_SUBAGENT_MODEL"] != "haiku" || env["OTHER"] != "x" {
		t.Errorf("env = %v", env)
	}
	if env["PATH"] != "/home/u/wrappers:/usr/bin" {
		t.Errorf("PATH = %q", env["PATH"])
	}
}

func TestBuildNameArg(t *testing.T) {
	cfg := &config.Config{Profile: "west-corp", NameArg: &config.NameArg{Env: "AC_SESSION", Prefix: "ac-"}}

	r := base()
	r.Config, r.ConfigName, r.Args = cfg, "claude-ac", []string{"issues", "--model", "opus"}
	plan, err := Build(r)
	if err != nil {
		t.Fatal(err)
	}
	tail := plan.Argv[len(plan.Argv)-5:]
	if want := []string{"/usr/bin/claude", "--name", "ac-issues", "--model", "opus"}; !reflect.DeepEqual(tail, want) {
		t.Errorf("argv = %q, want %q", tail, want)
	}
	if got := envOf(plan)["AC_SESSION"]; got != "ac-issues" {
		t.Errorf("AC_SESSION = %q", got)
	}

	r = base()
	r.Config, r.ConfigName, r.Args = cfg, "claude-ac", []string{"--resume", "abc"}
	r.Env["AC_SESSION"] = "ac-already"
	plan, err = Build(r)
	if err != nil {
		t.Fatal(err)
	}
	if tail := plan.Argv[len(plan.Argv)-3:]; !reflect.DeepEqual(tail, []string{"/usr/bin/claude", "--resume", "abc"}) {
		t.Errorf("argv with AC_SESSION set = %q", tail)
	}

	r = base()
	r.Config, r.ConfigName, r.Args = cfg, "claude-ac", []string{"--model", "opus"}
	if _, err := Build(r); !usage.Is(err) || !strings.Contains(err.Error(), "claude-ac needs a NAME") {
		t.Errorf("missing NAME: err = %v", err)
	}
}

func TestBuildRequireEnv(t *testing.T) {
	r := base()
	r.Config, r.ConfigName = &config.Config{Profile: "x", RequireEnv: []string{"BL_SESSION"}}, "claude-bl"
	if _, err := Build(r); !usage.Is(err) || !strings.Contains(err.Error(), "BL_SESSION") {
		t.Errorf("err = %v, want a usage error naming BL_SESSION", err)
	}
	r.Env["BL_SESSION"] = "bl-a"
	if _, err := Build(r); err != nil {
		t.Errorf("with BL_SESSION set: %v", err)
	}
}

func TestBuildDirect(t *testing.T) {
	r := base()
	r.SystemdRun = ""
	plan, err := Build(r)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/usr/bin/claude", "--resume", "abc"}; !reflect.DeepEqual(plan.Argv, want) {
		t.Errorf("Argv = %q, want %q", plan.Argv, want)
	}
	if len(plan.Warnings) != 0 {
		t.Errorf("Warnings = %q", plan.Warnings)
	}
	r.Env[NoCgroupEnv] = "1"
	plan, err = Build(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Warnings) != 1 || !strings.Contains(plan.Warnings[0], "without resource limits") {
		t.Errorf("Warnings = %q", plan.Warnings)
	}
}

func TestBuildMismatchWarning(t *testing.T) {
	r := base()
	r.Profile.Expected = "other@example.com"
	plan, err := Build(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Warnings) != 1 || !strings.Contains(plan.Warnings[0], "logged in as w@example.com") {
		t.Errorf("Warnings = %q", plan.Warnings)
	}
}

func TestWantScope(t *testing.T) {
	inside := "0::/user.slice/user-1000.slice/user@1000.service/claude.slice/claude-work.slice/run-x.scope\n"
	if WantScope(map[string]string{}, inside, "work") {
		t.Error("WantScope inside the profile's slice = true")
	}
	if !WantScope(map[string]string{}, inside, "other") {
		t.Error("WantScope inside another profile's slice = false")
	}
	if WantScope(map[string]string{NoCgroupEnv: "1"}, "", "work") {
		t.Error("WantScope with the opt-out = true")
	}
}

func TestResolveClaude(t *testing.T) {
	root := t.TempDir()
	self := filepath.Join(root, "claude-profile")
	selfDir := filepath.Join(root, "a")
	realDir := filepath.Join(root, "b")
	for _, d := range []string{selfDir, realDir} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(self, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, filepath.Join(selfDir, "claude")); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(realDir, "claude")
	if err := os.WriteFile(real, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := ResolveClaude("", selfDir+":"+realDir, "", self)
	if err != nil || got != real {
		t.Errorf("ResolveClaude = %q, %v; want %q", got, err, real)
	}
	if _, err := ResolveClaude("", selfDir, "", self); err == nil {
		t.Error("ResolveClaude found only itself but returned no error")
	}
	if got, err := ResolveClaude(real, "", "", self); err != nil || got != real {
		t.Errorf("ResolveClaude(configured) = %q, %v", got, err)
	}
	if _, err := ResolveClaude(filepath.Join(root, "missing"), "", "", self); !usage.Is(err) {
		t.Errorf("ResolveClaude(missing) err = %v, want a usage error", err)
	}
}

func TestResolveClaudeRejectsConfiguredSelf(t *testing.T) {
	root := t.TempDir()
	self := filepath.Join(root, "claude-profile")
	if err := os.WriteFile(self, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "claude")
	if err := os.Symlink(self, link); err != nil {
		t.Fatal(err)
	}
	for _, configured := range []string{self, link} {
		_, err := ResolveClaude(configured, "", "", self)
		if !usage.Is(err) || !strings.Contains(err.Error(), "is claude-profile itself") {
			t.Errorf("ResolveClaude(%s) err = %v, want a usage error naming claude-profile itself", configured, err)
		}
	}
}

func TestBuildChromes(t *testing.T) {
	cases := map[string]struct {
		chromes   []string
		inherited string
		want      string
		wantSet   bool
	}{
		"list":               {[]string{"claude-example-com", "discord"}, "", "claude-example-com,discord", true},
		"one":                {[]string{"discord"}, "", "discord", true},
		"replaces inherited": {[]string{"discord"}, "other", "discord", true},
		"none":               {nil, "", "", false},
		"none, inherited":    {[]string{}, "other", "", false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := base()
			r.Chromes = tc.chromes
			if tc.inherited != "" {
				r.Env["CLAUDE_CHROMES"] = tc.inherited
			}
			plan, err := Build(r)
			if err != nil {
				t.Fatal(err)
			}
			got, ok := envOf(plan)["CLAUDE_CHROMES"]
			if ok != tc.wantSet || got != tc.want {
				t.Errorf("CLAUDE_CHROMES = %q (set %v), want %q (set %v)", got, ok, tc.want, tc.wantSet)
			}
		})
	}
}

func TestBuildConfigEnvOverridesChromes(t *testing.T) {
	cases := map[string]struct {
		chromes []string
		cfg     config.Config
		want    string
	}{
		"env wins":                  {[]string{"a"}, config.Config{Env: map[string]string{"CLAUDE_CHROMES": "b"}}, "b"},
		"env_default when none":     {nil, config.Config{EnvDefault: map[string]string{"CLAUDE_CHROMES": "b"}}, "b"},
		"env_default loses to list": {[]string{"a"}, config.Config{EnvDefault: map[string]string{"CLAUDE_CHROMES": "b"}}, "a"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := base()
			r.Chromes = tc.chromes
			r.ConfigName, r.Config = "c", &tc.cfg
			plan, err := Build(r)
			if err != nil {
				t.Fatal(err)
			}
			if got := envOf(plan)["CLAUDE_CHROMES"]; got != tc.want {
				t.Errorf("CLAUDE_CHROMES = %q, want %q", got, tc.want)
			}
		})
	}
}

// Without claude_path, the real claude is looked for as FindClaude does:
// PATH, then ~/.local/bin/claude, then ~/.claude/local/claude (a
// non-interactive ssh's PATH often lacks ~/.local/bin), passing over
// claude-profile itself under any name.
func TestResolveClaudeHomeFallbacks(t *testing.T) {
	root := t.TempDir()
	self := filepath.Join(root, "usr", "bin", "claude-profile")
	home := filepath.Join(root, "home")
	pathDir := filepath.Join(root, "linkdir")
	native := filepath.Join(home, ".local", "bin", "claude")
	npm := filepath.Join(home, ".claude", "local", "claude")
	for _, d := range []string{filepath.Dir(self), pathDir, filepath.Dir(native), filepath.Dir(npm)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{self, npm} {
		if err := os.WriteFile(f, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(self, filepath.Join(pathDir, "claude")); err != nil {
		t.Fatal(err)
	}
	if got, err := ResolveClaude("", pathDir, home, self); err != nil || got != npm {
		t.Errorf("ResolveClaude = %q, %v; want the npm install %q", got, err, npm)
	}
	if err := os.WriteFile(native, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := ResolveClaude("", pathDir, home, self); err != nil || got != native {
		t.Errorf("ResolveClaude = %q, %v; want the native install %q", got, err, native)
	}
	// ~/.local/bin/claude made a link to claude-profile is passed over.
	if err := os.Remove(native); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, native); err != nil {
		t.Fatal(err)
	}
	if got, err := ResolveClaude("", pathDir, home, self); err != nil || got != npm {
		t.Errorf("ResolveClaude = %q, %v; want %q past the link to claude-profile", got, err, npm)
	}
	if err := os.Remove(npm); err != nil {
		t.Fatal(err)
	}
	_, err := ResolveClaude("", pathDir, home, self)
	if err == nil || !strings.Contains(err.Error(), "~/.local/bin/claude") || !strings.Contains(err.Error(), "claude-profile itself") {
		t.Errorf("ResolveClaude with only claude-profile err = %v; want one saying where it looked", err)
	}
}

// A hard link to claude-profile, whatever its name, is claude-profile:
// ResolveClaude passes over it. (A copy is not recognised.)
func TestResolveClaudeSkipsHardLink(t *testing.T) {
	root := t.TempDir()
	self := filepath.Join(root, "usr", "bin", "cprof")
	bin := filepath.Join(root, "home", "bin")
	realDir := filepath.Join(root, "real")
	for _, d := range []string{filepath.Dir(self), bin, realDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	real := filepath.Join(realDir, "claude")
	for _, f := range []string{self, real} {
		if err := os.WriteFile(f, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(self, filepath.Join(bin, "claude")); err != nil {
		t.Fatal(err)
	}
	if got, err := ResolveClaude("", bin+":"+realDir, "", self); err != nil || got != real {
		t.Errorf("ResolveClaude = %q, %v; want %q past the hard link", got, err, real)
	}
	if _, err := ResolveClaude(filepath.Join(bin, "claude"), "", "", self); err == nil || !strings.Contains(err.Error(), "is claude-profile itself") {
		t.Errorf("ResolveClaude(configured hard link) err = %v, want one naming claude-profile itself", err)
	}
	_, err := ResolveClaude("", bin, "", self)
	if err == nil || err.Error() != "no claude other than claude-profile itself on PATH (set claude_path in config.json)" {
		t.Errorf("ResolveClaude with only claude-profile on PATH err = %v", err)
	}
}

// A launch from inside a config's session that chooses its own profile or
// config does not inherit what that config set: StripInherited gives back
// the environment the parent started from.
func TestStripInherited(t *testing.T) {
	cfg := &config.Config{
		Profile:     "west-corp",
		Env:         map[string]string{"FOO": "bar", "EDITOR": "vim"},
		EnvDefault:  map[string]string{"MODEL": "sonnet", "KEPT": "default"},
		PathPrepend: []string{"/w1", "/w2"},
		NameArg:     &config.NameArg{Env: "AC_SESSION", Prefix: "ac-"},
	}
	parentReq := base()
	parentReq.Env["KEPT"] = "users"
	parentReq.Env["EDITOR"] = "vim" // already the config's value: not the config's doing
	parentReq.Config, parentReq.ConfigName, parentReq.Args = cfg, "claude-ac", []string{"issues"}
	parent, err := Build(parentReq)
	if err != nil {
		t.Fatal(err)
	}
	penv := envOf(parent)
	if penv[ConfigEnv] != "claude-ac" || penv[SetEnv] == "" {
		t.Fatalf("parent %s = %q, %s = %q", ConfigEnv, penv[ConfigEnv], SetEnv, penv[SetEnv])
	}
	if strings.Contains(penv[SetEnv], "EDITOR") {
		t.Errorf("%s records EDITOR, which already had the config's value: %s", SetEnv, penv[SetEnv])
	}
	strip := func(env map[string]string) map[string]string {
		t.Helper()
		got, warning := StripInherited(env)
		if warning != "" {
			t.Errorf("warning %q", warning)
		}
		return got
	}
	child := func(env map[string]string, c *config.Config, name string, args ...string) (map[string]string, error) {
		t.Helper()
		r := base()
		r.Env, r.Config, r.ConfigName, r.Args = env, c, name, args
		p, err := Build(r)
		return envOf(p), err
	}

	t.Run("plain profile", func(t *testing.T) {
		in := maps.Clone(penv)
		env, err := child(strip(in), nil, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"FOO", "MODEL", "AC_SESSION", ConfigEnv, SetEnv} {
			if v, ok := env[k]; ok {
				t.Errorf("%s = %q inherited", k, v)
			}
		}
		if env["PATH"] != "/usr/bin" || env["KEPT"] != "users" || env["EDITOR"] != "vim" {
			t.Errorf("PATH = %q, KEPT = %q, EDITOR = %q", env["PATH"], env["KEPT"], env["EDITOR"])
		}
		if !maps.Equal(in, penv) {
			t.Errorf("StripInherited changed its argument")
		}
	})
	t.Run("same config needs its own NAME", func(t *testing.T) {
		env := strip(maps.Clone(penv))
		if !NeedsName(env, cfg, nil) || NeedsName(env, cfg, []string{"x"}) || NeedsName(env, nil, nil) {
			t.Errorf("NeedsName wrong")
		}
		if _, err := child(env, cfg, "claude-ac"); !usage.Is(err) || !strings.Contains(err.Error(), "needs a NAME") {
			t.Errorf("err = %v, want the NAME usage error", err)
		}
		got, err := child(strip(maps.Clone(penv)), cfg, "claude-ac", "other")
		if err != nil {
			t.Fatal(err)
		}
		if got["AC_SESSION"] != "ac-other" || got["PATH"] != "/w1:/w2:/usr/bin" || got[ConfigEnv] != "claude-ac" {
			t.Errorf("AC_SESSION = %q, PATH = %q, %s = %q", got["AC_SESSION"], got["PATH"], ConfigEnv, got[ConfigEnv])
		}
	})
	t.Run("not stripped: inherited unchanged, markers kept", func(t *testing.T) {
		got, err := child(maps.Clone(penv), nil, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"FOO", "MODEL", "AC_SESSION", "PATH", ConfigEnv, SetEnv} {
			if got[k] != penv[k] {
				t.Errorf("%s = %q, want the parent's %q", k, got[k], penv[k])
			}
		}
		if NeedsName(penv, cfg, nil) {
			t.Errorf("NeedsName with the parent's AC_SESSION")
		}
	})
	t.Run("values changed since are kept", func(t *testing.T) {
		env := maps.Clone(penv)
		env["FOO"], env["AC_SESSION"], env["PATH"] = "mine", "ac-explicit", "/x:"+penv["PATH"]
		got := strip(env)
		if got["FOO"] != "mine" || got["AC_SESSION"] != "ac-explicit" || got["PATH"] != "/x:/w1:/w2:/usr/bin" {
			t.Errorf("FOO = %q, AC_SESSION = %q, PATH = %q", got["FOO"], got["AC_SESSION"], got["PATH"])
		}
	})
	t.Run("PATH prefix is whole entries", func(t *testing.T) {
		env := maps.Clone(penv)
		env["PATH"] = "/w1:/w2x:/usr/bin"
		if got := strip(env)["PATH"]; got != "/w1:/w2x:/usr/bin" {
			t.Errorf("PATH = %q", got)
		}
		env["PATH"] = "/w1:/w2"
		if got, ok := strip(env)["PATH"]; ok {
			t.Errorf("PATH = %q, want it unset (it was only the prepended entries)", got)
		}
	})
	t.Run("malformed record", func(t *testing.T) {
		got, warning := StripInherited(map[string]string{SetEnv: "{nonsense", ConfigEnv: "x", "A": "b"})
		if !strings.Contains(warning, SetEnv) {
			t.Errorf("warning = %q", warning)
		}
		if !maps.Equal(got, map[string]string{"A": "b"}) {
			t.Errorf("env = %v", got)
		}
	})
}

// A config that sets nothing to record does not pass on a record describing
// another config's launch.
func TestBuildConfigDropsStaleRecord(t *testing.T) {
	r := base()
	r.Env[SetEnv] = `{"env":{"AC_SESSION":"ac-parent"}}`
	r.Config, r.ConfigName = &config.Config{Profile: "west-corp", Args: []string{"--model", "opus"}}, "claude-w"
	p, err := Build(r)
	if err != nil {
		t.Fatal(err)
	}
	if env := envOf(p); env[ConfigEnv] != "claude-w" || env[SetEnv] != "" {
		t.Errorf("%s = %q, %s = %q", ConfigEnv, env[ConfigEnv], SetEnv, env[SetEnv])
	}
}
