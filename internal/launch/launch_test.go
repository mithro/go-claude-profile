package launch

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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

// The user's arguments reach Claude as given, with nothing before them:
// none is taken as a name, whatever the environment holds.
func TestBuildPassesArgsUnchanged(t *testing.T) {
	for _, args := range [][]string{
		{"fix the bug"},
		{"issues", "--model", "sonnet"},
		{"--name", "x", "fix the bug"},
		{"-n", "x"},
		{"-p", "fix the bug"},
		{"--resume", "abc"},
		{"--", "fix the bug"},
		{"", "x"},
		nil,
	} {
		r := base()
		r.Args = args
		want := append([]string{"/usr/bin/claude"}, args...)
		plan, err := Build(r)
		if err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		i := slices.Index(plan.Argv, "--")
		if got := plan.Argv[i+1:]; i < 0 || !slices.Equal(got, want) {
			t.Errorf("%q: claude argv = %q, want %q", args, got, want)
		}
		if !slices.Equal(r.Args, args) {
			t.Errorf("Build changed its Args: %q, were %q", r.Args, args)
		}
	}
}

// A launch sets what says which profile the session is in, and the temp
// directory, and no more: every other variable of the caller reaches
// Claude as it was, PATH included. That holds from inside another
// profile's session too, whose own four variables are replaced.
func TestBuildSetsOnlyTheProfilesVariables(t *testing.T) {
	set := []string{"CLAUDE_CODE_TMPDIR", "CLAUDE_CONFIG_DIR", "CLAUDE_PROFILE", "TMPDIR"}
	for name, tc := range map[string]struct {
		prof    profile.Profile
		chromes []string
		set     []string
	}{
		"a profile":           {profile.Profile{Name: "work", Dir: "/home/u/.claude-work"}, nil, set},
		"with Chromes":        {profile.Profile{Name: "work", Dir: "/home/u/.claude-work"}, []string{"a", "b"}, append([]string{ChromesEnv}, set...)},
		"the default profile": {profile.Profile{Name: "default", Dir: "/home/u/.claude", Default: true}, nil, []string{"CLAUDE_CODE_TMPDIR", "CLAUDE_PROFILE", "TMPDIR"}},
	} {
		t.Run(name, func(t *testing.T) {
			// The caller is a session of the profile other, with variables
			// of its own, and two that launch presets once set.
			in := map[string]string{"HOME": "/home/u", "PATH": "/home/u/wrap:/usr/bin", "EDITOR": "vim", "MODEL": "opus",
				"CLAUDE_PROFILE": "other", "CLAUDE_CONFIG_DIR": "/home/u/.claude-other", "CLAUDE_CODE_TMPDIR": "/elsewhere",
				"TMPDIR": "/elsewhere", ChromesEnv: "others", "CLAUDECODE": "1",
				"CLAUDE_PROFILE_CONFIG": "claude-ac", "CLAUDE_PROFILE_SET": `{"env":{"MODEL":"opus"}}`}
			r := base()
			r.Env, r.Profile, r.Chromes = maps.Clone(in), tc.prof, tc.chromes
			plan, err := Build(r)
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(r.Env, in) {
				t.Errorf("Build changed its Env")
			}
			want := maps.Clone(in)
			for _, k := range append([]string{ChromesEnv}, set...) {
				delete(want, k)
			}
			got := envOf(plan)
			for _, k := range tc.set {
				if _, ok := got[k]; !ok {
					t.Errorf("%s is not set", k)
				}
				delete(got, k)
			}
			if !maps.Equal(got, want) {
				t.Errorf("the rest of the environment:\n got %v\nwant %v", got, want)
			}
			if env := envOf(plan); env["CLAUDE_PROFILE"] != tc.prof.Name || env["TMPDIR"] != r.TmpDir || env["CLAUDE_CODE_TMPDIR"] != r.TmpDir ||
				(!tc.prof.Default && env["CLAUDE_CONFIG_DIR"] != tc.prof.Dir) {
				t.Errorf("env = %v", env)
			}
		})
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
	if len(plan.Warnings) != 1 || plan.Warnings[0] != "profile west-corp is logged in as w@example.com, but the configuration expects other@example.com" {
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

// A claude_path whose name is the tool's (any name that starts
// claude-profile) is refused as claude-profile itself is, and the refusal
// says that a name like it counts.
func TestResolveClaudeRejectsAConfiguredToolName(t *testing.T) {
	root := t.TempDir()
	other := filepath.Join(root, "claude-profile-old")
	if err := os.WriteFile(other, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := ResolveClaude(other, "", "", filepath.Join(root, "claude-profile"))
	if want := "claude_path " + other + " is claude-profile itself, or a file named like it"; !usage.Is(err) || err == nil || err.Error() != want {
		t.Errorf("ResolveClaude(%s) err = %v, want %q", other, err, want)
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
	if err == nil || err.Error() != "no claude other than claude-profile itself on PATH (set claude_path in config.local.json)" {
		t.Errorf("ResolveClaude with only claude-profile on PATH err = %v", err)
	}
}
