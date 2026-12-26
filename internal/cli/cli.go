// Package cli is claude-profile's command line. It is the only package that
// reads the process environment, arguments and terminal; the rest of the
// program takes them as parameters so it can be tested in isolation.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/launch"
	"github.com/mithro/go-claude-profile/internal/machines"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/tmpdir"
	"github.com/mithro/go-claude-profile/internal/tui"
	"github.com/mithro/go-claude-profile/internal/usage"
)

// Version is set at build time with
// -ldflags "-X github.com/mithro/go-claude-profile/internal/cli.Version=...".
var Version = "dev"

const toolName = "claude-profile"

const (
	exitOK    = 0
	exitFail  = 1
	exitUsage = 2
)

// Deps is everything the program touches outside its own memory.
type Deps struct {
	Env    map[string]string
	UID    int
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Self is this executable's absolute, symlink-resolved path.
	Self string
	// Argv0 is what it was run as: argv[0], set by RunMultiCall.
	Argv0 string
	// ProcRoot is /proc; CgroupRoot is /sys/fs/cgroup.
	ProcRoot   string
	CgroupRoot string
	// Exec replaces the process image; it returns only on failure.
	Exec func(path string, argv, env []string) error
	// Run runs a command to completion.
	Run func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error
	// RunDetached is Run in a session of its own, with no terminal and
	// its input and output nowhere: for a program that may stay after
	// this one (the browser xdg-open starts), which a Ctrl-C typed at
	// this one must not end.
	RunDetached func(argv, env []string) error
	// Pipe starts a program with pipes to its input and from its output
	// and standard error, in a process group of its own: the ssh of a
	// global-monitor link. Hostname is this machine's name for itself.
	Pipe     machines.Start
	Hostname func() string
	// RunCtx is Run in a process group of its own, which is stopped when
	// ctx is done: SIGTERM to the group, then SIGKILL to what is left of
	// it loginKillWait later, or at once when kill is closed. It is the
	// login of new, which is ended when Ctrl-C is typed at it (runGroup).
	RunCtx func(ctx context.Context, kill <-chan struct{}, argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error
	// LoginSignals asks for the signals that end new's login while its
	// code is read (loginSignals), and returns where they arrive and the
	// function that stops asking. nil: none arrive.
	LoginSignals func() (<-chan os.Signal, func())
	// Keyboard reads standard input, a terminal, key by key, and echoes
	// on whichever of standard output and standard error is a terminal:
	// for the login code new reads (loginMasked). Its Close puts the
	// terminal back.
	Keyboard func() (tui.Keyboard, error)
	// RunIn is Run in the working directory dir, with no stdin, stopped
	// when ctx is done.
	RunIn func(ctx context.Context, dir string, argv, env []string, stdout, stderr io.Writer) error
	// LookPath finds a program on the process's PATH.
	LookPath func(name string) (string, error)
	// StdinTTY reports whether standard input is a terminal; StdoutTTY and
	// StderrTTY the same of standard output and standard error.
	StdinTTY  func() bool
	StdoutTTY func() bool
	StderrTTY func() bool
	// OpenTTY opens the controlling terminal: for the picker, and to read
	// the answers to migrate's questions.
	OpenTTY func() (io.ReadCloser, error)
	// Chdir changes the working directory, for a session that must start
	// in the directory it was first started in.
	Chdir func(dir string) error
	// CheckTmp validates the temp directory.
	CheckTmp func(dir string, uid int) error
	// Dial makes a TCP connection to addr and closes it: remote watchdog's
	// question whether the network is up. nil: the real network.
	Dial func(addr string, timeout time.Duration) error
	// Now is the time. nil: the clock's.
	Now func() time.Time
	// oldFile has load warn, once in a run, of an old configuration file
	// that is the only one (config.File.OldFileWarning): RunMultiCall sets
	// it. nil: no warning is given.
	oldFile *sync.Once
}

// OSDeps returns the real process's dependencies.
func OSDeps() Deps {
	self, err := os.Executable()
	if err == nil {
		if r, err := filepath.EvalSymlinks(self); err == nil {
			self = r
		}
	}
	return Deps{
		Env:        envMap(os.Environ()),
		UID:        os.Getuid(),
		Stdin:      os.Stdin,
		Stdout:     os.Stdout,
		Stderr:     os.Stderr,
		Self:       self,
		ProcRoot:   "/proc",
		CgroupRoot: "/sys/fs/cgroup",
		Exec:       syscall.Exec,
		Run: func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Env = env
			cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
			return cmd.Run()
		},
		RunDetached: func(argv, env []string) error {
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Env = env
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			return cmd.Run()
		},
		Pipe: pipeProgram,
		Hostname: func() string {
			name, _ := os.Hostname()
			return name
		},
		RunCtx:       runGroup,
		LoginSignals: notifyLoginSignals,
		Keyboard: func() (tui.Keyboard, error) {
			for _, out := range []*os.File{os.Stdout, os.Stderr} {
				if term.IsTerminal(int(out.Fd())) {
					return tui.OpenKeyboard(os.Stdin, out)
				}
			}
			return nil, errors.New("neither standard output nor standard error is a terminal")
		},
		RunIn: func(ctx context.Context, dir string, argv, env []string, stdout, stderr io.Writer) error {
			cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
			cmd.Dir, cmd.Env = dir, env
			cmd.Stdout, cmd.Stderr = stdout, stderr
			// A child that keeps the output open does not keep this
			// waiting once claude is stopped.
			cmd.WaitDelay = 5 * time.Second
			err := cmd.Run()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		},
		LookPath:  exec.LookPath,
		StdinTTY:  func() bool { return term.IsTerminal(int(os.Stdin.Fd())) },
		StdoutTTY: func() bool { return term.IsTerminal(int(os.Stdout.Fd())) },
		StderrTTY: func() bool { return term.IsTerminal(int(os.Stderr.Fd())) },
		// Read and write: the picker draws on the terminal it reads.
		OpenTTY:  func() (io.ReadCloser, error) { return os.OpenFile("/dev/tty", os.O_RDWR, 0) },
		Chdir:    os.Chdir,
		CheckTmp: tmpdir.Check,
	}
}

func envMap(environ []string) map[string]string {
	m := make(map[string]string, len(environ))
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return m
}

// RunMultiCall runs the program as invoked under argv0, by its base name.
// Under any name that starts with claude-profile (its own, a release's
// claude-profile-linux-amd64), it is the management command, and calls
// itself claude-profile in what it prints. Under any other name it is a
// launcher: of the profile XXX as claude-XXX, and of the profile it works
// out under any other name (claude, cc).
func RunMultiCall(argv0 string, args []string, d Deps) int {
	d.Argv0, d.oldFile = argv0, &sync.Once{}
	if name := filepath.Base(argv0); !launch.IsToolName(name) {
		return runLauncher(name, args, d)
	}
	return runManagement(args, d)
}

// command is one management subcommand. One with no summary is not listed
// in help.
type command struct {
	name    string
	summary string
	run     func(args []string, d Deps) int
}

var commands []command

func register(c command) { commands = append(commands, c) }

func runManagement(args []string, d Deps) int {
	if len(args) == 0 {
		// Only no arguments at all: an unknown word or flag stays an
		// error, so a typo starts nothing.
		return launchClaude(d, launchOpts{bare: true})
	}
	switch args[0] {
	case "version", "--version", "-v":
		fmt.Fprintf(d.Stdout, "%s %s\n", toolName, Version)
		return exitOK
	case "help", "--help", "-h":
		printHelp(d.Stdout)
		return exitOK
	}
	for _, c := range commands {
		if c.name == args[0] {
			return c.run(args[1:], d)
		}
	}
	return fail(d, usage.Errorf("unknown command %q (try %s help)", args[0], toolName))
}

func printHelp(w io.Writer) {
	fmt.Fprintf(w, "usage: %s [<command> [args]]\n\n", toolName)
	fmt.Fprint(w, "Launches Claude Code in a chosen profile (config directory), inside a\n"+
		"resource-limited cgroup. With no command, it shows the profile picker\n"+
		"(even inside a session), which needs a terminal, and starts what is\n"+
		"chosen there.\n"+
		"Invoked under another name (a symlink), it is a launcher: every\n"+
		"argument goes to Claude. As claude-XXX the profile is XXX. Under\n"+
		"any other name (claude) it is the profile of the session --resume\n"+
		"names, else CLAUDE_PROFILE's, else the one chosen in the picker.\n\n"+
		"commands:\n")
	cs := append([]command(nil), commands...)
	sort.Slice(cs, func(i, j int) bool { return cs[i].name < cs[j].name })
	for _, c := range cs {
		if c.summary == "" {
			continue // a second spelling of another command (color)
		}
		fmt.Fprintf(w, "  %-10s %s\n", c.name, c.summary)
	}
	fmt.Fprintf(w, "  %-10s %s\n  %-10s %s\n", "help", "show this help", "version", "print the version")
}

// fail prints err and returns the exit status for it. The message goes
// through printableWriter, as warn's does: a session's ID, a tmux session's
// name or a path in it comes from a file or from tmux.
func fail(d Deps, err error) int {
	fmt.Fprintf(printableWriter{d.Stderr}, "%s: %v\n", toolName, err)
	if usage.Is(err) {
		return exitUsage
	}
	return exitFail
}

func warn(d Deps, format string, a ...any) {
	fmt.Fprintf(printableWriter{d.Stderr}, "%s: warning: %s\n", toolName, fmt.Sprintf(format, a...))
}

// configError is a failure to read or validate config.json, as opposed to
// the other ways load can fail. It is still a usage error.
type configError struct {
	err   error // the usage error printed
	cause error // config.Load's, for what doctor says of it
}

func (e configError) Error() string { return e.err.Error() }
func (e configError) Unwrap() error { return e.err }

// world is the configuration and the discovered profiles.
type world struct {
	home     string
	cfg      *config.File
	profiles []profile.Profile
}

func load(d Deps) (*world, error) {
	home := d.Env["HOME"]
	if home == "" {
		return nil, errors.New("HOME is not set")
	}
	cfg, err := config.Load(config.Path(d.Env, home), home)
	if err != nil {
		return nil, configError{usage.Errorf("%v", err), err}
	}
	if warning := cfg.OldFileWarning(); warning != "" && d.oldFile != nil {
		d.oldFile.Do(func() { warn(d, "%s", warning) })
	}
	ps, err := profile.Discover(home, cfg)
	if err != nil {
		return nil, err
	}
	return &world{home: home, cfg: cfg, profiles: ps}, nil
}

// noProfile is the refusal of a profile name that names none. A name no
// profile may have says why: a directory ~/.claude-profile-x that was a
// profile before such names were reserved is not one now.
func noProfile(name string) error {
	msg := fmt.Sprintf("no profile named %q (see %s list)", name, toolName)
	if err := config.ValidProfileName(name); err != nil {
		msg += ": " + err.Error()
	}
	return usage.Errorf("%s", msg)
}

// lookup is the profile a name the user gave names, in either spelling of
// an address (config.SameName): the profile under its name on disk. It is
// an error, a usage error, when there is none, when a dashed name is the
// other spelling of two profiles' names, and when the profile is on disk
// under both spellings (twinError).
func (w *world) lookup(name string) (profile.Profile, error) {
	p, ok := profile.Find(w.profiles, name)
	if !ok {
		if m := profile.Matches(w.profiles, name); len(m) > 1 {
			return profile.Profile{}, usage.Errorf("%q could be profile %s or %s: name one of them", name, m[0].Name, m[1].Name)
		}
		return profile.Profile{}, noProfile(name)
	}
	if p.Twin != "" {
		return p, w.twinError(p)
	}
	return p, nil
}

// twinError is the refusal of a profile that is on disk under both
// spellings of its name: nothing can tell which is meant.
func (w *world) twinError(p profile.Profile) error {
	return usage.Errorf("profile %s is on disk under both spellings of its name, %s and %s: remove or merge one (%s doctor says so too)",
		p.Name, w.tilde(p.Dir), w.tilde(p.Twin), toolName)
}

// reserved is the refusal to do what on p, the profile reserved for Claude
// Desktop (or another name for its directory): a usage error that names
// the profiles that can be used instead.
func (w *world) reserved(p profile.Profile, what string) error {
	others := profileNames(usableProfiles(w.profiles))
	instead := "make a profile with " + toolName + " new NAME"
	if len(others) > 0 {
		instead = "use another profile: " + strings.Join(others, ", ")
	}
	return usage.Errorf("profile %s (%s) is %s: %s %s there (%s)", p.Name, w.tilde(p.Dir), profile.ReservedNote, toolName, what, instead)
}

// reservedSession is the refusal to resume a session that is in p, the
// profile reserved for Claude Desktop.
func (w *world) reservedSession(p profile.Profile, id string) error {
	return usage.Errorf("session %s is in profile %s (%s), which is %s: %s resumes nothing there (move it out with %s migrate --move --to PROFILE %s)",
		id, p.Name, w.tilde(p.Dir), profile.ReservedNote, toolName, toolName, id)
}

// tilde is path with the home directory written as ~.
func (w *world) tilde(path string) string {
	if rest, ok := strings.CutPrefix(path, w.home+"/"); ok {
		return "~/" + rest
	}
	return path
}

// parseFlags parses args; when ok is false, return code.
func parseFlags(fs *flag.FlagSet, args []string) (code int, ok bool) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK, false
		}
		return exitUsage, false
	}
	return 0, true
}

func writeJSON(d Deps, v any) int {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fail(d, err)
	}
	fmt.Fprintf(d.Stdout, "%s\n", data)
	return exitOK
}

// usableProfiles is ps without the profile reserved for Claude Desktop.
// usableProfiles is the profiles a session can be started in: not Claude
// Desktop's, and not one on disk under both spellings of its name.
func usableProfiles(ps []profile.Profile) []profile.Profile {
	return slices.DeleteFunc(slices.Clone(ps), func(p profile.Profile) bool { return p.Reserved() || p.Twin != "" })
}

func profileNames(ps []profile.Profile) []string {
	names := make([]string, 0, len(ps))
	for _, p := range ps {
		names = append(names, p.Name)
	}
	return names
}
