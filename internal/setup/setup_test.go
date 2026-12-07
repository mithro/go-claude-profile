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
	os.Symlink(self, j("cc"))
	os.Symlink(other, j("claude-other"))
	os.WriteFile(j("claude-file"), []byte("#!/bin/sh\n"), 0o755)
	os.Mkdir(j("claude-dir"), 0o755)
	os.Symlink(filepath.Join(root, "nowhere"), j("claude-dangling"))
	names := []string{"claude-new", "claude-ok", "claude-mine"}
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

	dry, err := SyncLinks(dir, self, names, true)
	if err != nil {
		t.Fatal(err)
	}
	if after := listing(); !reflect.DeepEqual(after, before) {
		t.Errorf("the dry run changed the directory: %q, was %q", after, before)
	}
	res, err := SyncLinks(dir, self, names, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(dry, res) {
		t.Errorf("dry %+v != real %+v", dry, res)
	}
	want := LinkResult{Created: []string{j("claude-new")}, Unchanged: []string{j("claude-ok")}, Foreign: []string{j("claude-mine")},
		Removed: []string{j("claude-gone"), j("claude-gone-relative")}}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("SyncLinks = %+v, want %+v", res, want)
	}
	if target, _ := os.Readlink(j("claude-new")); target != self {
		t.Errorf("claude-new -> %q", target)
	}
	kept := []string{"cc", "claude", "claude-dangling", "claude-dir", "claude-file", "claude-mine", "claude-other", "claude-profile"}
	if got, want := listing(), []string{"cc", "claude", "claude-dangling", "claude-dir", "claude-file", "claude-mine", "claude-new", "claude-ok", "claude-other", "claude-profile"}; !reflect.DeepEqual(got, want) {
		t.Errorf("after SyncLinks the directory holds %q, want %q", got, want)
	}
	// A second run has nothing left to do.
	again, err := SyncLinks(dir, self, names, false)
	if err != nil || len(again.Created)+len(again.Removed) != 0 {
		t.Errorf("second SyncLinks = %+v, %v", again, err)
	}

	removed, err := RemoveLinks(dir, self)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(removed, []string{j("claude-new"), j("claude-ok")}) {
		t.Errorf("RemoveLinks = %q", removed)
	}
	if got := listing(); !reflect.DeepEqual(got, kept) {
		t.Errorf("after RemoveLinks the directory holds %q, want %q", got, kept)
	}
	if data, _ := os.ReadFile(j("claude-mine")); !strings.HasPrefix(string(data), "#!") {
		t.Error("RemoveLinks touched a file it does not own")
	}
}

// A link directory that does not exist holds no links, and is not made to
// find that out.
func TestLinksWithoutTheDirectory(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "bin")
	res, err := SyncLinks(dir, filepath.Join(root, "claude-profile"), nil, false)
	if err != nil || !reflect.DeepEqual(res, LinkResult{}) {
		t.Errorf("SyncLinks = %+v, %v", res, err)
	}
	if removed, err := RemoveLinks(dir, filepath.Join(root, "claude-profile")); err != nil || removed != nil {
		t.Errorf("RemoveLinks = %q, %v", removed, err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Errorf("the directory was made: %v", err)
	}
}
