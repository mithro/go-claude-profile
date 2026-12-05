// Package chromecli is claude-chrome's command line. Like claude-profile's,
// it is the only package that reads the process environment, arguments and
// host; the rest takes them as parameters so it can be tested in isolation.
package chromecli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/mithro/go-claude-profile/internal/usage"
)

// Version is set at build time with
// -ldflags "-X github.com/mithro/go-claude-profile/internal/chromecli.Version=...".
var Version = "dev"

const toolName = "claude-chrome"

const (
	exitOK    = 0
	exitFail  = 1
	exitUsage = 64 // EX_USAGE; 2 means NEEDS USER (launcher.ExitCode)
)

// Deps is everything the program touches outside its own memory.
type Deps struct {
	Env    map[string]string
	Stdout io.Writer
	Stderr io.Writer
	// ProcRoot is /proc.
	ProcRoot string
	// Hostname is this host's name.
	Hostname string
	// Launch is what the launcher commands need; nil means the real ones.
	Launch *LaunchDeps
}

// OSDeps returns the real process's dependencies.
func OSDeps() Deps {
	host, _ := os.Hostname()
	return Deps{
		Env:      envMap(os.Environ()),
		Stdout:   os.Stdout,
		Stderr:   os.Stderr,
		ProcRoot: "/proc",
		Hostname: host,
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

type command struct {
	name    string
	summary string
	run     func(args []string, d Deps) int
}

var commands []command

func register(c command) { commands = append(commands, c) }

// Run runs claude-chrome with args (without the program name).
func Run(args []string, d Deps) int {
	if len(args) == 0 {
		printHelp(d.Stderr)
		return exitUsage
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
	fmt.Fprintf(w, "usage: %s <command> [args]\n\n", toolName)
	fmt.Fprint(w, "Finds and runs the Chromes that Claude Code drives.\n\ncommands:\n")
	cs := append([]command(nil), commands...)
	sort.Slice(cs, func(i, j int) bool { return cs[i].name < cs[j].name })
	for _, c := range cs {
		if c.summary == "" {
			continue // internal: run by claude-chrome itself
		}
		fmt.Fprintf(w, "  %-13s %s\n", c.name, c.summary)
	}
	fmt.Fprintf(w, "  %-13s %s\n  %-13s %s\n", "help", "show this help", "version", "print the version")
}

// fail prints err and returns the exit status for it.
func fail(d Deps, err error) int {
	fmt.Fprintf(d.Stderr, "%s: %v\n", toolName, err)
	if usage.Is(err) {
		return exitUsage
	}
	return exitFail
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
