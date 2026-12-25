// Package launch turns a chosen profile into the exact command and
// environment that start Claude Code.
package launch

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/slice"
	"github.com/mithro/go-claude-profile/internal/usage"
)

// ChromesEnv names the Chromes a session may use, comma-separated, default
// first. claude-chrome reads it; claude-profile starts no Chrome.
const ChromesEnv = "CLAUDE_CHROMES"

// NoCgroupEnv, set to 1, runs Claude without a new scope.
const NoCgroupEnv = "CLAUDE_PROFILE_NO_CGROUP"

// Request is everything a launch depends on.
type Request struct {
	Env        map[string]string // the caller's environment
	Profile    profile.Profile
	Args       []string // the user's arguments for Claude
	Claude     string   // the real claude binary
	SystemdRun string   // systemd-run's path; "" runs Claude directly
	TmpDir     string
	Limits     config.Limits // the session scope's limits
	// Chromes are the profile's Chromes, default first; exported as
	// CLAUDE_CHROMES.
	Chromes []string
}

// Plan is the command to exec.
type Plan struct {
	Argv     []string
	Env      []string
	Warnings []string
}

// WantScope reports whether a launch should start a new scope: not when the
// caller opted out, nor when it already runs inside the profile's slice.
func WantScope(env map[string]string, cgroup, profileName string) bool {
	return env[NoCgroupEnv] != "1" && !slice.InSlice(cgroup, profileName)
}

// Build computes the command and environment for r. The environment is
// r.Env with what says which profile the session is in (CLAUDE_PROFILE,
// CLAUDE_CONFIG_DIR, the profile's Chromes) and the temp directory, and
// nothing else: every other setting is the profile's own. The command is
// Claude with r.Args, unchanged.
func Build(r Request) (Plan, error) {
	env := maps.Clone(r.Env)
	if env == nil {
		env = map[string]string{}
	}
	var plan Plan

	if r.Profile.Default {
		delete(env, "CLAUDE_CONFIG_DIR")
	} else {
		env["CLAUDE_CONFIG_DIR"] = r.Profile.Dir
	}
	env["CLAUDE_PROFILE"] = r.Profile.Name
	env["CLAUDE_CODE_TMPDIR"] = r.TmpDir
	env["TMPDIR"] = r.TmpDir
	// A session of another profile must not pass its list on.
	if len(r.Chromes) > 0 {
		env[ChromesEnv] = strings.Join(r.Chromes, ",")
	} else {
		delete(env, ChromesEnv)
	}

	if r.Profile.Mismatch() {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("profile %s is logged in as %s, but the configuration expects %s",
			r.Profile.Name, r.Profile.Account, r.Profile.Expected))
	}
	claudeArgv := append([]string{r.Claude}, r.Args...)
	if r.SystemdRun == "" {
		if r.Env[NoCgroupEnv] == "1" {
			plan.Warnings = append(plan.Warnings, NoCgroupEnv+"=1: Claude runs without resource limits")
		}
		plan.Argv = claudeArgv
	} else {
		argv := []string{r.SystemdRun, "--user", "--scope", "--collect", "--quiet", "--same-dir",
			"--slice=" + slice.UnitName(r.Profile.Name), "--description=Claude " + r.Profile.Name}
		for _, k := range slices.Sorted(maps.Keys(r.Limits)) {
			argv = append(argv, "-p", k+"="+r.Limits[k])
		}
		argv = append(argv, "--")
		plan.Argv = append(argv, claudeArgv...)
	}
	plan.Env = EnvList(env)
	return plan, nil
}

// ResolveClaude finds the real claude binary: configured if set, otherwise
// as FindClaude does (pathEnv, then where Claude Code installs itself under
// home), passing over this program (self, resolved) and anything else that
// is claude-profile.
func ResolveClaude(configured, pathEnv, home, self string) (string, error) {
	if configured != "" {
		if !IsExecutable(configured) {
			return "", usage.Errorf("claude_path %s is not an executable file", configured)
		}
		if r, err := filepath.EvalSymlinks(configured); err == nil && IsSelf(self)(r) {
			return "", usage.Errorf("claude_path %s is claude-profile itself, or a file named like it", configured)
		}
		return configured, nil
	}
	p, err := FindClaude(pathEnv, home, IsExecutable, IsSelf(self))
	if err == nil {
		return p, nil
	}
	where := "on PATH"
	if filepath.IsAbs(home) {
		var tried []string
		for _, rel := range ClaudeHomeInstalls {
			tried = append(tried, "~/"+rel)
		}
		where += " or at " + strings.Join(tried, " or ")
	}
	return "", fmt.Errorf("no claude other than claude-profile itself %s (set claude_path in config.local.json)", where)
}

// IsSelf says whether a path, symlinks resolved, is claude-profile: self
// (this program, resolved), a hard link to it under any name, or any file
// whose name starts with claude-profile (IsToolName). A copy under another
// name is not recognised: it
// would take comparing contents, and nothing installs one.
func IsSelf(self string) func(r string) bool {
	selfInfo, selfErr := os.Stat(self)
	return func(r string) bool {
		if r == self || IsClaudeProfile(r) {
			return true
		}
		fi, err := os.Stat(r)
		return selfErr == nil && err == nil && os.SameFile(fi, selfInfo)
	}
}

// ClaudeHomeInstalls are where Claude Code installs itself under the
// home directory, for when it is not on PATH (a non-interactive ssh's
// PATH often lacks ~/.local/bin): the native installer's
// ~/.local/bin/claude, then a local npm install's ~/.claude/local/claude.
// The latter is always under the home directory: it does not follow
// CLAUDE_CONFIG_DIR.
var ClaudeHomeInstalls = []string{".local/bin/claude", ".claude/local/claude"}

// FindClaude finds the claude program: the first on pathEnv, then the
// first of ClaudeHomeInstalls under home. Relative PATH entries and a
// relative home are passed over: they would be read against the working
// directory (exec.LookPath refuses them the same way). isExec says
// whether a path is a program; a candidate that skip (nil: none) refuses,
// given its path with symlinks resolved, is passed over.
func FindClaude(pathEnv, home string, isExec, skip func(string) bool) (string, error) {
	var cands []string
	for _, dir := range filepath.SplitList(pathEnv) {
		if filepath.IsAbs(dir) {
			cands = append(cands, filepath.Join(dir, "claude"))
		}
	}
	var tried []string
	if filepath.IsAbs(home) {
		for _, rel := range ClaudeHomeInstalls {
			cands = append(cands, filepath.Join(home, rel))
			tried = append(tried, "~/"+rel)
		}
	}
	for _, c := range cands {
		if !isExec(c) {
			continue
		}
		r, err := filepath.EvalSymlinks(c)
		if err != nil {
			r = c
		}
		if skip != nil && skip(r) {
			continue
		}
		return c, nil
	}
	if len(tried) == 0 {
		return "", errors.New("claude is not on PATH")
	}
	return "", fmt.Errorf("claude is not on PATH, nor at %s", strings.Join(tried, " or "))
}

// IsClaudeProfile says whether path (symlinks resolved) is claude-profile,
// which a claude on PATH may be a link to but is not Claude Code.
func IsClaudeProfile(path string) bool { return IsToolName(filepath.Base(path)) }

// IsToolName says whether a file called name is claude-profile the tool
// when it is run: any name that starts claude-profile (a release's
// claude-profile-linux-amd64 as it was downloaded, claude-profile.new,
// claude-profile_1.2). Under such a name the program is never a launcher,
// and no profile's name starts with profile (config.ValidProfileName).
func IsToolName(name string) bool { return strings.HasPrefix(name, "claude-profile") }

// EnvList turns an environment map into sorted K=V strings.
func EnvList(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		out = append(out, k+"="+m[k])
	}
	return out
}

// IsExecutable says whether p is a regular file someone may run.
func IsExecutable(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}
