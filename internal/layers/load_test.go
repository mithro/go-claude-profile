package layers

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func names(ls []Layer) []string {
	var out []string
	for _, l := range ls {
		out = append(out, l.Name)
	}
	return out
}

func TestLoadSkipsMissingKeepsOrder(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a.json"), `{}`)
	write(t, filepath.Join(root, "b.json"), `{}`)
	ls, err := Load(root, t.TempDir(), []string{"a.json", "gone.json", "b.json"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := names(ls), []string{"a.json", "b.json"}; !slices.Equal(got, want) {
		t.Errorf("Names = %v, want %v", got, want)
	}
	if got, want := ls[0].Path, filepath.Join(root, "a.json"); got != want {
		t.Errorf("Path = %q, want %q", got, want)
	}
}

func TestLoadBrokenLinkIsAnError(t *testing.T) {
	root := t.TempDir()
	link(t, "nowhere", filepath.Join(root, "x.json"))
	_, err := Load(root, t.TempDir(), []string{"x.json"})
	if !errors.Is(err, ErrBrokenLink) || !strings.Contains(err.Error(), "x.json") {
		t.Errorf("err = %v, want ErrBrokenLink naming x.json", err)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("err = %v, want the cause in it too", err)
	}
}

func TestLoadFollowsALink(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "real", "r.json"), `{"model":"opus"}`)
	link(t, filepath.Join("real", "r.json"), filepath.Join(root, "l.json"))
	ls, err := Load(root, t.TempDir(), []string{"l.json"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 1 || ls[0].Name != "l.json" || ls[0].Values["model"] != "opus" {
		t.Errorf("layers = %+v", ls)
	}
}

func TestLoadNotAnObject(t *testing.T) {
	for _, data := range []string{`[1]`, `{`, `null`, `"x"`, ``, `{} {}`, `{}x`} {
		root := t.TempDir()
		write(t, filepath.Join(root, "bad.json"), data)
		_, err := Load(root, t.TempDir(), []string{"bad.json"})
		if err == nil || !strings.Contains(err.Error(), "bad.json") {
			t.Errorf("Load of %q: err = %v, want an error naming bad.json", data, err)
		}
	}
}

func TestLoadTildeAndAbsolute(t *testing.T) {
	root, home, other := t.TempDir(), t.TempDir(), t.TempDir()
	write(t, filepath.Join(home, "x.json"), `{"from":"home"}`)
	abs := filepath.Join(other, "y.json")
	write(t, abs, `{"from":"abs"}`)
	ls, err := Load(root, home, []string{"~/x.json", abs})
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 2 || ls[0].Values["from"] != "home" || ls[1].Values["from"] != "abs" {
		t.Fatalf("layers = %+v", ls)
	}
	if ls[0].Name != "~/x.json" || ls[0].Path != filepath.Join(home, "x.json") || ls[1].Path != abs {
		t.Errorf("layers = %+v", ls)
	}
}

func TestLoadKeepsNullAndNumbers(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a.json"), `{"a":null,"n":1.0}`+"\n")
	ls, err := Load(root, t.TempDir(), []string{"a.json"})
	if err != nil {
		t.Fatal(err)
	}
	v := ls[0].Values
	if a, ok := v["a"]; !ok || a != nil {
		t.Errorf(`Values["a"] = %v, %v, want nil and present`, a, ok)
	}
	if v["n"] != json.Number("1.0") {
		t.Errorf(`Values["n"] = %#v, want json.Number("1.0")`, v["n"])
	}
}

func TestLoadADirectoryIsAnError(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "d.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Load(root, t.TempDir(), []string{"d.json"})
	if err == nil || !strings.Contains(err.Error(), "d.json") {
		t.Errorf("err = %v, want an error naming d.json", err)
	}
}

func TestPath(t *testing.T) {
	for name, want := range map[string]string{
		"a/b.json":        "/root/a/b.json",
		"./a/../b.json":   "/root/b.json",
		"~/x/../b.json":   "/home/me/b.json",
		"/abs/x/../b":     "/abs/b",
		"a/~/b.json":      "/root/a/~/b.json",
		"/abs//b.json":    "/abs/b.json",
		"~other/b.json":   "/root/~other/b.json",
		"../outside.json": "/outside.json",
	} {
		if got := Path("/root", "/home/me", name); got != want {
			t.Errorf("Path of %s is %s, want %s", name, got, want)
		}
	}
}

// A file under a directory that is a link to nothing is not merely missing:
// the link is broken, whichever directory above the file it is.
func TestLoadUnderABrokenLinkIsAnError(t *testing.T) {
	for _, name := range []string{"base/settings.base.json", "base/deeper/still/x.json"} {
		root := t.TempDir()
		link(t, filepath.Join(root, "nonexistent", "dir"), filepath.Join(root, "base"))
		_, err := Load(root, t.TempDir(), []string{name})
		if !errors.Is(err, ErrBrokenLink) || !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Load of %s: err = %v, want ErrBrokenLink and its cause", name, err)
			continue
		}
		if msg := err.Error(); !strings.Contains(msg, name) || !strings.Contains(msg, filepath.Join(root, "base")+":") {
			t.Errorf("Load of %s: err = %v, want it to name the file and the link %s", name, err, filepath.Join(root, "base"))
		}
	}
	// By an absolute path, outside the root, too.
	other := t.TempDir()
	link(t, "gone", filepath.Join(other, "l"))
	abs := filepath.Join(other, "l", "x.json")
	if _, err := Load(t.TempDir(), t.TempDir(), []string{abs}); !errors.Is(err, ErrBrokenLink) {
		t.Errorf("Load of %s: err = %v, want ErrBrokenLink", abs, err)
	}
}

// A directory that is not there, or a link to one that is, with no such
// file in it: the file is missing, and skipped.
func TestLoadUnderAMissingDirectoryIsSkipped(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	link(t, "real", filepath.Join(root, "l"))
	ls, err := Load(root, t.TempDir(), []string{"gone/x.json", "gone/deeper/x.json", "l/x.json", "l/gone/x.json", "/nonexistent-root-dir/a/b.json"})
	if err != nil || len(ls) != 0 {
		t.Errorf("Load = %+v, %v, want nothing and no error", ls, err)
	}
}
