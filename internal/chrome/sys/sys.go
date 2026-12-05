// Package sys is how claude-chrome runs other programs and signals
// processes, as an interface so that the launcher's tests use fakes.
package sys

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// Cmd is one program to run.
type Cmd struct {
	Argv  []string
	Env   []string // nil: this process's own environment
	Stdin io.Reader
	// Stdout and Stderr, when set, receive its output (Run only) instead of
	// Result: an *os.File is passed on, so the program has the terminal.
	Stdout, Stderr io.Writer
	// Timeout kills it after this long (Run only); 0: no limit.
	Timeout time.Duration
	// NoOutput sends its output to /dev/null (Run only): for a program
	// that leaves a child holding its output open, as xclip -i does.
	NoOutput bool
}

// Result is what a finished program did.
type Result struct {
	Stdout, Stderr string
	Code           int
}

// Pipe is a running program with its standard input and output connected.
type Pipe struct {
	Stdin  io.WriteCloser
	Stdout io.ReadCloser
	// Stop ends the program and waits for it.
	Stop func()
}

// Exec runs programs and signals processes.
type Exec interface {
	// Run runs c to completion; err is set only when it could not start.
	Run(c Cmd) (Result, error)
	// Spawn starts c detached (a session of its own, no terminal, output
	// appended to log, "" for none) and returns its pid without waiting.
	Spawn(c Cmd, log string) (int, error)
	// Pipe starts c with pipes to its standard input and output.
	Pipe(c Cmd) (*Pipe, error)
	// Signal sends sig to the process group of pid.
	Signal(pid int, sig syscall.Signal) error
	// LookPath finds a program on PATH.
	LookPath(name string) (string, error)
}

// OS is the real Exec.
type OS struct{}

// Run implements Exec.
func (OS) Run(c Cmd) (Result, error) {
	ctx := context.Background()
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, c.Argv[0], c.Argv[1:]...)
	cmd.Env = c.Env
	cmd.Stdin = c.Stdin
	var out, errb bytes.Buffer
	if !c.NoOutput {
		cmd.Stdout, cmd.Stderr = &out, &errb
	}
	if c.Stdout != nil {
		cmd.Stdout = c.Stdout
	}
	if c.Stderr != nil {
		cmd.Stderr = c.Stderr
	}
	err := cmd.Run()
	r := Result{Stdout: out.String(), Stderr: errb.String()}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		r.Code = exit.ExitCode()
		return r, nil
	}
	return r, err
}

// Spawn implements Exec.
func (OS) Spawn(c Cmd, log string) (int, error) {
	cmd := exec.Command(c.Argv[0], c.Argv[1:]...)
	cmd.Env = c.Env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if log != "" {
		f, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return 0, err
		}
		defer f.Close()
		cmd.Stdout, cmd.Stderr = f, f
	}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	go cmd.Wait() // reap it when it ends, should this process still run
	return cmd.Process.Pid, nil
}

// Pipe implements Exec.
func (OS) Pipe(c Cmd) (*Pipe, error) {
	cmd := exec.Command(c.Argv[0], c.Argv[1:]...)
	cmd.Env = c.Env
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &Pipe{Stdin: in, Stdout: out, Stop: func() {
		in.Close()
		cmd.Process.Signal(syscall.SIGTERM)
		cmd.Wait()
	}}, nil
}

// Signal implements Exec.
func (OS) Signal(pid int, sig syscall.Signal) error {
	if pid <= 0 {
		return errors.New("no such process")
	}
	return syscall.Kill(-pid, sig)
}

// LookPath implements Exec.
func (OS) LookPath(name string) (string, error) { return exec.LookPath(name) }
