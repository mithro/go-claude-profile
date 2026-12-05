// Package systest is a fake sys.Exec for tests: commands it runs are
// answered by a function, and programs it spawns are real stand-in
// processes (a shell loop whose command line carries the spawned program's
// words), so that /proc checks see them alive.
package systest

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/sys"
)

// Spawned is one program Spawn started.
type Spawned struct {
	Cmd sys.Cmd
	Log string
	PID int
}

// Exec is the fake.
type Exec struct {
	t  *testing.T
	mu sync.Mutex
	// Answer answers Run; nil answers every command with exit 0.
	Answer func(c sys.Cmd) sys.Result
	// OnSpawn, if set, may refuse a spawn or act on it (it runs before the
	// stand-in starts); a non-nil error is returned by Spawn.
	OnSpawn func(c sys.Cmd) error
	// AfterSpawn, if set, is told each stand-in's pid.
	AfterSpawn func(c sys.Cmd, pid int)
	// Missing are programs LookPath does not find.
	Missing []string

	Ran     []sys.Cmd
	Spawned []Spawned
	Signals []string // "pid:signal"
	procs   []*exec.Cmd
}

// New makes a fake whose stand-in processes are killed when the test ends.
func New(t *testing.T) *Exec {
	e := &Exec{t: t}
	t.Cleanup(e.KillAll)
	return e
}

// Run implements sys.Exec.
func (e *Exec) Run(c sys.Cmd) (sys.Result, error) {
	e.mu.Lock()
	e.Ran = append(e.Ran, c)
	answer := e.Answer
	e.mu.Unlock()
	if answer == nil {
		return sys.Result{}, nil
	}
	return answer(c), nil
}

// Spawn implements sys.Exec with a real stand-in process.
func (e *Exec) Spawn(c sys.Cmd, log string) (int, error) {
	if e.OnSpawn != nil {
		if err := e.OnSpawn(c); err != nil {
			return 0, err
		}
	}
	pid, err := e.StandIn(c.Argv...)
	if err != nil {
		return 0, err
	}
	if e.AfterSpawn != nil {
		e.AfterSpawn(c, pid)
	}
	e.mu.Lock()
	e.Spawned = append(e.Spawned, Spawned{Cmd: c, Log: log, PID: pid})
	e.mu.Unlock()
	return pid, nil
}

// StandIn starts a process that runs until killed, in a session of its
// own, whose command line carries words.
func (e *Exec) StandIn(words ...string) (int, error) {
	args := append([]string{"-c", "while :; do sleep 60; done", "stand-in"}, words...)
	cmd := exec.Command("sh", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	// Until it has exec'd, its /proc cmdline is this test binary's.
	for i := 0; i < 400; i++ {
		if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", cmd.Process.Pid)); err == nil && bytes.Contains(b, []byte("stand-in")) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	go cmd.Wait()
	e.mu.Lock()
	e.procs = append(e.procs, cmd)
	e.mu.Unlock()
	return cmd.Process.Pid, nil
}

// Pipe implements sys.Exec; the fake has none.
func (e *Exec) Pipe(c sys.Cmd) (*sys.Pipe, error) { return nil, errors.New("systest: no pipes") }

// Signal implements sys.Exec: it really signals the stand-in's group.
func (e *Exec) Signal(pid int, sig syscall.Signal) error {
	e.mu.Lock()
	e.Signals = append(e.Signals, strings.Join([]string{strconv.Itoa(pid), sig.String()}, ":"))
	e.mu.Unlock()
	return syscall.Kill(-pid, sig)
}

// LookPath implements sys.Exec.
func (e *Exec) LookPath(name string) (string, error) {
	if slices.Contains(e.Missing, name) {
		return "", errors.New(name + ": not found")
	}
	return "/usr/bin/" + name, nil
}

// KillAll ends every stand-in.
func (e *Exec) KillAll() {
	e.mu.Lock()
	procs := slices.Clone(e.procs)
	e.mu.Unlock()
	for _, p := range procs {
		syscall.Kill(-p.Process.Pid, syscall.SIGKILL)
	}
	// Give the reapers a moment, so no zombie outlives the test.
	time.Sleep(10 * time.Millisecond)
}

// Commands lists the argv of every Run, joined by spaces.
func (e *Exec) Commands() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for _, c := range e.Ran {
		out = append(out, strings.Join(c.Argv, " "))
	}
	return out
}
