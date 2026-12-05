package launcher

import (
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/mithro/go-claude-profile/internal/chrome/state"
)

// driven is the running Chrome name, on the nested display, which is this
// user's: claude-chrome drives no other display.
func (l *Launcher) driven(name string) (Chrome, *state.State, error) {
	c, err := l.chrome(name)
	if err != nil {
		return Chrome{}, nil, err
	}
	st := l.running(c)
	if st == nil {
		return c, nil, refuse("%s is not running; run `claude-chrome start %s`", c.Name, c.Name)
	}
	if why := l.onNestedDisplay(st); why != "" {
		return c, nil, refuse("%s: %s, and claude-chrome drives only Chromes there", c.Name, why)
	}
	if why := l.Disp.Ours(st.Display); why != "" {
		return c, nil, refuse("%s; not driving it", why)
	}
	return c, st, nil
}

// Screenshot writes a PNG of the nested display Chrome name is on (with
// window, of its topmost window only) to out.
func (l *Launcher) Screenshot(name string, window bool, out string) error {
	c, st, err := l.driven(name)
	if err != nil {
		return err
	}
	img, err := l.Disp.Screenshot(st.Display, st.Chrome, window)
	if err != nil {
		return refuse("%s: %v", c.Name, err)
	}
	if err := writePNG(out, img); err != nil {
		return refuse("%s: %v", out, err)
	}
	l.say("%s: %dx%d", out, img.Bounds().Dx(), img.Bounds().Dy())
	return nil
}

// Click clicks at x,y on Chrome name's nested display (with window, of its
// topmost window).
func (l *Launcher) Click(name string, x, y, button int, window bool) error {
	c, st, err := l.driven(name)
	if err != nil {
		return err
	}
	if err := l.Disp.Click(st.Display, st.Chrome, x, y, button, window); err != nil {
		return refuse("%s: %v", c.Name, err)
	}
	return nil
}

// maxTypeBytes bounds text read from stdin.
const maxTypeBytes = 64 << 10

// Type types text into Chrome name ("-": read it from stdin, without its
// last newline).
func (l *Launcher) Type(name, text string) error {
	c, st, err := l.driven(name)
	if err != nil {
		return err
	}
	if text == "-" {
		data, err := io.ReadAll(io.LimitReader(l.In, maxTypeBytes+1))
		if err != nil {
			return refuse("cannot read the text: %v", err)
		}
		if len(data) > maxTypeBytes {
			return refuse("the text on stdin is longer than %d bytes", maxTypeBytes)
		}
		text = strings.TrimSuffix(string(data), "\n")
	}
	if !utf8.ValidString(text) {
		return refuse("the text is not UTF-8")
	}
	if err := l.Disp.Type(st.Display, st.Chrome, text); err != nil {
		return refuse("%s: %v", c.Name, err)
	}
	return nil
}

// Key presses key combinations in Chrome name, in turn.
func (l *Launcher) Key(name string, combos []string) error {
	c, st, err := l.driven(name)
	if err != nil {
		return err
	}
	if err := l.Disp.Keys(st.Display, st.Chrome, combos); err != nil {
		return refuse("%s: %v", c.Name, err)
	}
	return nil
}

// Windows lists Chrome name's windows on its nested display, topmost
// first (with all, every client's, naming that Chrome's).
func (l *Launcher) Windows(name string, all bool) error {
	c, st, err := l.driven(name)
	if err != nil {
		return err
	}
	ws, err := l.Disp.ListWindows(st.Display)
	if err != nil {
		return refuse("%s: %v", c.Name, err)
	}
	for _, w := range ws {
		whose := "other"
		if w.PID == st.Chrome {
			whose = c.Name
		} else if !all {
			continue
		}
		l.say("%#x %-8s %d,%d %dx%d %q", w.ID, whose, w.X, w.Y, w.W, w.H, w.Title)
	}
	return nil
}

// writePNG writes img to out as a new 0600 file renamed into place, so
// that it never writes through a symlink or into a file another user can
// read. A symlink at out is refused rather than replaced.
func writePNG(out string, img image.Image) error {
	if fi, err := os.Lstat(out); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return errors.New("is a symlink; not written")
	} else if err == nil && !fi.Mode().IsRegular() {
		return errors.New("is not a regular file; not written")
	}
	f, err := os.CreateTemp(filepath.Dir(out), "."+filepath.Base(out)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	err = png.Encode(f, img)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, out)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// Release lets go of every key and button held on Chrome name's nested
// display and turns Caps Lock off: what a refusal for held keys asks for.
func (l *Launcher) Release(name string) error {
	c, st, err := l.driven(name)
	if err != nil {
		return err
	}
	got, err := l.Disp.Release(st.Display)
	if err != nil {
		return refuse("%s: %v", c.Name, err)
	}
	if len(got) == 0 {
		l.say("%s: nothing was held on the nested display :%d", c.Name, st.Display)
	} else {
		l.say("%s: released %s on the nested display :%d", c.Name, strings.Join(got, ", "), st.Display)
	}
	return nil
}
