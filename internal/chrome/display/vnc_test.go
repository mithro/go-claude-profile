package display

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chrome/sys"
	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/x11"
)

// The VNC password file is TigerVNC's: the password, zero-padded to 8
// bytes, DES-encrypted with d3des's fixed key. The vector is `printf
// dummy-pw | vncpasswd -f`.
func TestObfuscatePassword(t *testing.T) {
	got := ObfuscatePassword([]byte("dummy-pw"))
	want := []byte{0xbb, 0x33, 0x03, 0x36, 0x12, 0x92, 0xca, 0xbe}
	if !bytes.Equal(got[:], want) {
		t.Errorf("%x, want %x", got, want)
	}
	if back := DeobfuscatePassword(got[:]); string(back) != "dummy-pw" {
		t.Errorf("round trip %q", back)
	}
	short := ObfuscatePassword([]byte("ab"))
	if back := DeobfuscatePassword(short[:]); string(back) != "ab" {
		t.Errorf("short %q", back)
	}
}

func TestPasswordFile(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, p := range []string{a, b} {
		if err := writePasswordFile(p); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(p)
		if err != nil || fi.Mode().Perm() != 0o600 || fi.Size() != 8 {
			t.Fatalf("%v %v", fi, err)
		}
		data, _ := os.ReadFile(p)
		pw := DeobfuscatePassword(data)
		if len(pw) != 8 {
			t.Errorf("password of %d characters", len(pw))
		}
		for _, c := range pw {
			if !bytes.ContainsRune([]byte(passwordAlphabet), rune(c)) {
				t.Errorf("character %q not from the alphabet", c)
			}
		}
	}
	da, _ := os.ReadFile(a)
	db, _ := os.ReadFile(b)
	if bytes.Equal(da, db) {
		t.Error("two password files are the same")
	}
	// An existing file is replaced, not appended to or followed.
	if err := writePasswordFile(a); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(a); fi.Size() != 8 {
		t.Errorf("size %d", fi.Size())
	}
}

// vncWorld is a world without a desktop, whose Xtigervnc makes its sockets
// when spawned, as Xephyr does there.
func vncWorld(t *testing.T) *world {
	w := newWorld(t)
	w.h.VNCBase = 50
	w.h.SocketPathMax = 4096 // t.TempDir() paths are long
	w.sock = sockInfo{uid: 1000, mode: os.ModeSocket | 0o600}
	spawn := w.exec.OnSpawn
	w.exec.OnSpawn = func(c sys.Cmd) error {
		for i, a := range c.Argv {
			if a == "Xtigervnc" {
				n, _ := strconv.Atoi(strings.TrimPrefix(c.Argv[i+1], ":"))
				w.files[fmt.Sprintf("%s/X%d", x11.SocketDir, n)] = true
				w.files[argAfter(c.Argv, "-rfbunixpath")] = true
				w.owners[n] = w.xephyrUID
			}
		}
		return spawn(c)
	}
	w.h.SocketInfo = func(path string) (uid, pid int, mode os.FileMode, err error) {
		if !w.files[path] {
			return 0, 0, 0, os.ErrNotExist
		}
		s := w.sock
		if s.pid == 0 {
			if st, _ := state.Load(w.h.Paths.DisplayDir()); st != nil {
				s.pid = st.VNC
			}
		}
		return s.uid, s.pid, s.mode, nil
	}
	return w
}

type sockInfo struct {
	uid, pid int
	mode     os.FileMode
}

func (w *world) spawnedArgv(prog string) []string {
	for _, s := range w.exec.Spawned {
		if slices.Contains(s.Cmd.Argv, prog) {
			return s.Cmd.Argv
		}
	}
	return nil
}

func TestVNCDisplay(t *testing.T) {
	t.Run("vnc mode starts Xtigervnc with a password, a cookie and openbox", func(t *testing.T) {
		w := vncWorld(t)
		w.desktop(0) // a desktop exists, but vnc mode does not use it
		w.h.Env["DISPLAY"] = ":0"
		st, err := w.h.Ensure(config.DisplayVNC, 1280, 800)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode != state.ModeVNC || st.Display != 50 || st.RFBSocket != w.h.VNCSocket() || st.VNC == 0 || st.WM == 0 {
			t.Fatalf("%+v", st)
		}
		v := w.spawnedArgv("Xtigervnc")
		if v[0] != "systemd-run" {
			t.Errorf("not in a scope: %v", v)
		}
		v = v[slices.Index(v, "Xtigervnc"):]
		// No TCP port at all: viewers come through ssh -L to the 0600
		// socket in the 0700 display directory.
		for _, want := range [][]string{{"Xtigervnc", ":50"}, {"-rfbport", "-1"}, {"-rfbunixpath", w.h.VNCSocket()},
			{"-rfbunixmode", "0600"}, {"-nolisten", "tcp"}, {"-SecurityTypes", "VncAuth"}, {"-geometry", "1280x800"},
			{"-noreset"}} {
			i := slices.Index(v, want[0])
			if i < 0 || !slices.Equal(v[i:i+len(want)], want) {
				t.Errorf("%v not in %v", want, v)
			}
		}
		auth, pwf := argAfter(v, "-auth"), argAfter(v, "-PasswordFile")
		if auth != w.h.NestedXAuthority() || pwf != w.h.PasswordFile() {
			t.Errorf("auth %q password %q", auth, pwf)
		}
		for _, p := range []string{auth, pwf} {
			fi, err := os.Stat(p)
			if err != nil || fi.Mode().Perm() != 0o600 || fi.Size() == 0 {
				t.Errorf("%s: %v %v", p, fi, err)
			}
		}
		// Neither secret is on a command line or in an environment.
		pw, _ := os.ReadFile(pwf)
		plain := string(DeobfuscatePassword(pw))
		data, _ := os.ReadFile(auth)
		cookie := fmt.Sprintf("%x", x11.FindCookie(data, 50, "testhost").Data)
		for _, s := range w.exec.Spawned {
			all := strings.Join(append(slices.Clone(s.Cmd.Argv), s.Cmd.Env...), " ")
			if strings.Contains(all, plain) || strings.Contains(all, cookie) || strings.Contains(all, fmt.Sprintf("%x", pw)) {
				t.Errorf("a secret in %v", s.Cmd.Argv)
			}
			if slices.Contains(s.Cmd.Env, "DISPLAY=:0") {
				t.Errorf("started with the desktop's DISPLAY: %v", s.Cmd.Argv)
			}
		}
		wm := w.spawnedArgv("openbox")
		if wm == nil || !slices.Contains(w.exec.Spawned[1].Cmd.Env, "DISPLAY=:50") ||
			!slices.Contains(w.exec.Spawned[1].Cmd.Env, "XAUTHORITY="+auth) {
			t.Errorf("openbox %v", w.exec.Spawned[1].Cmd)
		}
		if slices.Contains(w.spawned(), "clipbridge") || slices.Contains(w.spawned(), "Xephyr") {
			t.Errorf("spawned %v", w.spawned())
		}
		// Reused, not started again.
		again, err := w.h.Ensure(config.DisplayVNC, 1280, 800)
		if err != nil || again.VNC != st.VNC || len(w.exec.Spawned) != 2 {
			t.Errorf("%+v %v %d", again, err, len(w.exec.Spawned))
		}
		if n, ok := w.h.ServerDisplay(); !ok || n != 50 {
			t.Errorf("ServerDisplay %d %v", n, ok)
		}
		// Stopping removes both secrets.
		w.h.StopRecorded(w.h.Paths.DisplayDir(), st, ServerKeys)
		for _, p := range []string{auth, pwf} {
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Errorf("%s left: %v", p, err)
			}
		}
	})
	t.Run("auto without a desktop uses the VNC display", func(t *testing.T) {
		w := vncWorld(t)
		var warned []string
		w.h.Warn = func(f string, a ...any) { warned = append(warned, fmt.Sprintf(f, a...)) }
		st, err := w.h.Ensure(config.DisplayAuto, 10, 10)
		if err != nil || st.Mode != state.ModeVNC {
			t.Fatalf("%+v %v", st, err)
		}
		if len(warned) != 1 || !strings.Contains(warned[0], "own VNC display") {
			t.Errorf("%v", warned)
		}
	})
	t.Run("auto with a desktop still nests Xephyr", func(t *testing.T) {
		w := vncWorld(t)
		w.desktop(0)
		w.h.Env["DISPLAY"] = ":0"
		st, err := w.h.Ensure(config.DisplayAuto, 10, 10)
		if err != nil || st.Mode != "" || st.Xephyr == 0 {
			t.Fatalf("%+v %v", st, err)
		}
	})
	t.Run("xephyr mode without a desktop refuses", func(t *testing.T) {
		w := vncWorld(t)
		if _, err := w.h.Ensure(config.DisplayXephyr, 10, 10); err == nil || !strings.Contains(err.Error(), "display.mode is xephyr") {
			t.Errorf("%v", err)
		}
		if len(w.exec.Spawned) != 0 {
			t.Errorf("spawned %v", w.spawned())
		}
	})
	t.Run("without openbox, no window manager", func(t *testing.T) {
		w := vncWorld(t)
		w.exec.Missing = []string{"openbox"}
		st, err := w.h.Ensure(config.DisplayVNC, 10, 10)
		if err != nil || st.WM != 0 || len(w.exec.Spawned) != 1 {
			t.Errorf("%+v %v", st, err)
		}
	})
	t.Run("missing Xtigervnc names the package", func(t *testing.T) {
		w := vncWorld(t)
		w.exec.Missing = []string{"Xtigervnc"}
		_, err := w.h.Ensure(config.DisplayAuto, 10, 10)
		if err == nil || !strings.Contains(err.Error(), "sudo apt install tigervnc-standalone-server") ||
			!strings.Contains(err.Error(), "no desktop") {
			t.Errorf("%v", err)
		}
	})
	t.Run("used numbers are skipped", func(t *testing.T) {
		w := vncWorld(t)
		w.files[x11.SocketDir+"/X50"] = true
		w.files["/tmp/.X51-lock"] = true
		w.owners[52] = 1000 // answers on its abstract socket only
		st, err := w.h.Ensure(config.DisplayVNC, 10, 10)
		if err != nil || st.Display != 53 {
			t.Errorf("%+v %v", st, err)
		}
	})
	t.Run("a pinned display is used, and refused when in use", func(t *testing.T) {
		w := vncWorld(t)
		n := 77
		w.h.VNCDisplay = &n
		st, err := w.h.Ensure(config.DisplayVNC, 10, 10)
		if err != nil || st.Display != 77 {
			t.Errorf("%+v %v", st, err)
		}
		w = vncWorld(t)
		w.h.VNCDisplay = &n
		w.files["/tmp/.X77-lock"] = true
		if _, err := w.h.Ensure(config.DisplayVNC, 10, 10); err == nil || !strings.Contains(err.Error(), "vnc_display :77") ||
			!strings.Contains(err.Error(), "lock file") || !strings.HasSuffix(err.Error(), "or pin another number (or none) in config.local.json") {
			t.Errorf("%v", err)
		}
	})
	t.Run("no free display", func(t *testing.T) {
		w := vncWorld(t)
		w.h.VNCBase = 98
		w.owners[98], w.owners[99] = 0, 1000
		if _, err := w.h.Ensure(config.DisplayVNC, 10, 10); err == nil || !strings.Contains(err.Error(), "no free display") ||
			!strings.Contains(err.Error(), "set display.vnc_display in config.local.json to one that is free") {
			t.Errorf("%v", err)
		}
	})
	t.Run("another user's server on the new number is refused", func(t *testing.T) {
		w := vncWorld(t)
		w.xephyrUID = 0
		_, err := w.h.Ensure(config.DisplayVNC, 10, 10)
		if err == nil || !strings.Contains(err.Error(), "uid 0") {
			t.Fatalf("%v", err)
		}
		if st, _ := state.Load(w.h.Paths.DisplayDir()); st != nil {
			t.Errorf("state left: %+v", st)
		}
		if w.spawnedArgv("openbox") != nil {
			t.Error("openbox started on it")
		}
	})
	t.Run("a reused display is checked again: owner and cookie", func(t *testing.T) {
		w := vncWorld(t)
		st, err := w.h.Ensure(config.DisplayVNC, 10, 10)
		if err != nil {
			t.Fatal(err)
		}
		w.owners[st.Display] = 0
		if _, err := w.h.Ensure(config.DisplayVNC, 10, 10); err == nil || !strings.Contains(err.Error(), "uid 0") {
			t.Errorf("%v", err)
		}
		w.owners[st.Display] = 1000
		os.WriteFile(w.h.NestedXAuthority(), nil, 0o600)
		_, err = w.h.Ensure(config.DisplayVNC, 10, 10)
		if err == nil || !strings.Contains(err.Error(), "empty") || !strings.Contains(err.Error(), "every local client") {
			t.Errorf("%v", err)
		}
		os.Remove(filepath.Join(w.h.Paths.DisplayDir(), "Xauthority"))
		if _, err := w.h.Ensure(config.DisplayVNC, 10, 10); err == nil || !strings.Contains(err.Error(), "missing") {
			t.Errorf("%v", err)
		}
	})
	t.Run("a reused server is checked again: its arguments and its socket", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			bend func(w *world, st *state.State)
			want string
		}{
			{"another server's arguments", func(w *world, st *state.State) {
				// A server of ours, but started with another password file.
				pid, err := w.exec.StandIn("/usr/bin/Xtigervnc", ":50", "-rfbport", "-1", "-rfbunixpath", w.h.VNCSocket(),
					"-SecurityTypes", "VncAuth", "-PasswordFile", "/elsewhere", "-auth", w.h.NestedXAuthority())
				if err != nil {
					t.Fatal(err)
				}
				w.h.Proc.Record(w.h.Paths.DisplayDir(), st, state.KeyVNC, pid)
			}, "-PasswordFile"},
			{"a socket others can use", func(w *world, _ *state.State) { w.sock.mode = os.ModeSocket | 0o666 }, "mode"},
			{"a socket of another user", func(w *world, _ *state.State) { w.sock.uid = 0 }, "uid 0"},
			{"a socket another process listens on", func(w *world, _ *state.State) { w.sock.pid = 1 }, "pid 1"},
			{"no socket", func(w *world, _ *state.State) { delete(w.files, w.h.VNCSocket()) }, "vnc.sock"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				w := vncWorld(t)
				st, err := w.h.Ensure(config.DisplayVNC, 10, 10)
				if err != nil {
					t.Fatal(err)
				}
				tc.bend(w, st)
				if _, err := w.h.Ensure(config.DisplayVNC, 10, 10); err == nil || !strings.Contains(err.Error(), tc.want) ||
					!strings.Contains(err.Error(), "stop-display") {
					t.Errorf("%v", err)
				}
			})
		}
	})
	t.Run("a socket of a new server that others can use stops it", func(t *testing.T) {
		w := vncWorld(t)
		w.sock.mode = os.ModeSocket | 0o660
		if _, err := w.h.Ensure(config.DisplayVNC, 10, 10); err == nil || !strings.Contains(err.Error(), "mode") {
			t.Errorf("%v", err)
		}
		if st, _ := state.Load(w.h.Paths.DisplayDir()); st != nil {
			t.Errorf("state left: %+v", st)
		}
	})
	t.Run("a socket path too long for a Unix socket is refused before starting", func(t *testing.T) {
		w := vncWorld(t)
		w.h.SocketPathMax = 0 // the real limit
		// A runtime directory too long for any Unix socket path (108 bytes
		// on Linux), whatever length t.TempDir() happens to give.
		w.h.Paths.Runtime = filepath.Join(w.h.Paths.Runtime, strings.Repeat("r", 120))
		if len(w.h.VNCSocket()) <= 108 {
			t.Fatalf("socket path %q is not too long", w.h.VNCSocket())
		}
		if _, err := w.h.Ensure(config.DisplayVNC, 10, 10); err == nil || !strings.Contains(err.Error(), "too long") {
			t.Errorf("%v", err)
		}
		if w.spawnedArgv("Xtigervnc") != nil {
			t.Error("started")
		}
	})
	t.Run("a cookie file that cannot be made stops it before Xtigervnc starts", func(t *testing.T) {
		w := vncWorld(t)
		// A directory with something in it where the cookie file goes:
		// renaming the new cookie file onto it fails.
		dir := w.h.Paths.DisplayDir()
		if err := state.MkPrivateDir(filepath.Join(dir, "Xauthority", "x")); err != nil {
			t.Fatal(err)
		}
		if _, err := w.h.Ensure(config.DisplayVNC, 10, 10); err == nil {
			t.Error("no error")
		}
		if w.spawnedArgv("Xtigervnc") != nil {
			t.Error("Xtigervnc started without a cookie")
		}
	})
	t.Run("a cookie file that cannot be made is a hard error", func(t *testing.T) {
		if why := authFileProblem(filepath.Join(t.TempDir(), "none")); !strings.Contains(why, "missing") {
			t.Errorf("%q", why)
		}
		empty := filepath.Join(t.TempDir(), "empty")
		os.WriteFile(empty, nil, 0o600)
		if why := authFileProblem(empty); !strings.Contains(why, "empty") {
			t.Errorf("%q", why)
		}
	})
}

func TestAccess(t *testing.T) {
	w := vncWorld(t)
	if a := w.h.Access(&state.State{Display: 41}); a != "" {
		t.Errorf("Xephyr: %q", a)
	}
	st, err := w.h.Ensure(config.DisplayVNC, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	a := w.h.Access(st)
	for _, want := range []string{"ssh -L 5950:" + w.h.VNCSocket() + " testhost", "vncviewer localhost::5950",
		w.h.PasswordFile(), "cat"} {
		if !strings.Contains(a, want) {
			t.Errorf("%q not in %q", want, a)
		}
	}
	pw, _ := os.ReadFile(w.h.PasswordFile())
	if strings.Contains(a, string(DeobfuscatePassword(pw))) {
		t.Error("the password is in the access text")
	}
}
