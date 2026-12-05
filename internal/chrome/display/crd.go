package display

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/mithro/go-claude-profile/internal/chromeproc"
)

// crdSession is a Chrome Remote Desktop virtual session's display, with
// the Xauthority files that may open it.
type crdSession struct {
	Display string
	XAuths  []string
}

// crdDaemon marks the command line of Chrome Remote Desktop's Python
// daemon (/opt/google/chrome-remote-desktop/chrome-remote-desktop), which
// starts the session's X server, and crdHost its host process, which runs
// with the session's DISPLAY and XAUTHORITY.
const (
	crdDaemon = "/chrome-remote-desktop/chrome-remote-desktop"
	crdHost   = "chrome-remote-desktop-host"
)

// crdSessions finds this user's Chrome Remote Desktop session displays in
// /proc (ScanRoot): the X server (Xvfb or Xorg) its daemon started, with
// its -auth file, and the DISPLAY and XAUTHORITY of its host process. why
// says why there is none.
func (h *Host) crdSessions() (out []crdSession, why string) {
	cfg := filepath.Join(h.Paths.ConfigHome, "chrome-remote-desktop")
	if !h.Exists(cfg) {
		return nil, fmt.Sprintf("not set up (no %s)", cfg)
	}
	root := h.ScanRoot
	if root == "" {
		root = h.Proc.Root
	}
	add := func(display, xauth string) {
		if _, err := strconv.Atoi(strings.TrimPrefix(display, ":")); err != nil || !strings.HasPrefix(display, ":") {
			return
		}
		i := slices.IndexFunc(out, func(s crdSession) bool { return s.Display == display })
		if i < 0 {
			out = append(out, crdSession{Display: display})
			i = len(out) - 1
		}
		if xauth != "" && !slices.Contains(out[i].XAuths, xauth) {
			out[i].XAuths = append(out[i].XAuths, xauth)
		}
	}
	for _, pid := range chromeproc.PIDs(root) {
		dir := filepath.Join(root, strconv.Itoa(pid))
		if !chromeproc.OwnedBy(dir, h.UID) {
			continue
		}
		args := readArgs(dir)
		if len(args) == 0 {
			continue
		}
		switch filepath.Base(args[0]) {
		case crdHost:
			raw, err := chromeproc.ReadRegular(nil, filepath.Join(dir, "environ"), chromeproc.MaxProcFile, true)
			if err != nil {
				continue
			}
			env := chromeproc.Environ(raw)
			add(env["DISPLAY"], env["XAUTHORITY"])
		case "Xvfb", "Xorg":
			f, err := chromeproc.StatFields(nil, dir)
			if err != nil || len(f) < 2 {
				continue
			}
			parent := readArgs(filepath.Join(root, f[1]))
			if !slices.ContainsFunc(parent, func(a string) bool { return strings.HasSuffix(a, crdDaemon) }) {
				continue
			}
			var display, auth string
			for i, a := range args[1:] {
				if strings.HasPrefix(a, ":") && display == "" {
					display = a
				}
				if a == "-auth" && i+2 < len(args) {
					auth = args[i+2]
				}
			}
			add(display, auth)
		}
	}
	if len(out) == 0 {
		return nil, "no session runs"
	}
	return out, ""
}

func readArgs(dir string) []string {
	raw, err := chromeproc.ReadRegular(nil, filepath.Join(dir, "cmdline"), chromeproc.MaxProcFile, true)
	if err != nil || len(raw) == 0 {
		return nil
	}
	return strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
}
