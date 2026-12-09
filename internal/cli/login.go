package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/tui"
)

// errLoginStopped is a login that was ended here: Ctrl-C was typed at it,
// or a signal came.
var errLoginStopped = errors.New("it was stopped")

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
func runLogin(d Deps, argv, env []string) error {
	if d.StdinTTY() && d.Keyboard != nil && d.RunCtx != nil {
		if kb, err := d.Keyboard(); err == nil {
			return loginMasked(d, kb, argv, env)
		}
		// No echo is possible (no terminal to write it on), or the
		// terminal cannot be read key by key: the login reads the
		// terminal itself, as it always did.
	}
	return d.Run(argv, env, d.Stdin, d.Stdout, d.Stderr)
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
// signal (SIGTERM, SIGHUP, SIGINT, SIGQUIT), which does too; a panic.
// The code is written to the pipe and nowhere else.
func loginMasked(d Deps, kb tui.Keyboard, argv, env []string) error {
	defer kb.Close()
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	defer pr.Close()
	defer pw.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	exited := make(chan struct{})
	var runErr error
	go func() {
		defer close(exited)
		runErr = d.RunCtx(ctx, argv, env, pr, d.Stdout, d.Stderr)
	}()

	// A signal that would end this process ends the login instead, and
	// so the reading: the terminal is not left as the reading has it. One
	// the process was started ignoring is left alone.
	sigs := make(chan os.Signal, 1)
	for _, sig := range []os.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT} {
		if !signal.Ignored(sig) {
			signal.Notify(sigs, sig)
		}
	}
	defer signal.Stop(sigs)
	signalled := make(chan os.Signal, 1)
	go func() {
		select {
		case sig := <-sigs:
			signalled <- sig
			cancel()
		case <-exited:
		}
	}()

	switch tui.ReadMasked(kb, pw, exited) {
	case tui.MaskedInterrupted:
		kb.Close()
		cancel()
		<-exited
		return fmt.Errorf("%w with Ctrl-C", errLoginStopped)
	case tui.MaskedGone:
		// The terminal has gone, or the login no longer reads: it is
		// left to end, with nothing more to read.
		kb.Close()
		pw.Close()
	}
	kb.Close()
	<-exited
	select {
	case sig := <-signalled:
		return fmt.Errorf("%w by %v", errLoginStopped, sig)
	default:
	}
	return runErr
}
