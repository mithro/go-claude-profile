package cli

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// A program run detached is in a session of its own: a signal to
// claude-profile's process group, a Ctrl-C at its terminal, is not one to
// it. The file it writes to is an argument of the script, not part of
// its text: a temporary directory's path may hold a space.
func TestRunDetachedHasItsOwnSession(t *testing.T) {
	out := filepath.Join(t.TempDir(), "sid")
	err := OSDeps().RunDetached([]string{"/bin/sh", "-c", "read -r pid comm state ppid pgrp sid rest < /proc/self/stat; echo \"$pid $pgrp $sid\" > \"$1\"", "sh", out}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(string(data))
	if len(f) != 3 {
		t.Fatalf("the program said %q", data)
	}
	// This process's own session: the sixth field, after the name in
	// brackets, which may hold spaces.
	stat, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(stat), ") ")
	mine := strings.Fields(rest)[3]
	if f[2] == mine || f[1] == strconv.Itoa(syscall.Getpgrp()) || f[0] != f[2] {
		t.Errorf("the program's pid, process group and session are %q; this process's session is %s and group %d", f, mine, syscall.Getpgrp())
	}
}
