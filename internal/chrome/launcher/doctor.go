package launcher

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/display"
	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chrome/sys"
	"github.com/mithro/go-claude-profile/internal/config"
)

// Doctor statuses.
const (
	docOK      = "ok"
	docMissing = "MISSING" // required for this host's display mode: exit 1
	docWarn    = "warn"    // optional; something will not work
	docUnused  = "-"       // not needed in this mode
	docFail    = "FAIL"    // would not work as configured: exit 1
)

type doctorLine struct{ what, status, detail string }

// Doctor prints, for this host, what the display mode in use (or the
// configured one) needs and whether it is there, with the install line for
// what is missing, then each configured Chrome. It fails (exit 1) when
// something required is missing. cfgErr is config.json's load error. It
// installs nothing.
func (l *Launcher) Doctor(cfgErr error) error {
	var lines []doctorLine
	add := func(what, status, format string, args ...any) {
		lines = append(lines, doctorLine{what, status, fmt.Sprintf(format, args...)})
	}
	if cfgErr != nil {
		add("config", docMissing, "%v", cfgErr)
	} else {
		add("config", docOK, "%s", config.Path(l.Env, l.Paths.Home))
	}

	mode := l.Cfg.Display.Mode
	if mode == "" {
		mode = config.DisplayAuto
	}
	kind := l.doctorDisplay(mode, add)
	if kind == config.DisplayVNC && l.Disp.Server() == nil {
		if n, sock, err := l.Disp.VNCPlan(); err != nil {
			add("vnc", docFail, "%v", err)
		} else {
			add("vnc", docOK, "would take display :%d, its viewers through ssh -L %d:%s %s", n, 5900+n, sock,
				orNone(l.Disp.Hostname))
		}
	}

	need := func(on bool) string {
		if on {
			return docMissing
		}
		return docUnused
	}
	prog := func(name, missing, fix string) {
		if _, err := l.Exec.LookPath(name); err == nil {
			add(name, docOK, "")
		} else {
			add(name, missing, "%s", fix)
		}
	}
	if path, err := l.Exec.LookPath(l.Chrome); err != nil {
		add(l.Chrome, docMissing, "install google-chrome-stable from Google's apt repository (https://www.google.com/chrome/)")
	} else {
		v := "installed"
		if r, err := l.Exec.Run(sys.Cmd{Argv: []string{path, "--version"}, Env: l.Disp.EnvList(nil),
			Timeout: 20 * time.Second}); err == nil && r.Code == 0 {
			v = strings.TrimSpace(r.Stdout)
		}
		add(l.Chrome, docOK, "%s", v)
	}
	prog("Xephyr", need(kind == config.DisplayXephyr), "sudo apt install xserver-xephyr")
	prog("Xtigervnc", need(kind == config.DisplayVNC), "sudo apt install tigervnc-standalone-server")
	openbox := docUnused
	if kind == config.DisplayVNC {
		openbox = docWarn // without a window manager, windows cannot be moved
	}
	prog("openbox", openbox, "sudo apt install openbox")
	prog("xdg-dbus-proxy", docMissing, "sudo apt install xdg-dbus-proxy")
	prog("xclip", need(kind == config.DisplayXephyr), "sudo apt install xclip")
	prog("sqlite3", docWarn, "sudo apt install sqlite3 (copying a profile of your own Chrome needs it)")

	if r, err := l.Exec.Run(sys.Cmd{Argv: []string{"systemctl", "--user", "is-system-running"}, Env: l.Disp.EnvList(nil),
		Timeout: 10 * time.Second}); err == nil && (strings.TrimSpace(r.Stdout) == "running" || strings.TrimSpace(r.Stdout) == "degraded") {
		add("systemd", docOK, "user manager %s", strings.TrimSpace(r.Stdout))
	} else {
		add("systemd", docMissing, "no systemd user manager runs for you, and Chromes run in its scopes: "+
			"sudo apt install systemd dbus-user-session, then log in again")
	}
	linger := docWarn
	if kind == config.DisplayVNC {
		linger = docMissing
	}
	if r, err := l.Exec.Run(sys.Cmd{Argv: []string{"loginctl", "show-user", strconv.Itoa(l.Disp.UID), "-p", "Linger",
		"--value"}, Env: l.Disp.EnvList(nil), Timeout: 10 * time.Second}); err == nil && strings.TrimSpace(r.Stdout) == "yes" {
		add("linger", docOK, "")
	} else {
		add("linger", linger, "loginctl enable-linger (otherwise the Chromes end when your last login does)")
	}
	if _, err := l.sessionBus(); err != nil {
		add("bus", docMissing, "no session bus: sudo apt install dbus-user-session, then log in again")
	} else {
		add("bus", docOK, "")
	}
	if path, err := l.findClaude(); err != nil {
		add("claude", docMissing, "%v: install Claude Code (https://claude.com/claude-code)", err)
	} else {
		add("claude", docOK, "%s", path)
	}

	l.say("claude-chrome doctor on %s", orNone(l.Disp.Hostname))
	missing := 0
	for _, d := range lines {
		if d.status == docMissing || d.status == docFail {
			missing++
		}
		l.say("%s", strings.TrimRight(fmt.Sprintf("%-9s %-8s %s", d.what, d.status, d.detail), " "))
	}
	if names := l.Cfg.ChromeNames(); len(names) > 0 {
		l.say("chromes:")
		for _, n := range names {
			l.say("%s", l.doctorChrome(n))
		}
	}
	if missing > 0 {
		l.say("%d required thing(s) missing or failing (MISSING or FAIL above)", missing)
		return &Exit{1}
	}
	return nil
}

// doctorDisplay reports which display the Chromes are (or would be) on,
// and returns its kind: config.DisplayXephyr or config.DisplayVNC.
func (l *Launcher) doctorDisplay(mode string, add func(what, status, format string, args ...any)) string {
	if st := l.Disp.Server(); st != nil {
		if st.Mode == state.ModeVNC {
			add("display", docOK, "%s: the nested display :%d runs (VNC, socket %s)", mode, st.Display, st.RFBSocket)
			return config.DisplayVNC
		}
		add("display", docOK, "%s: the nested display :%d runs (Xephyr)", mode, st.Display)
		return config.DisplayXephyr
	}
	if mode == config.DisplayVNC {
		add("display", docOK, "vnc: claude-chrome's own VNC display")
		return config.DisplayVNC
	}
	d, _, err := l.Disp.Choose(mode, -1)
	if why := l.Disp.CRDStatus(); err != nil && why != "" {
		add("crd", docWarn, "Chrome Remote Desktop is set up, but %s: start a session from "+
			"remotedesktop.google.com to nest the display in it", why)
	}
	var nd *display.NoDesktop
	switch {
	case err == nil:
		add("display", docOK, "%s: nest Xephyr in %s", mode, d)
		return config.DisplayXephyr
	case mode == config.DisplayXephyr:
		add("display", docMissing, "%v", err)
		return config.DisplayXephyr
	case errors.As(err, &nd):
		add("display", docOK, "auto: no desktop, so claude-chrome's own VNC display")
	default:
		add("display", docWarn, "auto: %v; claude-chrome's own VNC display", err)
	}
	return config.DisplayVNC
}

// doctorChrome is one configured Chrome's line.
func (l *Launcher) doctorChrome(name string) string {
	c, _ := l.chrome(name)
	kind := "account " + c.C.Account
	if c.C.Purpose != "" {
		kind = "purpose " + c.C.Purpose
		if len(c.C.Hosts) > 0 {
			kind += " (only " + strings.Join(c.C.Hosts, ",") + ")"
		}
	}
	var parts []string
	if exists(c.Dest) {
		parts = append(parts, "made")
		if st := l.running(c); st != nil {
			parts = append(parts, fmt.Sprintf("running pid %d on :%d", st.Chrome, st.Display))
			if c.C.CDP {
				parts = append(parts, "cdp "+l.cdpState(c))
			}
		} else {
			parts = append(parts, "stopped")
		}
		parts = append(parts, "theme: "+l.themeStatus(c))
	} else {
		parts = append(parts, "not made yet")
	}
	return fmt.Sprintf("%-9s %s, %s", name, kind, strings.Join(parts, ", "))
}
