package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/mithro/go-claude-profile/internal/launch"
	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/monitor/page"
)

// monitorHTMLPath is where monitor --html writes its page: beside the
// monitor's columns, in the state directory. Not the runtime directory nor
// /tmp: the first is not readable by every packaged browser, the second
// is shared with every user.
func monitorHTMLPath(env map[string]string, home string) string {
	return filepath.Join(filepath.Dir(monitorStatePath(env, home)), "monitor.html")
}

// monitorPage is a reading as the page draws it: the rows, the figures and
// the accounts' colours, with the columns in order.
func monitorPage(w *world, snap monitor.Snapshot, order []string, full bool) page.Page {
	outdated, _ := snap.OldVersions()
	p := page.Page{Rows: monitor.Rows(snap), Order: order, Title: snap.Title(), Totals: snap.Totals(), Installed: snap.Installed,
		Outdated: outdated, Note: snap.RestartNote(), TakenAt: snap.TakenAt, Colours: map[string]page.Colour{}, Full: full}
	for _, r := range p.Rows {
		if r.Kind != "account" || r.Account == "" {
			continue
		}
		c, _ := w.cfg.ColourFor(r.Account)
		p.Colours[r.Account] = page.Colour{Light: c.Light, Dark: c.Dark}
	}
	return p
}

// writePrivate writes data to path for its user alone (0600, in a
// directory made 0700 when it is not there): to a temporary file beside
// it, renamed over it, so that a browser never reads half a page.
func writePrivate(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(0o600)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

// openWait is how long xdg-open is given to fail. It ends at once when a
// browser is running, and may stay for as long as the browser it started
// does when none was: one still running by then has opened the page.
var openWait = 3 * time.Second

// openInBrowser opens the file at path in the user's browser, with
// xdg-open. Only ever a file: an address that holds a secret is not put
// on a command line, which every user of the machine can read. It runs in
// a session of its own: the browser it may start is not in this process's
// group, so the Ctrl-C that ends monitor --serve does not end it.
func openInBrowser(d Deps, path string) error {
	opener, err := d.LookPath("xdg-open")
	if err != nil {
		return errors.New("there is no xdg-open")
	}
	done := make(chan error, 1)
	go func() { done <- d.RunDetached([]string{opener, path}, launch.EnvList(d.Env)) }()
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("xdg-open: %w", err)
		}
	case <-time.After(openWait):
	}
	return nil
}

// monitorHTML is monitor --html: one reading as a page, written and
// opened. output is --output: "" for the state directory's monitor.html,
// "-" for standard output, which opens nothing.
func monitorHTML(d Deps, w *world, snap monitor.Snapshot, order []string, output string, noOpen bool) int {
	return writePage(d, monitorPage(w, snap, order, true), monitorHTMLPath(d.Env, w.home), output, noOpen)
}

// writePage writes p as a page and opens it: to output, or to path when
// output is "", or to standard output, opening nothing, when it is "-".
func writePage(d Deps, p page.Page, path, output string, noOpen bool) int {
	var b bytes.Buffer
	if err := page.Render(&b, p); err != nil {
		return fail(d, err)
	}
	if output == "-" {
		if _, err := d.Stdout.Write(b.Bytes()); err != nil {
			return fail(d, err)
		}
		return exitOK
	}
	if output != "" {
		path = output
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return fail(d, err)
	}
	if err := writePrivate(path, b.Bytes()); err != nil {
		return fail(d, fmt.Errorf("the page could not be written: %w", err))
	}
	fmt.Fprintln(d.Stdout, path)
	if noOpen {
		return exitOK
	}
	if err := openInBrowser(d, path); err != nil {
		// The page is there and its path is said: only the opening is
		// missing, and that is no failure of what was asked for.
		fmt.Fprintf(d.Stderr, "%s: the page is written but was not opened (%v): open it in a browser\n", toolName, err)
	}
	return exitOK
}
