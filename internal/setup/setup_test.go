package setup

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/managed"
)

func TestTmpfiles(t *testing.T) {
	if got := TmpfilesDir(map[string]string{}, "/h"); got != "/h/.config/user-tmpfiles.d" {
		t.Errorf("TmpfilesDir = %q", got)
	}
	if got := TmpfilesDir(map[string]string{"XDG_CONFIG_HOME": "/x"}, "/h"); got != "/x/user-tmpfiles.d" {
		t.Errorf("TmpfilesDir(XDG) = %q", got)
	}
	for _, rel := range []string{"rel", "./rel", "../rel"} {
		if got := TmpfilesDir(map[string]string{"XDG_CONFIG_HOME": rel}, "/h"); got != "/h/.config/user-tmpfiles.d" {
			t.Errorf("TmpfilesDir(XDG_CONFIG_HOME=%q) = %q", rel, got)
		}
	}
	got := TmpfilesContent("/h/.claude-tmp")
	if got != managed.Marker+"\nd /h/.claude-tmp 0700 - - 14d\n" {
		t.Errorf("TmpfilesContent = %q", got)
	}
}

func TestPluginsUpdateUnits(t *testing.T) {
	units, err := PluginsUpdateUnits("/usr/bin/claude-profile")
	if err != nil {
		t.Fatal(err)
	}
	service, timer := units[PluginsUpdateService], units[PluginsUpdateTimer]
	if len(units) != 2 || !managed.Owned([]byte(service)) || !managed.Owned([]byte(timer)) {
		t.Fatalf("units = %q", units)
	}
	for _, want := range []string{"Type=oneshot\n", "ExecStart=/usr/bin/claude-profile plugins update\n", "Nice=10\n", "TimeoutStartSec=15min\n"} {
		if !strings.Contains(service, want) {
			t.Errorf("service lacks %q:\n%s", want, service)
		}
	}
	for _, want := range []string{"OnCalendar=hourly\n", "Persistent=true\n", "RandomizedDelaySec=15min\n", "WantedBy=timers.target\n"} {
		if !strings.Contains(timer, want) {
			t.Errorf("timer lacks %q:\n%s", want, timer)
		}
	}
	oddUnits, _ := PluginsUpdateUnits(`/opt/my tools/100%/$HOME/claude-profile`)
	odd := oddUnits[PluginsUpdateService]
	if !strings.Contains(odd, `ExecStart="/opt/my tools/100%%/$$HOME/claude-profile" plugins update`) {
		t.Errorf("a path with a space and a percent sign:\n%s", odd)
	}
	if _, err := PluginsUpdateUnits("/opt/a\nExecStartPost=/bin/evil /claude-profile"); err == nil {
		t.Error("a path with a newline was written")
	}
	if m, _ := filepath.Match(PluginsUpdateGlob, PluginsUpdateTimer); !m {
		t.Error("the glob does not match the timer")
	}
}

func TestLinks(t *testing.T) {
	root := t.TempDir()
	self := filepath.Join(root, "claude-profile")
	if err := os.WriteFile(self, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(root, "other-program")
	if err := os.WriteFile(other, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	j := func(n string) string { return filepath.Join(dir, n) }
	os.WriteFile(j("claude-mine"), []byte("#!/bin/sh\n"), 0o755)
	os.Symlink(self, j("claude-ok"))
	// Links setup install made for something that is gone: its own.
	os.Symlink(self, j("claude-gone"))
	os.Symlink("../claude-profile", j("claude-gone-relative"))
	// Not its own: made by hand under a name it never gives a link, a link
	// to another program, a file, a directory, a link that leads nowhere.
	os.Symlink(self, j("claude"))
	os.Symlink(self, j("claude-profile"))
	os.Symlink(self, j("claude-profile-old")) // the tool under a longer name
	os.Symlink(self, j("claude-profile.new"))
	os.Symlink(self, j("cc"))
	os.Symlink(other, j("claude-other"))
	os.WriteFile(j("claude-file"), []byte("#!/bin/sh\n"), 0o755)
	os.Mkdir(j("claude-dir"), 0o755)
	os.Symlink(filepath.Join(root, "nowhere"), j("claude-dangling"))
	// Its own by the rule, and named after something that exists: kept.
	os.Symlink(self, j("claude-work"))
	names := []string{"claude-new", "claude-ok", "claude-mine"}
	keep := []string{"claude-work", "claude-absent", "claude-other", "cc"}
	listing := func() []string {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range entries {
			out = append(out, e.Name())
		}
		return out
	}
	before := listing()

	dry, err := SyncLinks(dir, self, names, keep, true)
	if err != nil {
		t.Fatal(err)
	}
	if after := listing(); !reflect.DeepEqual(after, before) {
		t.Errorf("the dry run changed the directory: %q, was %q", after, before)
	}
	res, err := SyncLinks(dir, self, names, keep, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(dry, res) {
		t.Errorf("dry %+v != real %+v", dry, res)
	}
	want := LinkResult{Created: []string{j("claude-new")}, Unchanged: []string{j("claude-ok")}, Foreign: []string{j("claude-mine")},
		Kept: []string{j("claude-work")}, Removed: []string{j("claude-gone"), j("claude-gone-relative")}}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("SyncLinks = %+v, want %+v", res, want)
	}
	if target, _ := os.Readlink(j("claude-new")); target != self {
		t.Errorf("claude-new -> %q", target)
	}
	kept := []string{"cc", "claude", "claude-dangling", "claude-dir", "claude-file", "claude-mine", "claude-other", "claude-profile", "claude-profile-old", "claude-profile.new", "claude-work"}
	if got, want := listing(), []string{"cc", "claude", "claude-dangling", "claude-dir", "claude-file", "claude-mine", "claude-new", "claude-ok", "claude-other", "claude-profile", "claude-profile-old", "claude-profile.new", "claude-work"}; !reflect.DeepEqual(got, want) {
		t.Errorf("after SyncLinks the directory holds %q, want %q", got, want)
	}
	// A second run has nothing left to do.
	again, err := SyncLinks(dir, self, names, keep, false)
	if err != nil || len(again.Created)+len(again.Removed) != 0 {
		t.Errorf("second SyncLinks = %+v, %v", again, err)
	}

	// What RemoveLinks would do is what a look says, and a look changes
	// nothing.
	look, err := RemoveLinks(dir, self, keep, true)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := RemoveLinks(dir, self, keep, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := (LinkResult{Kept: []string{j("claude-work")}, Removed: []string{j("claude-new"), j("claude-ok")}}); !reflect.DeepEqual(removed, want) || !reflect.DeepEqual(look, want) {
		t.Errorf("RemoveLinks = %+v, its dry run %+v, want %+v", removed, look, want)
	}
	if got := listing(); !reflect.DeepEqual(got, kept) {
		t.Errorf("after RemoveLinks the directory holds %q, want %q", got, kept)
	}
	if data, _ := os.ReadFile(j("claude-mine")); !strings.HasPrefix(string(data), "#!") {
		t.Error("RemoveLinks touched a file it does not own")
	}
}

// A link is named claude-<name>, and there is none under a program's name
// or the temp directory's.
func TestLinkName(t *testing.T) {
	for name, want := range map[string]string{"work": "claude-work", "me@example.com": "claude-me@example.com", "default": "claude-default", "clean": "claude-clean",
		"profile": "", "chrome": "", "tmp": "", "profile-x": "", "profile-linux-amd64": "", "chrome-linux-amd64": "",
		"profiles": "", "profile2": "", "chromes": "claude-chromes"} {
		if got, ok := LinkName(name); ok != (want != "") || ok && got != want {
			t.Errorf("LinkName(%q) = %q, %v; want %q", name, got, ok, want)
		}
	}
}

// A link directory that is not there is made for the first link, and not
// by a dry run.
func TestLinksMakeTheDirectory(t *testing.T) {
	root := t.TempDir()
	self := filepath.Join(root, "claude-profile")
	if err := os.WriteFile(self, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "a", "bin")
	want := LinkResult{Created: []string{filepath.Join(dir, "claude-work")}}
	if res, err := SyncLinks(dir, self, []string{"claude-work"}, nil, true); err != nil || !reflect.DeepEqual(res, want) {
		t.Errorf("dry SyncLinks = %+v, %v", res, err)
	}
	if _, err := os.Lstat(filepath.Join(root, "a")); !os.IsNotExist(err) {
		t.Errorf("the dry run made the directory: %v", err)
	}
	if res, err := SyncLinks(dir, self, []string{"claude-work"}, nil, false); err != nil || !reflect.DeepEqual(res, want) {
		t.Errorf("SyncLinks = %+v, %v", res, err)
	}
	if target, err := os.Readlink(filepath.Join(dir, "claude-work")); err != nil || target != self {
		t.Errorf("claude-work -> %q, %v", target, err)
	}
}

// A link directory that does not exist holds no links, and is not made to
// find that out.
func TestLinksWithoutTheDirectory(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "bin")
	res, err := SyncLinks(dir, filepath.Join(root, "claude-profile"), nil, nil, false)
	if err != nil || !reflect.DeepEqual(res, LinkResult{}) {
		t.Errorf("SyncLinks = %+v, %v", res, err)
	}
	if removed, err := RemoveLinks(dir, filepath.Join(root, "claude-profile"), nil, false); err != nil || !reflect.DeepEqual(removed, LinkResult{}) {
		t.Errorf("RemoveLinks = %+v, %v", removed, err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Errorf("the directory was made: %v", err)
	}
}

// A link directory that cannot be read is an error, and nothing is made
// or removed: the caller decides what that is worth.
func TestLinksWithADirectoryThatIsAFile(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "bin")
	if err := os.WriteFile(dir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	self := filepath.Join(root, "claude-profile")
	if _, err := SyncLinks(dir, self, nil, nil, false); err == nil {
		t.Error("SyncLinks: no error")
	}
	if _, err := RemoveLinks(dir, self, nil, false); err == nil {
		t.Error("RemoveLinks: no error")
	}
}
