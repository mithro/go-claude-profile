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
// program (and any child that keeps fd 3 open): it is its child, and it
// exits when the other end of its fd closes.
func Exec(upstream, socket string, argv, env []string) error {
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
	// Chrome inherits our end; when it exits, the proxy does too.
	if _, _, e := syscall.Syscall(syscall.SYS_FCNTL, mine.Fd(), syscall.F_SETFD, 0); e != 0 {
		return e
	}
	err = syscall.Exec(prog, argv, WithBus(env, socket))
	// Exec returns only on failure. Until then mine must stay reachable: were
	// it collected first, its finalizer would close the descriptor Chrome is
	// to inherit, and the proxy would exit at once.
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
