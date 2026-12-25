package display

import (
	"crypto/des"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chrome/sys"
	"github.com/mithro/go-claude-profile/internal/x11"
)

// vncKey is TigerVNC's fixed d3des key for password files,
// {23,82,107,6,35,78,88,7}, with each byte's bits reversed: d3des numbers
// a byte's bits from the low end, standard DES from the high end.
var vncKey = []byte{0xe8, 0x4a, 0xd6, 0x60, 0xc4, 0x72, 0x1a, 0xe0}

// ObfuscatePassword is a VNC password file's content for pw: its first 8
// bytes, zero-padded, DES-encrypted with the fixed key, as `vncpasswd -f`
// writes it. It is obfuscation, not encryption: the file's mode protects it.
func ObfuscatePassword(pw []byte) [8]byte {
	var in, out [8]byte
	copy(in[:], pw)
	c, _ := des.NewCipher(vncKey) // a fixed 8-byte key cannot fail
	c.Encrypt(out[:], in[:])
	return out
}

// DeobfuscatePassword is the password in a VNC password file's first 8
// bytes, without its zero padding.
func DeobfuscatePassword(b []byte) []byte {
	var in, out [8]byte
	copy(in[:], b)
	c, _ := des.NewCipher(vncKey)
	c.Decrypt(out[:], in[:])
	n := 0
	for n < 8 && out[n] != 0 {
		n++
	}
	return out[:n]
}

// passwordAlphabet has no characters that read alike (0/O, 1/l/I).
const passwordAlphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// writePasswordFile writes a new random 8-character VNC password (VNC
// uses only 8) to path, mode 0600, replacing the file whole: the password
// exists nowhere else.
func writePasswordFile(path string) error {
	pw := make([]byte, 8)
	raw := make([]byte, 8)
	for i := 0; i < len(pw); {
		if _, err := rand.Read(raw); err != nil {
			return err
		}
		for _, r := range raw {
			// Rejection sampling keeps the characters uniform.
			if int(r) < 256-256%len(passwordAlphabet) && i < len(pw) {
				pw[i] = passwordAlphabet[int(r)%len(passwordAlphabet)]
				i++
			}
		}
	}
	data := ObfuscatePassword(pw)
	clear(pw)
	tmp := path + ".new"
	os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data[:]); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// DefaultVNCBase is the lowest display number claude-chrome's own VNC
// server takes, unless display.vnc_display pins one.
const DefaultVNCBase = 50

// maxVNCDisplay keeps the suggested local port of the ssh tunnel at 59NN.
const maxVNCDisplay = 99

// maxSocketPath is the longest path a Unix socket can have (sun_path is
// 108 bytes with its terminating zero).
const maxSocketPath = 107

// PasswordFile is the VNC display's password file (0600, obfuscated as
// vncpasswd writes it).
func (h *Host) PasswordFile() string { return filepath.Join(h.Paths.DisplayDir(), "vncpasswd") }

// VNCSocket is the VNC display's RFB socket, 0600 in the 0700 display
// directory: the server has no TCP port, and viewers come through
// ssh -L to this socket.
func (h *Host) VNCSocket() string { return filepath.Join(h.Paths.DisplayDir(), "vnc.sock") }

// SocketInfo is the owner and mode of the Unix socket at path, and the pid
// listening on it (SO_PEERCRED).
func SocketInfo(path string) (uid, pid int, mode os.FileMode, err error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return 0, 0, 0, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, 0, fmt.Errorf("%s: no owner", path)
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return int(st.Uid), 0, fi.Mode(), nil
	}
	pid, _, err = x11.PeerPID(path)
	return int(st.Uid), pid, fi.Mode(), err
}

// vncProblem says why the running VNC server of st cannot be trusted, ""
// when it can: it must be the Xtigervnc started with this directory's
// cookie, password file and socket and nothing else to listen on, and its
// socket must be this user's, 0600, and held by that process.
func (h *Host) vncProblem(st *state.State) string {
	pid := st.PID(state.KeyVNC)
	args := h.Proc.Args(pid)
	if i := slices.IndexFunc(args, func(a string) bool { return filepath.Base(a) == "Xtigervnc" }); i >= 0 {
		args = args[i:]
	} else {
		return fmt.Sprintf("its server (pid %d) is not Xtigervnc", pid)
	}
	sock := h.VNCSocket()
	for _, a := range [][2]string{{"-auth", filepath.Join(h.Paths.DisplayDir(), "Xauthority")},
		{"-SecurityTypes", "VncAuth"}, {"-PasswordFile", h.PasswordFile()}, {"-rfbport", "-1"},
		{"-rfbunixpath", sock}, {"-rfbunixmode", "0600"}} {
		if got := argAfter(args, a[0]); got != a[1] {
			return fmt.Sprintf("its server (pid %d) runs with %s %q, not %q", pid, a[0], got, a[1])
		}
	}
	for _, a := range args {
		if a == "-interface" || a == "-localhost=0" || a == "-rfbport=" || strings.HasPrefix(a, "-rfbport=") {
			return fmt.Sprintf("its server (pid %d) runs with %s", pid, a)
		}
	}
	return h.socketProblem(pid)
}

// socketProblem says why the VNC socket is not one only this user can
// reach, held by pid.
func (h *Host) socketProblem(pid int) string {
	sock := h.VNCSocket()
	info := h.SocketInfo
	if info == nil {
		info = SocketInfo
	}
	uid, peer, mode, err := info(sock)
	switch {
	case err != nil:
		return fmt.Sprintf("its socket %s cannot be checked: %v", sock, err)
	case mode&os.ModeSocket == 0:
		return fmt.Sprintf("%s is not a socket", sock)
	case uid != h.UID:
		return fmt.Sprintf("its socket %s belongs to uid %d, not to this user", sock, uid)
	case mode.Perm()&0o077 != 0:
		return fmt.Sprintf("its socket %s has mode %#o, which lets other users connect", sock, mode.Perm())
	case peer != pid:
		return fmt.Sprintf("its socket %s is held by pid %d, not by the Xtigervnc (pid %d)", sock, peer, pid)
	}
	return ""
}

// argAfter is the argument after flag in args, "" when there is none.
func argAfter(args []string, flag string) string {
	i := slices.Index(args, flag)
	if i < 0 || i+1 >= len(args) {
		return ""
	}
	return args[i+1]
}

// authFileProblem says why an -auth file would leave an X server open,
// "" when it holds something: Xtigervnc started with a missing or empty one
// accepts every local client.
func authFileProblem(path string) string {
	fi, err := os.Stat(path)
	switch {
	case err != nil:
		return fmt.Sprintf("its cookie file %s is missing", path)
	case fi.Size() == 0:
		return fmt.Sprintf("its cookie file %s is empty", path)
	}
	return ""
}

// vncNumberProblem says why display n cannot be the VNC display, "" when
// it is free: no socket file, no lock file and nothing answering on either
// socket.
func (h *Host) vncNumberProblem(n int) string {
	switch {
	case h.Exists(fmt.Sprintf("%s/X%d", x11.SocketDir, n)):
		return "its X socket exists"
	case h.Exists(fmt.Sprintf("/tmp/.X%d-lock", n)):
		return "its X lock file exists"
	case len(h.PeerUIDs(n)) > 0:
		return "an X server answers on it"
	}
	return ""
}

// vncNumber is display.vnc_display if it is free, else the lowest free
// display from VNCBase up.
func (h *Host) vncNumber() (int, error) {
	if h.VNCDisplay != nil {
		n := *h.VNCDisplay
		if why := h.vncNumberProblem(n); why != "" {
			return 0, fmt.Errorf("display.vnc_display :%d cannot be used: %s; end what uses it, or pin another "+
				"number (or none) in config.local.json", n, why)
		}
		return n, nil
	}
	base := h.VNCBase
	if base == 0 {
		base = DefaultVNCBase
	}
	for n := base; n <= maxVNCDisplay; n++ {
		if h.vncNumberProblem(n) == "" {
			return n, nil
		}
	}
	return 0, fmt.Errorf("no free display from :%d to :%d for claude-chrome's own VNC server; set "+
		"display.vnc_display in config.local.json to one that is free", base, maxVNCDisplay)
}

// socketPathProblem says why the VNC socket's path cannot be a Unix
// socket's, "" when it can.
func (h *Host) socketPathProblem() string {
	limit := h.SocketPathMax
	if limit == 0 {
		limit = maxSocketPath
	}
	if p := h.VNCSocket(); len(p) > limit {
		return fmt.Sprintf("the VNC socket's path %s is too long for a Unix socket (%d bytes, at most %d); "+
			"set XDG_RUNTIME_DIR to a shorter directory", p, len(p), limit)
	}
	return ""
}

// startVNC starts claude-chrome's own VNC display: Xtigervnc with no TCP
// port, its RFB socket 0600 in the 0700 display directory, with a fresh
// password and cookie, then openbox on it if installed.
func (h *Host) startVNC(width, height int) (*state.State, error) {
	if _, err := h.Exec.LookPath("Xtigervnc"); err != nil {
		return nil, errors.New("Xtigervnc is not installed, and claude-chrome's own VNC display needs it: " +
			"sudo apt install tigervnc-standalone-server")
	}
	if why := h.socketPathProblem(); why != "" {
		return nil, errors.New(why)
	}
	dir := h.Paths.DisplayDir()
	n, err := h.vncNumber()
	if err != nil {
		return nil, err
	}
	auth, err := h.writeCookie(n)
	if err != nil {
		return nil, err
	}
	if why := authFileProblem(auth); why != "" {
		return nil, fmt.Errorf("not starting the VNC display :%d: %s, and it would take every local client", n, why)
	}
	pwf := h.PasswordFile()
	if err := writePasswordFile(pwf); err != nil {
		return nil, err
	}
	sock := h.VNCSocket()
	os.Remove(sock) // one a server that died left behind
	st := &state.State{Mode: state.ModeVNC, Display: n, RFBSocket: sock, BootID: h.Proc.Boot(), Starts: map[string]uint64{}}
	// -rfbport -1: no TCP port; viewers come through ssh -L to the 0600
	// socket. -nolisten tcp: X clients only through the Unix sockets.
	// -noreset: the server must survive its last client closing.
	cmd := h.Scoped([]string{"Xtigervnc", fmt.Sprintf(":%d", n), "-rfbport", "-1", "-rfbunixpath", sock,
		"-rfbunixmode", "0600", "-nolisten", "tcp", "-SecurityTypes", "VncAuth", "-PasswordFile", pwf, "-auth", auth,
		"-geometry", fmt.Sprintf("%dx%d", width, height), "-depth", "24", "-desktop", fmt.Sprintf("Claude Chrome :%d", n),
		"-noreset"}, nil, fmt.Sprintf("claude-chrome VNC display :%d", n))
	clean := map[string]string{"DISPLAY": "", "WAYLAND_DISPLAY": "", "XAUTHORITY": ""}
	pid, err := h.Exec.Spawn(sys.Cmd{Argv: cmd, Env: h.envList(clean)}, filepath.Join(dir, "vnc.log"))
	if err != nil {
		return nil, err
	}
	if err := h.Proc.Record(dir, st, state.KeyVNC, pid); err != nil {
		return nil, err
	}
	if !h.waitSocket(n) || !h.waitFile(sock) {
		h.StopRecorded(dir, st, []string{state.KeyVNC})
		return nil, fmt.Errorf("Xtigervnc :%d did not start; see %s", n, filepath.Join(dir, "vnc.log"))
	}
	why := h.ours(n)
	if why == "" {
		why = h.vncProblem(st)
	}
	if why != "" {
		h.StopRecorded(dir, st, []string{state.KeyVNC})
		return nil, fmt.Errorf("the VNC display :%d: %s; it was not used", n, why)
	}
	if _, err := h.Exec.LookPath("openbox"); err == nil {
		wm := h.Scoped([]string{"openbox", "--sm-disable"}, nil, fmt.Sprintf("claude-chrome window manager :%d", n))
		pid, err := h.Exec.Spawn(sys.Cmd{Argv: wm, Env: h.envList(map[string]string{"DISPLAY": fmt.Sprintf(":%d", n),
			"WAYLAND_DISPLAY": "", "XAUTHORITY": auth})}, filepath.Join(dir, "wm.log"))
		if err != nil {
			h.Warn("could not start openbox on :%d: %v", n, err)
		} else if err := h.Proc.Record(dir, st, state.KeyWM, pid); err != nil {
			return nil, err
		}
	}
	return st, nil
}

// waitSocket waits up to 10 s for display n's socket file.
func (h *Host) waitSocket(n int) bool { return h.waitFile(fmt.Sprintf("%s/X%d", x11.SocketDir, n)) }

// waitFile waits up to 10 s for path to exist.
func (h *Host) waitFile(path string) bool {
	for range 50 {
		if h.Exists(path) {
			return true
		}
		h.Sleep(200 * time.Millisecond)
	}
	return false
}

// Access is how the user sees a VNC display from their own computer: an
// ssh tunnel from a local port (59NN suggested; any free one will do) to
// its socket, and a viewer; "" for a Xephyr, which is a window on a
// desktop. The password stays in its file.
func (h *Host) Access(st *state.State) string {
	if st == nil || st.Mode != state.ModeVNC {
		return ""
	}
	host := h.Hostname
	if host == "" {
		host = "HOST"
	}
	sock := st.RFBSocket
	if sock == "" {
		sock = h.VNCSocket()
	}
	port := 5900 + st.Display
	p := h.PasswordFile()
	return fmt.Sprintf("The nested display :%d is claude-chrome's own VNC server (there is no desktop to nest it "+
		"in), on the Unix socket %s and no TCP port. To see it from your computer, tunnel a local port "+
		"(%d here; any free one) to that socket:\n  ssh -L %d:%s %s\n  vncviewer localhost::%d\n"+
		"Its password is in %s on %s, in vncpasswd's format, and is not shown here: read it over ssh into a "+
		"file of your own and give that to the viewer:\n  (umask 077; ssh %s cat %s > vncpasswd-%s)\n"+
		"  vncviewer -passwd vncpasswd-%s localhost::%d",
		st.Display, sock, port, port, sock, host, port, p, host, host, p, host, host, port)
}

// VNCPlan is the display number and socket a new VNC display would take,
// or why it cannot start.
func (h *Host) VNCPlan() (int, string, error) {
	if why := h.socketPathProblem(); why != "" {
		return 0, "", errors.New(why)
	}
	n, err := h.vncNumber()
	return n, h.VNCSocket(), err
}
