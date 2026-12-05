package display

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/config"
)

// fakeProc is a /proc with the processes a test adds.
type fakeProc struct {
	t    *testing.T
	root string
}

func (p fakeProc) add(pid, ppid int, args []string, env map[string]string) {
	d := filepath.Join(p.root, strconv.Itoa(pid))
	if err := os.MkdirAll(d, 0o700); err != nil {
		p.t.Fatal(err)
	}
	os.WriteFile(filepath.Join(d, "cmdline"), []byte(strings.Join(args, "\x00")+"\x00"), 0o600)
	var e []string
	for k, v := range env {
		e = append(e, k+"="+v)
	}
	os.WriteFile(filepath.Join(d, "environ"), []byte(strings.Join(e, "\x00")), 0o600)
	os.WriteFile(filepath.Join(d, "stat"), []byte(fmt.Sprintf("%d (%s) S %d 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 100 0 0", pid,
		filepath.Base(args[0]), ppid)), 0o600)
}

// crdWorld has a Chrome Remote Desktop session as the Python daemon
// starts it: an Xvfb on :20 with ~/.Xauthority, and the host process
// whose environment names that display.
func crdWorld(t *testing.T) (*world, fakeProc) {
	w := newWorld(t)
	w.h.UID = os.Getuid() // the fake /proc's directories are the test's
	p := fakeProc{t: t, root: t.TempDir()}
	w.h.ScanRoot = p.root
	w.files[filepath.Join(w.h.Paths.ConfigHome, "chrome-remote-desktop")] = true
	return w, p
}

func (w *world) crdDesktop(n int, xauth string) {
	w.owners[n] = w.h.UID
	w.h.Answers = func(d, xa string) error {
		if d == fmt.Sprintf(":%d", n) && xa == xauth {
			return nil
		}
		return fmt.Errorf("refused %s with %s", d, xa)
	}
}

func TestChromeRemoteDesktop(t *testing.T) {
	daemon := []string{"/usr/bin/python3", "/opt/google/chrome-remote-desktop/chrome-remote-desktop", "--start",
		"--new-session"}
	t.Run("the daemon's Xvfb, with its -auth file", func(t *testing.T) {
		w, p := crdWorld(t)
		auth := "/home/someone/.Xauthority-crd"
		p.add(500, 1, daemon, nil)
		p.add(501, 500, []string{"Xvfb", ":20", "-auth", auth, "-nolisten", "tcp", "-noreset", "-screen", "0",
			"3840x2560x24"}, nil)
		w.crdDesktop(20, auth)
		d, xa, err := w.h.Choose(config.DisplayAuto, -1)
		if d != ":20" || xa != auth || err != nil {
			t.Errorf("%s %s %v", d, xa, err)
		}
	})
	t.Run("the daemon's Xorg", func(t *testing.T) {
		w, p := crdWorld(t)
		p.add(500, 1, daemon, nil)
		p.add(501, 500, []string{"/usr/lib/xorg/Xorg", ":21", "-auth", "/a/x", "-nolisten", "tcp", "-noreset",
			"-config", "/c"}, nil)
		w.crdDesktop(21, "/a/x")
		if d, _, err := w.h.Choose(config.DisplayAuto, -1); d != ":21" || err != nil {
			t.Errorf("%s %v", d, err)
		}
	})
	t.Run("the host process's environment", func(t *testing.T) {
		w, p := crdWorld(t)
		p.add(600, 1, []string{"/opt/google/chrome-remote-desktop/chrome-remote-desktop-host", "--host-config=-"},
			map[string]string{"DISPLAY": ":22", "XAUTHORITY": "/e/auth"})
		w.crdDesktop(22, "/e/auth")
		if d, xa, err := w.h.Choose(config.DisplayAuto, -1); d != ":22" || xa != "/e/auth" || err != nil {
			t.Errorf("%s %s %v", d, xa, err)
		}
	})
	t.Run("an Xvfb that is not Chrome Remote Desktop's is not used", func(t *testing.T) {
		w, p := crdWorld(t)
		p.add(500, 1, []string{"/bin/bash"}, nil)
		p.add(501, 500, []string{"Xvfb", ":23", "-auth", "/a/x"}, nil)
		w.crdDesktop(23, "/a/x")
		_, _, err := w.h.Choose(config.DisplayAuto, -1)
		if err == nil || !strings.Contains(err.Error(), "Chrome Remote Desktop: no session runs") {
			t.Errorf("%v", err)
		}
	})
	t.Run("not looked for when Chrome Remote Desktop is not set up", func(t *testing.T) {
		w, p := crdWorld(t)
		w.files = map[string]bool{}
		p.add(600, 1, []string{"/opt/google/chrome-remote-desktop/chrome-remote-desktop-host"},
			map[string]string{"DISPLAY": ":22"})
		w.crdDesktop(22, "")
		_, _, err := w.h.Choose(config.DisplayAuto, -1)
		if err == nil || !strings.Contains(err.Error(), "not set up") {
			t.Errorf("%v", err)
		}
	})
	t.Run("another user's processes are not looked at", func(t *testing.T) {
		w, p := crdWorld(t)
		w.h.UID = os.Getuid() + 1
		p.add(600, 1, []string{"/opt/google/chrome-remote-desktop/chrome-remote-desktop-host"},
			map[string]string{"DISPLAY": ":22"})
		w.crdDesktop(22, "")
		if _, _, err := w.h.Choose(config.DisplayAuto, -1); err == nil {
			t.Error("used another user's session")
		}
	})
	t.Run("its display must still be ours and answer", func(t *testing.T) {
		w, p := crdWorld(t)
		p.add(600, 1, []string{"/opt/google/chrome-remote-desktop/chrome-remote-desktop-host"},
			map[string]string{"DISPLAY": ":22", "XAUTHORITY": "/e/auth"})
		w.crdDesktop(22, "/e/auth")
		w.owners[22] = 0
		_, _, err := w.h.Choose(config.DisplayAuto, -1)
		if err == nil || !strings.Contains(err.Error(), "Chrome Remote Desktop :22") || !strings.Contains(err.Error(), "uid 0") {
			t.Errorf("%v", err)
		}
	})
	t.Run("the caller's DISPLAY comes first", func(t *testing.T) {
		w, p := crdWorld(t)
		p.add(600, 1, []string{"/opt/google/chrome-remote-desktop/chrome-remote-desktop-host"},
			map[string]string{"DISPLAY": ":22"})
		w.owners[0], w.owners[22] = w.h.UID, w.h.UID
		w.h.Answers = func(string, string) error { return nil }
		w.h.Env["DISPLAY"] = ":0"
		if d, _, _ := w.h.Choose(config.DisplayAuto, -1); d != ":0" {
			t.Errorf("%s", d)
		}
	})
}

// A "desktop" served by Xvfb (xvfb-run's, say), or by a Xephyr or a VNC
// server that is not claude-chrome's, is no desktop: no one sees it. The
// server is found by SO_PEERCRED; Chrome Remote Desktop's own Xvfb is the
// exception.
func TestDesktopServerKind(t *testing.T) {
	daemon := []string{"/usr/bin/python3", "/opt/google/chrome-remote-desktop/chrome-remote-desktop", "--start"}
	setup := func(t *testing.T) (*world, fakeProc) {
		w, p := crdWorld(t)
		p.add(600, 1, []string{"Xvfb", ":5", "-screen", "0", "1280x1024x24"}, nil)
		p.add(640, 1, []string{"/usr/bin/Xephyr", ":40", "-auth", "/elsewhere"}, nil)
		p.add(650, 1, []string{"/usr/bin/Xtigervnc", ":45", "-rfbport", "5945"}, nil)
		p.add(700, 1, []string{"/usr/lib/xorg/Xorg", ":0", "vt2"}, nil)
		p.add(500, 1, daemon, nil)
		p.add(520, 500, []string{"Xvfb", ":20", "-auth", "/a"}, nil)
		w.h.ServerPID = func(n int) (int, error) {
			if n == 6 {
				return 0, errors.New("its sockets are held by two processes")
			}
			return map[int]int{5: 600, 40: 640, 45: 650, 0: 700, 20: 520}[n], nil
		}
		w.h.Answers = func(string, string) error { return nil }
		for _, n := range []int{5, 6, 40, 45, 0, 20} {
			w.owners[n] = w.h.UID
		}
		return w, p
	}
	for _, tc := range []struct{ display, want string }{
		{":5", "Xvfb"}, {":6", "two processes"}, {":40", "Xephyr"}, {":45", "Xtigervnc"},
	} {
		t.Run(tc.display+" is refused, and the next candidate used", func(t *testing.T) {
			w, _ := setup(t)
			w.h.Env["DISPLAY"] = tc.display
			d, _, err := w.h.Choose(config.DisplayAuto, -1)
			if err != nil || d != ":20" {
				t.Errorf("%q %v", d, err)
			}
			delete(w.files, filepath.Join(w.h.Paths.ConfigHome, "chrome-remote-desktop"))
			_, _, err = w.h.Choose(config.DisplayAuto, -1)
			var nd *NoDesktop
			if !errors.As(err, &nd) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%v", err)
			}
		})
	}
	t.Run("a real Xorg is used", func(t *testing.T) {
		w, _ := setup(t)
		w.h.Env["DISPLAY"] = ":0"
		if d, _, err := w.h.Choose(config.DisplayAuto, -1); err != nil || d != ":0" {
			t.Errorf("%q %v", d, err)
		}
	})
}
