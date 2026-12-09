package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/tui"
)

// errLoginStopped is a login that was ended here: Ctrl-C was typed at it,
// or a signal came.
var errLoginStopped = errors.New("it was stopped")

// loginKillWait is how long a login's process group is given to end after
// SIGTERM before SIGKILL.
var loginKillWait = 5 * time.Second

// loginSignals are the signals that end the login while its code is read:
// those that would end the process, which would otherwise leave the
// terminal as the reading has it.
var loginSignals = []os.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT}

// signalNames are loginSignals by the names a person knows them by.
var signalNames = map[os.Signal]string{syscall.SIGTERM: "SIGTERM", syscall.SIGHUP: "SIGHUP",
	syscall.SIGINT: "SIGINT", syscall.SIGQUIT: "SIGQUIT"}

// notifyLoginSignals is Deps.LoginSignals: loginSignals, other than any
// the process was started ignoring (Notify would make it one that ends
// the login).
func notifyLoginSignals() (<-chan os.Signal, func()) {
	sigs := make(chan os.Signal, len(loginSignals))
	for _, sig := range loginSignals {
		if !signal.Ignored(sig) {
			signal.Notify(sigs, sig)
		}
	}
	var once sync.Once
	return sigs, func() { once.Do(func() { signal.Stop(sigs) }) }
}

// stoppedBy is the error of a login a signal ended.
func stoppedBy(sig os.Signal) error {
	name, ok := signalNames[sig]
	if !ok {
		name = sig.String()
	}
	return fmt.Errorf("%w by %s", errLoginStopped, name)
}

// pendingSignal is a signal that arrived on sigs and was not taken, or nil.
func pendingSignal(sigs <-chan os.Signal) os.Signal {
	select {
	case sig := <-sigs:
		return sig
	default:
		return nil
	}
}

// loginLine is what new says before the login: which account to sign in
// with, or that the profile has none yet (the owner, 9 December 2026: "the
// account name you are logging in as should be shown on the login to
// profile").
func loginLine(name, dir, account string) string {
	if account == "" {
		return fmt.Sprintf("Logging in profile %s (%s): no account is set for it; the one you sign in with becomes its account.\n", name, dir)
	}
	return fmt.Sprintf("Logging in profile %s (%s) as %s: sign in with that account.\n", name, dir, term.Printable(account))
}

// runLogin runs Claude Code's login, argv, in env. Where stdin is a
// terminal it is loginMasked; anywhere else stdin is the login's, as it
// always was.
//
// The signals that end a masked login are asked for before the terminal
// is changed, and given back only after it is put back; one that arrives
// in between, and is not yet taken, fails the login too: new then goes no
// further.
func runLogin(d Deps, argv, env []string) error {
	if !d.StdinTTY() || d.Keyboard == nil || d.RunCtx == nil {
		return d.Run(argv, env, d.Stdin, d.Stdout, d.Stderr)
	}
	var sigs <-chan os.Signal
	stopSigs := func() {}
	if d.LoginSignals != nil {
		sigs, stopSigs = d.LoginSignals()
	}
	defer stopSigs() // after loginMasked's own deferred Close, on a panic too
	kb, err := d.Keyboard()
	if err != nil {
		// No echo is possible (no terminal to write it on), or the
		// terminal cannot be read key by key: the login reads the
		// terminal itself, as it always did.
		stopSigs()
		if sig := pendingSignal(sigs); sig != nil {
			return stoppedBy(sig)
		}
		return d.Run(argv, env, d.Stdin, d.Stdout, d.Stderr)
	}
	err = loginMasked(d, kb, sigs, argv, env)
	stopSigs()
	if sig := pendingSignal(sigs); sig != nil && !errors.Is(err, errLoginStopped) {
		return stoppedBy(sig)
	}
	return err
}

// loginMasked runs the login with its stdin a pipe from here, and its
// output on the terminal as always, while what is typed or pasted on kb is
// read here and echoed as * but its last 5 characters (the owner, 9
// December 2026: "the code should be hidden in the same way it is in
// claude profile (uses `*` except for the last 5 characters)"). Each line
// goes to the pipe: Claude Code reads its code from it, and asks again,
// on the terminal, for a code it does not take.
//
// The reading stops, and the terminal is put back, as soon as the login
// ends, whatever ends it (the browser handing the sign-in back by itself
// included), and on every other path: Ctrl-C, which ends the login; a
// signal from sigs, which does too; a panic. Ending the login is
// SIGTERM to its process group; a second signal, or Ctrl-C followed by a
// signal, is SIGKILL to it at once (RunCtx). The code is written to the
// pipe and nowhere else.
func loginMasked(d Deps, kb tui.Keyboard, sigs <-chan os.Signal, argv, env []string) error {
	defer kb.Close()
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	defer pr.Close()
	defer pw.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	kill := make(chan struct{})

	exited := make(chan struct{})
	var runErr error
	go func() {
		defer close(exited)
		runErr = d.RunCtx(ctx, kill, argv, env, pr, d.Stdout, d.Stderr)
	}()

	signalled := make(chan os.Signal, 1)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		for {
			select {
			case sig := <-sigs:
				if ctx.Err() == nil {
					signalled <- sig
					cancel()
					continue
				}
				// The login is being ended already: now at once.
				close(kill)
				return
			case <-exited:
				return
			}
		}
	}()

	end := tui.ReadMasked(kb, pw, exited)
	// The terminal is put back before anything else is waited for.
	kb.Close()
	switch end {
	case tui.MaskedInterrupted:
		cancel()
	case tui.MaskedGone:
		// The terminal has gone, or the login no longer reads: it is
		// left to end, with nothing more to read.
		pw.Close()
	}
	<-exited
	<-watched
	select {
	case sig := <-signalled:
		return stoppedBy(sig)
	default:
	}
	if end == tui.MaskedInterrupted {
		return fmt.Errorf("%w with Ctrl-C", errLoginStopped)
	}
	return runErr
}

// runGroup is Deps.RunCtx: it runs argv in a process group of its own, so
// that ending it ends what it started too (Claude Code may be a wrapper
// that runs node without exec). When ctx is done the group gets SIGTERM,
// and whatever of it is left loginKillWait later, or when kill is closed,
// SIGKILL; the group is waited for until it is empty or killed, so that
// nothing of the login goes on writing into a profile directory that new
// then removes.
func runGroup(ctx context.Context, kill <-chan struct{}, argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	pgid := cmd.Process.Pid
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	deadline := time.NewTimer(loginKillWait)
	defer deadline.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	var err error
	waited := false
	for {
		select {
		case err = <-done:
			waited = true
		case <-deadline.C:
			return killGroup(pgid, done, waited, err)
		case <-kill:
			return killGroup(pgid, done, waited, err)
		case <-tick.C:
		}
		// The leader has been waited for: the group is checked until
		// nothing is left in it (its number cannot be taken again
		// while anything is).
		if waited && syscall.Kill(-pgid, 0) == syscall.ESRCH {
			return err
		}
	}
}

// killGroup sends SIGKILL to the group pgid, and waits for its leader if
// that is not done yet.
func killGroup(pgid int, done <-chan error, waited bool, err error) error {
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	if !waited {
		err = <-done
	}
	return err
}
