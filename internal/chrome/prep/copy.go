package prep

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// copyExclude are profile parts never copied: caches (large, rebuilt), the
// open tabs of the real browser, Chrome sign-in, sync and push-messaging
// identities (a clone would share the real profile's sync device and GCM
// registrations) and installed web apps (Chrome would write .desktop
// launchers for them into the user's desktop).
var copyExclude = map[string]bool{
	"Cache": true, "Code Cache": true, "GPUCache": true, "DawnGraphiteCache": true, "DawnWebGPUCache": true,
	"Sessions": true, "Sessions_Encrypted": true, "Web Applications": true,
	"Sync Data": true, "Sync App Settings": true, "Sync Extension Settings": true, "GCM Store": true,
	"Accounts": true, "Google Profile Picture.png": true, "Collaboration": true, "DataSharing": true,
	"EncryptedBookmarks2": true, "EncryptedBookmarks2.bak": true,
	"Account Web Data": true, "Account Web Data-journal": true,
	"Login Data For Account": true, "Login Data For Account-journal": true,
	"trusted_vault.pb": true, "passkey_enclave_state": true,
	"LOCK": true, "SingletonLock": true, "SingletonSocket": true, "SingletonCookie": true,
}

// copyExcludePrefix: temp files of interrupted writes (old copies of
// Preferences and others), at any depth.
var copyExcludePrefix = []string{"Singleton", ".com.google.Chrome."}

func excluded(name string, top bool) bool {
	if top && copyExclude[name] {
		return true
	}
	for _, p := range copyExcludePrefix {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// CopyProfile copies the user's profile directory src to build/Default,
// which must not exist. Symbolic links are copied as links when they stay
// inside src; skipped lists those that do not (relative to src), which are
// left out.
func CopyProfile(src, build string) (skipped []string, err error) {
	dest := filepath.Join(build, "Default")
	if _, err := os.Lstat(dest); err == nil {
		return nil, fmt.Errorf("%s exists already", dest)
	}
	err = copyTree(src, dest, true, src, &skipped)
	return skipped, err
}

// inside reports whether the link at path, whose text is target, points to
// root or below it, judged by its text alone.
func inside(root, path, target string) bool {
	if filepath.IsAbs(target) {
		return false
	}
	rel, err := filepath.Rel(root, filepath.Join(filepath.Dir(path), target))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

func copyTree(src, dest string, top bool, root string, skipped *[]string) error {
	st, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := os.Mkdir(dest, st.Mode().Perm()|0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if excluded(e.Name(), top) {
			continue
		}
		s, d := filepath.Join(src, e.Name()), filepath.Join(dest, e.Name())
		switch {
		case e.Type()&fs.ModeSymlink != 0:
			t, err := os.Readlink(s)
			if err != nil {
				return err
			}
			if !inside(root, s, t) {
				rel, _ := filepath.Rel(root, s)
				*skipped = append(*skipped, rel)
				continue
			}
			if err := os.Symlink(t, d); err != nil {
				return err
			}
		case e.IsDir():
			if err := copyTree(s, d, false, root, skipped); err != nil {
				return err
			}
		case e.Type().IsRegular():
			if err := copyFile(s, d); err != nil {
				return err
			}
		}
		// Sockets, FIFOs and devices are not part of a profile.
	}
	return nil
}

func copyFile(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, st.Mode().Perm()|0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(dest, st.ModTime(), st.ModTime())
}

// identityPrefs identify the Google account in the files that are copied.
var identityPrefs = []string{"account_info", "account_tracker_service_last_update", "account_values",
	"gaia_cookie", "gcm", "google", "invalidation", "invalidations", "signin", "sync"}

var identityTables = map[string][]string{
	"Web Data":   {"token_service", "autofill_sync_metadata", "autofill_model_type_state"},
	"Login Data": {"sync_entities_metadata", "sync_model_metadata"},
}

// SQL runs an SQL script against a SQLite database and returns its output.
// The real one is the sqlite3 program: the binaries are static, without a
// SQLite of their own.
type SQL func(db, script string) (string, error)

// ScrubIdentity removes the Chrome sign-in and sync identity from the copy
// in build/Default.
//
// It must finish before Chrome first opens the copy: a Chrome that finds
// sign-in tokens while sign-in is disallowed may revoke them at Google,
// which would sign out the user's real profile too. So any failure is an
// error, and the caller deletes the copy.
func ScrubIdentity(build string, sql SQL) error {
	d := filepath.Join(build, "Default")
	drops := []struct {
		name string
		keys []string
	}{
		{"Preferences", identityPrefs}, {"Secure Preferences", identityPrefs},
		{"Bookmarks", []string{"sync_metadata"}}, {"Bookmarks.bak", []string{"sync_metadata"}},
	}
	for _, f := range drops {
		path := filepath.Join(d, f.name)
		data, ok, err := readJSON(path)
		if err != nil {
			return scrubError(err)
		}
		if !ok {
			continue
		}
		macs := get(data, "protection", "macs")
		for _, k := range f.keys {
			delete(data, k)
			delete(macs, k) // the integrity hash of the pref just removed
		}
		if err := writeJSON(path, data); err != nil {
			return scrubError(err)
		}
	}
	names := make([]string, 0, len(identityTables))
	for n := range identityTables {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		path := filepath.Join(d, name)
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		out, err := sql(path, "select name from sqlite_master where type='table';")
		if err != nil {
			return scrubError(fmt.Errorf("%s: %w", name, err))
		}
		have := strings.Fields(out)
		script := "pragma secure_delete=on;\n"
		for _, t := range identityTables[name] {
			if slices.Contains(have, t) {
				script += fmt.Sprintf("delete from \"%s\";\n", t)
			}
		}
		script += "vacuum;\n" // tokens must not survive in free pages
		if _, err := sql(path, script); err != nil {
			return scrubError(fmt.Errorf("%s: %w", name, err))
		}
		for _, tail := range []string{"-journal", "-wal"} {
			if err := os.Remove(path + tail); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return scrubError(err)
			}
		}
	}
	return nil
}

func scrubError(err error) error {
	return fmt.Errorf("could not remove the Chrome sign-in identity from the copy: %w. Nothing was launched. "+
		"If Chrome is running, close it and try again", err)
}
