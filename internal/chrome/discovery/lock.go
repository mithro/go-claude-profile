package discovery

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Lock is what a user-data-dir's SingletonLock says. Chrome marks a
// user-data-dir as in use with a symbolic link named SingletonLock whose
// text is "<hostname>-<pid>" of the browser process; it removes it on a
// clean exit and a crash leaves it behind. Discovery only ever reads it.
type Lock struct {
	// State is one of
	//   none        no lock, and no browser on the directory, or only a
	//               headless shell, which takes none
	//   live        names this host and the browser running on the directory
	//   held        names this host and a running process not recognised as
	//               the directory's browser that has files open in it, or
	//               could not be inspected although it is the lock owner's,
	//               or is that pid inside its own pid namespace
	//   stale       names this host and a pid that is not running (or is a
	//               zombie), or is running and seen not to use the
	//               directory, or is another user's (pids are reused)
	//   other_host  names another host; cannot be judged from here
	//   missing     a browser that takes a lock runs on the directory, and
	//               there is none
	//   mismatch    a browser runs on the directory, and the lock names
	//               another pid on this host
	//   malformed   not a symbolic link, or not <hostname>-<pid>
	//   unreadable  could not be read
	State string `json:"state"`
	// Target is the link's text; Hostname and PID its two halves.
	Target   *string `json:"target"`
	Hostname *string `json:"hostname"`
	PID      *int    `json:"pid"`
	// PIDAlive is whether that pid is a process here that has not exited;
	// nil when not judged.
	PIDAlive *bool `json:"pid_alive"`
	// Detail is a sentence for a person; nil for none and live.
	Detail *string `json:"detail"`
}

// SingletonLock reads udd's SingletonLock and judges it against b, the
// browser found running on udd (nil: none).
func SingletonLock(udd string, b *Browser, r Roots) Lock {
	var out Lock
	result := func(state, detail string) Lock {
		out.State = state
		if detail != "" {
			out.Detail = &detail
		}
		return out
	}
	alive := func(v bool) { out.PIDAlive = &v }

	if b != nil {
		if _, err := os.Lstat(filepath.Join(r.ProcRoot, strconv.Itoa(b.PID))); err != nil {
			b = nil // it exited after the running browsers were listed
		}
	}
	path := filepath.Join(udd, "SingletonLock")
	st, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		if b != nil && !headlessShellExes[filepath.Base(b.Exe)] {
			return result("missing", fmt.Sprintf("browser pid %d is running without one", b.PID))
		}
		return result("none", "")
	}
	if err != nil {
		return result("unreadable", errText(err))
	}
	if st.Mode()&os.ModeSymlink == 0 {
		return result("malformed", "it is not a symbolic link")
	}
	target, err := os.Readlink(path)
	if err != nil {
		return result("unreadable", errText(err))
	}
	target = strings.ToValidUTF8(target, "�") // keep it printable
	out.Target = &target
	// Chrome splits at the last "-" as well: hostnames contain hyphens.
	i := strings.LastIndex(target, "-")
	var host, pidText string
	if i >= 0 {
		host, pidText = target[:i], target[i+1:]
	}
	pidName := strings.TrimLeft(pidText, "0")
	if host == "" || pidName == "" || strings.TrimLeft(pidText, "0123456789") != "" {
		return result("malformed", fmt.Sprintf("%q is not <hostname>-<pid>", target))
	}
	out.Hostname = &host
	// A number too large for an int names no process: PID stays nil.
	pid, perr := strconv.Atoi(pidName)
	if perr == nil {
		out.PID = &pid
	}
	if host != r.Hostname {
		return result("other_host", fmt.Sprintf("it names %s, a process on another host, so whether it "+
			"is still running cannot be told from here", target))
	}
	// A browser in its own pid namespace (flatpak) writes the pid it has in
	// there; the kernel lists every one of its pids.
	if b != nil {
		own := append([]int{b.PID}, nsPids(r, filepath.Join(r.ProcRoot, strconv.Itoa(b.PID)))...)
		for _, p := range own {
			if out.PID != nil && p == pid {
				alive(true)
				return result("live", "")
			}
		}
	}
	holder := filepath.Join(r.ProcRoot, pidName)
	_, lerr := os.Lstat(holder)
	isAlive := out.PID != nil && lerr == nil && !exited(r, holder)
	held := false
	var what string
	if !isAlive {
		what = fmt.Sprintf("pid %s is not running", pidName)
	} else {
		exe, err := os.Readlink(filepath.Join(holder, "exe"))
		if err != nil {
			exe = "another process"
		}
		// A child (--type=) of some browser is never the holder.
		inUse := false
		if raw, err := r.readFile(filepath.Join(holder, "cmdline"), maxProcFile, true); err == nil {
			inUse = ParseCmdline(string(raw)).Browser
		}
		files, ok := openFiles(holder)
		lockUID, lockOK := statOwner(st)
		holderUID, holderOK := r.owner(holder)
		switch {
		case !ok && exited(r, holder):
			isAlive = false // it went while being looked at
			what = fmt.Sprintf("pid %s is not running", pidName)
		case !ok && lockOK && holderOK && holderUID != lockUID:
			// After a reboot an old lock's number often belongs to some
			// system process.
			what = fmt.Sprintf("pid %d is another user's process, which cannot have made this lock", pid)
		case !ok:
			held = true
			what = fmt.Sprintf("pid %d is running but could not be inspected", pid)
		case inUse && anyUnder(files, udd):
			held = true
			what = fmt.Sprintf("pid %d (%s) has files open in this directory but was not recognised as its browser", pid, exe)
		default:
			what = fmt.Sprintf("pid %d is %s, which is not using this directory", pid, exe)
		}
	}
	alive(isAlive)
	if b != nil {
		return result("mismatch", fmt.Sprintf("it names %s, but the browser on this directory is pid %d and %s",
			target, b.PID, what))
	}
	if !held && out.PID != nil {
		if outer := namespacedHolder(r, pid, udd); outer != 0 {
			alive(true)
			return result("held", fmt.Sprintf("it names %s, which is pid %d as seen inside its own pid namespace, "+
				"and that process has files open in this directory but was not recognised as its browser", target, outer))
		}
	}
	if held {
		return result("held", fmt.Sprintf("it names %s, and %s", target, what))
	}
	return result("stale", fmt.Sprintf("it names %s, and %s", target, what))
}
