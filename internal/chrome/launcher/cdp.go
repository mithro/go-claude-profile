package launcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/cdp"
	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/usage"
)

// MaxExpr bounds an expression cdp eval sends.
const MaxExpr = 1 << 20

// CDP states, as status shows them.
const (
	CDPUp   = "up"   // its broker answers
	CDPGone = "gone" // it runs, but its broker does not answer: restart it
)

// CDPSocket is the CDP Chrome c's broker socket, beside its filtered bus.
func (l *Launcher) CDPSocket(c Chrome) string {
	return filepath.Join(l.Paths.BusDir(), "cdp-"+c.Name)
}

// cdpState is CDPUp or CDPGone for a running CDP Chrome.
func (l *Launcher) cdpState(c Chrome) string {
	cl, err := l.CDPDial(l.CDPSocket(c), time.Now().Add(2*time.Second))
	if err != nil {
		return CDPGone
	}
	cl.Close()
	return CDPUp
}

// removeStaleSocket removes c's broker socket when nothing answers on it
// (its broker was killed); anything but a socket is left alone.
func (l *Launcher) removeStaleSocket(c Chrome) {
	sock := l.CDPSocket(c)
	fi, err := os.Lstat(sock)
	if err != nil || fi.Mode()&os.ModeSocket == 0 {
		return
	}
	if conn, err := net.DialTimeout("unix", sock, time.Second); err == nil {
		conn.Close()
		return
	}
	os.Remove(sock)
}

// cdpClient connects to the CDP Chrome name's broker for the calling
// session, which must hold a grant for it, as the hook requires for the
// browser tools.
func (l *Launcher) cdpClient(name string, timeout time.Duration) (*cdp.Client, error) {
	c, err := l.chrome(name)
	if err != nil {
		return nil, err
	}
	if !c.C.CDP {
		return nil, refuse("%s is not a CDP Chrome: set \"cdp\": true under chromes.%s in %s, then `claude-chrome stop %s` "+
			"and `claude-chrome start %s` (CDP needs a restart)", c.Name, c.Name, config.Path(l.Env, l.Paths.Home), c.Name, c.Name)
	}
	sid := l.sid()
	if sid == "" {
		return nil, refuse("claude-chrome cdp is for Claude Code sessions, and %s is not set", SessionEnv)
	}
	st := l.running(c)
	if st == nil {
		return nil, refuse("%s is not running; run `claude-chrome start %s`", c.Name, c.Name)
	}
	g, err := l.Paths.LoadGrant(sid)
	if err != nil {
		return nil, err
	}
	if g == nil || !slices.ContainsFunc(g.All(), func(x state.Granted) bool { return x.Dest == c.Dest }) {
		return nil, refuse("this session holds no grant for %s; run `claude-chrome start %s` first", c.Name, c.Name)
	}
	cl, err := l.CDPDial(l.CDPSocket(c), time.Now().Add(timeout))
	if err != nil {
		return nil, refuse("%s's CDP broker does not answer (%v); ask the user before you `claude-chrome stop %s` "+
			"and start it again", c.Name, err, c.Name)
	}
	return cl, nil
}

// CDPTabs prints the tabs of the CDP Chrome name: id, URL and title,
// tab-separated, or as JSON.
func (l *Launcher) CDPTabs(name string, asJSON bool, timeout time.Duration) error {
	cl, err := l.cdpClient(name, timeout)
	if err != nil {
		return err
	}
	defer cl.Close()
	pages, err := cl.Pages()
	if err != nil {
		return refuse("%s: %v", name, err)
	}
	if asJSON {
		type tab struct {
			ID    string `json:"id"`
			URL   string `json:"url"`
			Title string `json:"title"`
		}
		out := []tab{}
		for _, p := range pages {
			out = append(out, tab{p.ID, p.URL, p.Title})
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		l.say("%s", b)
		return nil
	}
	for _, p := range pages {
		l.say("%s\t%s\t%s", p.ID, oneLine(p.URL), oneLine(p.Title))
	}
	return nil
}

func oneLine(s string) string { return strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(s) }

// EvalOptions are cdp eval's.
type EvalOptions struct {
	Tab      string // the tab's id
	URLMatch string // else the first tab whose URL matches
	Await    bool   // wait for the promise it returns
	Expr     string // "-": read from In
	Timeout  time.Duration
}

// CDPEval evaluates an expression in a tab of the CDP Chrome name and
// prints its value as JSON; an exception is a refusal with its text.
func (l *Launcher) CDPEval(name string, o EvalOptions) error {
	if o.Tab != "" && o.URLMatch != "" {
		return usage.Errorf("--tab and --url-match exclude each other")
	}
	var re *regexp.Regexp
	if o.URLMatch != "" {
		var err error
		if re, err = regexp.Compile(o.URLMatch); err != nil {
			return usage.Errorf("--url-match: %v", err)
		}
	}
	expr := o.Expr
	if expr == "-" {
		b, err := io.ReadAll(io.LimitReader(l.In, MaxExpr+2))
		if err != nil {
			return err
		}
		expr = strings.TrimSuffix(string(b), "\n")
	}
	if len(expr) > MaxExpr {
		return refuse("the expression is over %d bytes", MaxExpr)
	}
	if strings.TrimSpace(expr) == "" {
		return usage.Errorf("the expression is empty")
	}
	cl, err := l.cdpClient(name, o.Timeout)
	if err != nil {
		return err
	}
	defer cl.Close()
	pages, err := cl.Pages()
	if err != nil {
		return refuse("%s: %v", name, err)
	}
	var target *cdp.Target
	for i, p := range pages {
		if (o.Tab != "" && p.ID == o.Tab) || (re != nil && re.MatchString(p.URL)) {
			target = &pages[i]
			break
		}
	}
	switch {
	case target != nil:
	case o.Tab != "":
		return refuse("%s has no tab %s; `claude-chrome cdp %s tabs` lists them", name, o.Tab, name)
	case re != nil:
		return refuse("no tab of %s has a URL matching %s; `claude-chrome cdp %s tabs` lists them", name, o.URLMatch, name)
	case len(pages) == 1:
		target = &pages[0]
	case len(pages) == 0:
		return refuse("%s has no tabs", name)
	default:
		return refuse("%s has %d tabs: say which with --tab ID or --url-match REGEX (`claude-chrome cdp %s tabs` lists them)",
			name, len(pages), name)
	}
	v, err := cl.Eval(target.ID, expr, o.Await)
	var ex *cdp.Exception
	if errors.As(err, &ex) {
		return refuse("%s", ex.Error())
	}
	if err != nil {
		return refuse("%s: %v", name, err)
	}
	fmt.Fprintf(l.Out, "%s\n", v)
	return nil
}
