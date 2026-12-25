//go:build chromelive

package chromecli

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/state"
)

// TestLiveCDP runs a CDP Chrome (on the private displays of the live test,
// with a profile under ./_tmp) and drives it through its broker. Only
// about:blank is loaded.
func TestLiveCDP(t *testing.T) {
	w := newLive(t)
	cfg := filepath.Join(w.env["HOME"], ".config", "claude-profile", "config.local.json")
	if err := os.WriteFile(cfg, []byte(`{"chromes": {"live": {"account": "`+liveAccount+`", "cdp": true}}, "display": {"mode": "xephyr"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(w.rt, "r", "claude-chrome", "cdp-live")

	w.claudeChrome(0, "start", "live", "--fresh")
	st := w.chromeState()
	if st == nil {
		t.Fatal("Chrome is not running")
	}
	dest := w.launcher().Cfg.Chromes["live"].UserDataDir(w.env["HOME"], "live")
	// A tab on about:blank, opened through Chrome's own socket.
	if !w.launcher().Ask(dest, 10*time.Second, "about:blank") {
		t.Fatal("Chrome did not take about:blank")
	}

	t.Run("Chrome has the pipe and no port; the socket is 0600 in a 0700 directory", func(t *testing.T) {
		cl := cmdline(st.Chrome)
		if !strings.Contains(cl, "--remote-debugging-pipe") || strings.Contains(cl, "--remote-debugging-port") {
			t.Errorf("%s", cl)
		}
		if _, err := os.Lstat(filepath.Join(dest, "DevToolsActivePort")); err == nil {
			t.Error("Chrome wrote DevToolsActivePort: it listens on a port")
		}
		fi, err := os.Lstat(sock)
		if err != nil || fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm() != 0o600 {
			t.Errorf("socket %v %v", fi, err)
		}
		if di, err := os.Stat(filepath.Dir(sock)); err != nil || di.Mode().Perm() != 0o700 {
			t.Errorf("directory %v %v", di, err)
		}
		if brokers(st.Chrome) == nil {
			t.Error("no cdp-broker below Chrome")
		}
	})

	t.Run("tabs", func(t *testing.T) {
		var out string
		waitFor(t, "the about:blank tab", 10*time.Second, func() bool {
			d, o, _ := w.deps()
			Run([]string{"cdp", "live", "tabs"}, d)
			out = o.String()
			return strings.Contains(out, "\tabout:blank\t")
		})
		t.Logf("tabs:\n%s", out)
	})

	eval := func(want int, args ...string) string {
		return w.claudeChrome(want, append([]string{"cdp", "live", "eval", "--url-match", "^about:blank$"}, args...)...)
	}
	t.Run("eval", func(t *testing.T) {
		if out := eval(0, "1+1"); strings.TrimSpace(out) != "2" {
			t.Errorf("1+1: %q", out)
		}
		if out := eval(0, "--await", `new Promise(r => setTimeout(() => r({ok: "yes"}), 50))`); strings.TrimSpace(out) != `{"ok":"yes"}` {
			t.Errorf("await: %q", out)
		}
		if out := eval(1, "Promise.resolve(1)"); !strings.Contains(out, "the expression returned a promise: add --await") {
			t.Errorf("promise without --await: %q", out)
		}
		if out := eval(0, "10n ** 20n"); strings.TrimSpace(out) != `"100000000000000000000n"` {
			t.Errorf("BigInt: %q", out)
		}
		if out := eval(0, "--", "-1/0"); strings.TrimSpace(out) != `"-Infinity"` {
			t.Errorf("-Infinity: %q", out)
		}
		if out := eval(0, "--", "-1"); strings.TrimSpace(out) != "-1" {
			t.Errorf("-- -1: %q", out)
		}
		out := eval(0, "navigator.webdriver")
		t.Logf("navigator.webdriver in a CDP Chrome: %s", strings.TrimSpace(out))
		if w := strings.TrimSpace(out); w != WebdriverSeen {
			t.Errorf("navigator.webdriver is %s; README and spec say %s", w, WebdriverSeen)
		}
		if out := eval(1, `throw new Error("boom")`); !strings.Contains(out, "Error: boom") {
			t.Errorf("exception: %q", out)
		}
		if out := eval(1, "--await", `Promise.reject(new Error("later"))`); !strings.Contains(out, "Error: later") {
			t.Errorf("rejection: %q", out)
		}
	})

	t.Run("a session without a grant is refused", func(t *testing.T) {
		own := w.env["CLAUDE_CODE_SESSION_ID"]
		defer func() { w.env["CLAUDE_CODE_SESSION_ID"] = own }()
		w.env["CLAUDE_CODE_SESSION_ID"] = "live-other-" + randHex(4)
		if out := w.claudeChrome(1, "cdp", "live", "tabs"); !strings.Contains(out, "holds no grant") {
			t.Errorf("%s", out)
		}
		delete(w.env, "CLAUDE_CODE_SESSION_ID")
		if out := w.claudeChrome(1, "cdp", "live", "eval", "1"); !strings.Contains(out, "CLAUDE_CODE_SESSION_ID") {
			t.Errorf("%s", out)
		}
	})

	t.Run("status shows cdp up", func(t *testing.T) {
		if out := w.claudeChrome(0, "status", "live"); !strings.Contains(out, " cdp up") {
			t.Errorf("%s", out)
		}
	})

	t.Run("stop ends the broker and removes its socket", func(t *testing.T) {
		bs := brokers(st.Chrome)
		w.claudeChrome(0, "stop", "live")
		waitFor(t, "the broker to end", 10*time.Second, func() bool {
			for _, b := range bs {
				if alive(b) {
					return false
				}
			}
			return true
		})
		if _, err := os.Lstat(sock); err == nil {
			t.Error("socket left behind")
		}
	})

	t.Run("a broker that dies leaves Chrome running; status says gone; stop cleans up", func(t *testing.T) {
		w.claudeChrome(0, "start", "live")
		st := w.chromeState()
		if st == nil {
			t.Fatal("not running")
		}
		bs := brokers(st.Chrome)
		if len(bs) != 1 {
			t.Fatalf("brokers %v", bs)
		}
		syscall.Kill(bs[0], syscall.SIGKILL)
		time.Sleep(2 * time.Second)
		l := w.launcher()
		if now, _ := state.Load(dest); now == nil || !l.Proc.Alive(now, state.KeyChrome) {
			t.Fatal("Chrome closed when its broker died")
		}
		if out := w.claudeChrome(0, "status", "live"); !strings.Contains(out, " cdp gone") {
			t.Errorf("%s", out)
		}
		if out := w.claudeChrome(1, "cdp", "live", "tabs"); !strings.Contains(out, "broker does not answer") {
			t.Errorf("%s", out)
		}
		if out := w.claudeChrome(1, "start", "live"); !strings.Contains(out, "CDP broker is gone") {
			t.Errorf("%s", out)
		}
		w.claudeChrome(0, "stop", "live")
		if _, err := os.Lstat(sock); err == nil {
			t.Error("the dead broker's socket is left")
		}
	})
}

// brokers are the cdp-broker processes below Chrome pid.
func brokers(pid int) []int {
	var out []int
	for _, c := range children(pid) {
		if strings.Contains(cmdline(c), " cdp-broker --socket ") && alive(c) {
			out = append(out, c)
		}
	}
	return out
}

// alive is whether pid runs (a zombie does not).
func alive(pid int) bool {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	s := string(data)
	i := strings.LastIndexByte(s, ')')
	return i > 0 && i+2 < len(s) && s[i+2] != 'Z'
}

// WebdriverSeen is navigator.webdriver in a page of a CDP Chrome, as
// observed with Google Chrome 158 (README and spec state it).
const WebdriverSeen = "true"
