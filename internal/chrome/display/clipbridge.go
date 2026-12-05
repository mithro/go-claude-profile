package display

import (
	"fmt"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/sys"
	"github.com/mithro/go-claude-profile/internal/x11"
)

// Bridge copies text clipboard changes between the desktop and the nested
// display, both ways, so that the user can copy on the desktop and paste in
// a nested Chrome (and back). It uses xclip on both displays: on a GNOME
// Wayland desktop the compositor keeps the XWayland clipboard in step,
// whereas wl-paste there has to flash a window to get focus.
type Bridge struct {
	Exec         sys.Exec
	Env          []string // the bridge's own environment, DISPLAY aside
	Host, Nested string   // ":0", ":41"
	// HostXAuth and NestedXAuth are each display's Xauthority ("" none).
	HostXAuth, NestedXAuth string
	Exists                 func(path string) bool
	Sleep                  func(time.Duration)
}

func (b *Bridge) env(display string) []string {
	out := []string{"DISPLAY=" + display}
	xauth := b.NestedXAuth
	if display == b.Host {
		xauth = b.HostXAuth
	}
	if xauth != "" {
		out = append(out, "XAUTHORITY="+xauth)
	}
	for _, kv := range b.Env {
		if !strings.HasPrefix(kv, "DISPLAY=") && !strings.HasPrefix(kv, "WAYLAND_DISPLAY=") &&
			!strings.HasPrefix(kv, "XAUTHORITY=") {
			out = append(out, kv)
		}
	}
	return out
}

func (b *Bridge) get(display string) string {
	r, err := b.Exec.Run(sys.Cmd{Argv: []string{"xclip", "-o", "-selection", "clipboard", "-t", "UTF8_STRING"},
		Env: b.env(display), Timeout: 3 * time.Second})
	if err != nil || r.Code != 0 {
		return ""
	}
	return r.Stdout
}

func (b *Bridge) put(display, data string, selections ...string) {
	for _, sel := range selections {
		// One missed copy must not end the bridge; the next poll retries.
		b.Exec.Run(sys.Cmd{Argv: []string{"xclip", "-i", "-selection", sel}, Env: b.env(display),
			Stdin: strings.NewReader(data), Timeout: 3 * time.Second, NoOutput: true})
	}
}

// Step polls both clipboards once and copies a change across; last holds
// what each side had at the previous step.
func (b *Bridge) Step(last *[2]string) {
	h, n := b.get(b.Host), b.get(b.Nested)
	switch {
	case h != "" && h != last[0]:
		last[0] = h
		if h != n {
			b.put(b.Nested, h, "clipboard", "primary") // Ctrl+V and middle-click
			n = h
		}
		last[1] = n
	case n != "" && n != last[1]:
		last[1] = n
		if n != h {
			b.put(b.Host, n, "clipboard")
		}
		last[0] = n
	}
}

// Run polls twice a second while the nested display exists.
func (b *Bridge) Run() error {
	n, err := x11.Number(b.Nested)
	if err != nil {
		return err
	}
	sock := fmt.Sprintf("%s/X%d", x11.SocketDir, n)
	var last [2]string
	for b.Exists(sock) {
		b.Step(&last)
		b.Sleep(500 * time.Millisecond)
	}
	return nil
}
