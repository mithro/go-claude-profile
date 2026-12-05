package launcher

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/chrome/sys"
	"github.com/mithro/go-claude-profile/internal/config"
)

// doctorWorld answers what doctor asks the host: Chrome's version, the
// user manager and linger.
func doctorWorld(t *testing.T, linger string) *world {
	w := newWorld(t)
	w.exec.Answer = func(c sys.Cmd) sys.Result {
		switch strings.Join(c.Argv, " ") {
		case "/usr/bin/google-chrome --version":
			return sys.Result{Stdout: "Google Chrome 156.0.1.2 \n"}
		case "systemctl --user is-system-running":
			return sys.Result{Stdout: "running\n"}
		case "loginctl show-user 1000 -p Linger --value":
			return sys.Result{Stdout: linger + "\n"}
		}
		return w.answer(c)
	}
	return w
}

func (w *world) doctor(cfgErr error) (string, int) {
	w.out.Reset()
	err := w.l.Doctor(cfgErr)
	return w.out.String(), ExitCode(err)
}

func TestDoctor(t *testing.T) {
	t.Run("a desktop host with everything", func(t *testing.T) {
		w := doctorWorld(t, "no")
		out, code := w.doctor(nil)
		if code != 0 {
			t.Errorf("exit %d\n%s", code, out)
		}
		for _, want := range []string{"display   ok       auto: nest Xephyr in :0", "google-chrome ok       Google Chrome 156.0.1.2",
			"Xephyr", "xdg-dbus-proxy", "xclip", "systemd   ok", "linger    warn", "claude    ok",
			"work      account a@example.com, not made yet", "chat      purpose chat (only chat.example.org)"} {
			if !strings.Contains(out, want) {
				t.Errorf("%q not in\n%s", want, out)
			}
		}
		if strings.Contains(out, "Xtigervnc MISSING") {
			t.Errorf("VNC is not needed here:\n%s", out)
		}
	})
	for _, tc := range []struct {
		name, mode, linger string
		missing            []string
		want               string
		code               int
	}{
		{"xephyr mode without Xephyr", config.DisplayXephyr, "no", []string{"Xephyr"},
			"Xephyr    MISSING  sudo apt install xserver-xephyr", 1},
		{"xephyr mode without xclip", config.DisplayXephyr, "no", []string{"xclip"},
			"xclip     MISSING  sudo apt install xclip", 1},
		{"vnc mode without Xtigervnc", config.DisplayVNC, "yes", []string{"Xtigervnc"},
			"Xtigervnc MISSING  sudo apt install tigervnc-standalone-server", 1},
		{"vnc mode without openbox only warns", config.DisplayVNC, "yes", []string{"openbox"},
			"openbox   warn     sudo apt install openbox", 0},
		{"vnc mode without linger", config.DisplayVNC, "no", nil, "linger    MISSING  loginctl enable-linger", 1},
		{"vnc mode does not need Xephyr or xclip", config.DisplayVNC, "yes", []string{"Xephyr", "xclip"},
			"display   ok       vnc: claude-chrome's own VNC display", 0},
		{"no proxy", config.DisplayAuto, "no", []string{"xdg-dbus-proxy"},
			"xdg-dbus-proxy MISSING  sudo apt install xdg-dbus-proxy", 1},
		{"no Chrome", config.DisplayAuto, "no", []string{"google-chrome"}, "google-chrome MISSING", 1},
		{"no claude", config.DisplayAuto, "no", []string{"claude"}, "claude    MISSING", 1},
		{"no sqlite3 only warns", config.DisplayAuto, "no", []string{"sqlite3"}, "sqlite3   warn     sudo apt install sqlite3", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := doctorWorld(t, tc.linger)
			w.l.Cfg.Display.Mode = tc.mode
			w.exec.Missing = tc.missing
			out, code := w.doctor(nil)
			if code != tc.code || !strings.Contains(out, tc.want) {
				t.Errorf("exit %d, want %d; %q not in\n%s", code, tc.code, tc.want, out)
			}
		})
	}
	t.Run("auto without a desktop needs VNC", func(t *testing.T) {
		w := doctorWorld(t, "yes")
		delete(w.l.Env, "DISPLAY")
		w.exec.Missing = []string{"Xtigervnc"}
		out, code := w.doctor(nil)
		if code != 1 || !strings.Contains(out, "auto: no desktop, so claude-chrome's own VNC display") ||
			!strings.Contains(out, "Xtigervnc MISSING") {
			t.Errorf("exit %d\n%s", code, out)
		}
	})
	t.Run("vnc mode names the display and socket it would take", func(t *testing.T) {
		w := doctorWorld(t, "yes")
		w.l.Cfg.Display.Mode = config.DisplayVNC
		out, code := w.doctor(nil)
		want := "vnc       ok       would take display :50, its viewers through ssh -L 5950:" + w.l.Disp.VNCSocket()
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("exit %d; %q not in\n%s", code, want, out)
		}
	})
	t.Run("a pinned vnc_display in use fails", func(t *testing.T) {
		w := doctorWorld(t, "yes")
		w.l.Cfg.Display.Mode = config.DisplayVNC
		n := 77
		w.l.Disp.VNCDisplay = &n
		w.files["/tmp/.X77-lock"] = true
		out, code := w.doctor(nil)
		if code != 1 || !strings.Contains(out, "vnc       FAIL     display.vnc_display :77 cannot be used: its X lock file exists") {
			t.Errorf("exit %d\n%s", code, out)
		}
	})
	t.Run("Chrome Remote Desktop set up, but no session", func(t *testing.T) {
		w := doctorWorld(t, "yes")
		delete(w.l.Env, "DISPLAY")
		w.files[filepath.Join(w.l.Paths.ConfigHome, "chrome-remote-desktop")] = true
		w.l.Disp.ScanRoot = t.TempDir() // no processes
		out, _ := w.doctor(nil)
		if !strings.Contains(out, "crd       warn     Chrome Remote Desktop is set up, but no session runs") {
			t.Errorf("%s", out)
		}
	})
	t.Run("no user manager", func(t *testing.T) {
		w := doctorWorld(t, "no")
		inner := w.exec.Answer
		w.exec.Answer = func(c sys.Cmd) sys.Result {
			if strings.Join(c.Argv, " ") == "systemctl --user is-system-running" {
				return sys.Result{Stdout: "offline\n", Code: 1}
			}
			return inner(c)
		}
		if out, code := w.doctor(nil); code != 1 || !strings.Contains(out, "systemd   MISSING") {
			t.Errorf("exit %d\n%s", code, out)
		}
	})
	t.Run("a config that does not load", func(t *testing.T) {
		w := doctorWorld(t, "no")
		out, code := w.doctor(errors.New("config.json: unknown field \"x\""))
		if code != 1 || !strings.Contains(out, `config    MISSING  config.json: unknown field "x"`) {
			t.Errorf("exit %d\n%s", code, out)
		}
	})
	t.Run("running Chromes and their display", func(t *testing.T) {
		w := doctorWorld(t, "no")
		w.loggedIn["work"] = true
		if err := w.start("work", CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		st := w.l.running(w.chrome("work"))
		out, _ := w.doctor(nil)
		for _, want := range []string{"display   ok       auto: the nested display :70 runs (Xephyr)",
			"work      account a@example.com, made, running pid ", "theme: missing"} {
			if !strings.Contains(out, want) {
				t.Errorf("%q not in\n%s", want, out)
			}
		}
		_ = st
	})
}
