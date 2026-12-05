// Package busproxy gives a Chrome its own filtered view of the session bus.
//
// A nested Chrome that shares the user's session bus has its file dialogs
// (Load unpacked, uploads, Save as) drawn by xdg-desktop-portal on the
// user's real desktop. Behind an xdg-dbus-proxy run with --filter, only the
// keyring (org.freedesktop.secrets, which copied profiles need to decrypt
// their cookies) and the portal's Settings interface (the light/dark
// preference) are reachable; FileChooser is not, so Chrome falls back to
// its own GTK dialog inside the nested display.
package busproxy

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// Settings is the portal's Settings interface on its object.
const Settings = "org.freedesktop.portal.Desktop=org.freedesktop.portal.Settings.*@/org/freedesktop/portal/desktop"

// ProxyArgs is the xdg-dbus-proxy command line: it writes a byte to fd 3
// when it is ready and exits when fd 3 closes.
func ProxyArgs(upstream, socket string) []string {
	return []string{"xdg-dbus-proxy", "--fd=3", upstream, socket, "--filter",
		"--talk=org.freedesktop.secrets", "--call=" + Settings, "--broadcast=" + Settings}
}

// Exec starts the proxy on socket and then replaces this process with
// argv, whose session bus is the proxy. The proxy lives as long as the
// program (and any child that keeps the descriptor it inherits for it
// open): it is its child, and it exits when the other end of its fd
// closes. wrap, if set, may replace argv once the proxy runs (the CDP
// broker is started there); the descriptor the program inherits for the
// proxy is at least 10, so that 3 and 4 stay free for it.
func Exec(upstream, socket string, argv, env []string, wrap func(argv []string) ([]string, error)) error {
	if len(argv) == 0 {
		return errors.New("scope-exec: no program to run")
	}
	prog, err := exec.LookPath(argv[0])
	if err != nil {
		return err
	}
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	mine, theirs := os.NewFile(uintptr(fds[0]), "proxy-sync"), os.NewFile(uintptr(fds[1]), "proxy-sync")
	pa := ProxyArgs(upstream, socket)
	proxy := exec.Command(pa[0], pa[1:]...)
	proxy.Env = env
	proxy.Stderr = os.Stderr
	proxy.ExtraFiles = []*os.File{theirs}
	if err := proxy.Start(); err != nil {
		return fmt.Errorf("cannot start xdg-dbus-proxy: %w", err)
	}
	theirs.Close()
	mine.SetReadDeadline(time.Now().Add(10 * time.Second))
	buf := make([]byte, 1)
	if n, err := mine.Read(buf); n != 1 {
		proxy.Process.Kill()
		proxy.Wait()
		return fmt.Errorf("xdg-dbus-proxy did not get ready: %v", err)
	}
	if wrap != nil {
		if argv, err = wrap(argv); err != nil {
			proxy.Process.Kill()
			proxy.Wait()
			return err
		}
		if prog, err = exec.LookPath(argv[0]); err != nil {
			return err
		}
	}
	// Chrome inherits a copy of our end; when it exits, the proxy does too.
	if _, _, e := syscall.Syscall(syscall.SYS_FCNTL, mine.Fd(), syscall.F_DUPFD, 10); e != 0 {
		return e
	}
	// mine itself is closed on exec. Until then it must stay reachable: were
	// it collected first, its finalizer would close it, and the proxy would
	// exit before the copy above is made.
	err = syscall.Exec(prog, argv, WithBus(env, socket))
	runtime.KeepAlive(mine)
	return err
}

// WithBus is env with the session bus set to the proxy's socket.
func WithBus(env []string, socket string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, "DBUS_SESSION_BUS_ADDRESS=") {
			out = append(out, kv)
		}
	}
	abs, err := filepath.Abs(socket)
	if err != nil {
		abs = socket
	}
	return append(out, "DBUS_SESSION_BUS_ADDRESS=unix:path="+abs)
}
