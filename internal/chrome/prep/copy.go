package prep

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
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

// CopyReport says what CopyProfile left out of the copy or could not
// settle; each is a path relative to the profile.
type CopyReport struct {
	// Skipped are symbolic links out of the profile, not copied.
	Skipped []string
	// Unsettled kept changing through every copy and are copied as last
	// read.
	Unsettled []string
	// Dropped are databases that failed SQLite's check in every copy and
	// were left out, for Chrome to make anew.
	Dropped []string
	// DroppedStores are LevelDB directories (site storage) that kept
	// changing for longer than leveldbBudget and were left out: those
	// stores start empty.
	DroppedStores []string
}

// CopyProfile copies the user's profile directory src to build/Default,
// which must not exist. The user's Chrome may be running on src: see
// hotcopy.go for how a copy taken while Chrome writes is made whole. sql
// checks the copied databases. Symbolic links are copied as links when
// they stay inside src, and skipped when they do not.
func CopyProfile(src, build string, sql SQL) (CopyReport, error) {
	dest := filepath.Join(build, "Default")
	if _, err := os.Lstat(dest); err == nil {
		return CopyReport{}, fmt.Errorf("%s exists already", dest)
	}
	c := newCopier(src, build, sql)
	if err := c.tree(c.root, dest, true); err != nil {
		return c.report, err
	}
	err := c.checkCopy()
	for _, g := range c.groups {
		if !g.settled && !g.dropped {
			c.report.Unsettled = append(c.report.Unsettled, g.rel)
		}
	}
	return c.report, err
}

// copier is one CopyProfile.
type copier struct {
	root, build string
	sql         SQL
	report      CopyReport
	groups      []*group
	seen        sightings
}

// newCopier starts a copy of the profile at src: its path made clean,
// and every file in it looked at once (survey).
func newCopier(src, build string, sql SQL) *copier {
	c := &copier{root: filepath.Clean(src), build: build, sql: sql, seen: sightings{}}
	c.survey(true)
	return c
}

// survey looks at every file of the tree being copied once, before any is
// copied, and records each look (sightings), by the path the copy uses.
// It follows the root when that is a symbolic link, as the copy does; top
// leaves out the excluded top-level entries, as for a profile. It reads
// no content and takes no lock; a file it cannot look at is left for the
// copy to find.
func (c *copier) survey(top bool) {
	walk := c.root
	if r, err := filepath.EvalSymlinks(walk); err == nil {
		walk = r
	}
	filepath.WalkDir(walk, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == walk {
			return nil
		}
		if excluded(d.Name(), top && filepath.Dir(path) == walk) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			if st, err := look(path); err == nil && st.exists {
				rel, _ := filepath.Rel(walk, path)
				c.seen.note(filepath.Join(c.root, rel), st, time.Now())
			}
		}
		return nil
	})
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

func (c *copier) rel(path string) string {
	r, _ := filepath.Rel(c.root, path)
	return filepath.ToSlash(r)
}

// add copies one group and keeps it for checkCopy.
func (c *copier) add(g *group) error {
	g.seen = c.seen
	if _, err := g.copy(); err != nil {
		return err
	}
	c.groups = append(c.groups, g)
	return nil
}

// tree copies the directory src to dest. A directory deleted while it is
// copied (other than the profile) is left out.
func (c *copier) tree(src, dest string, top bool) error {
	st, err := os.Stat(src)
	if !top && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := os.Mkdir(dest, st.Mode().Perm()|0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if !top && errors.Is(err, fs.ErrNotExist) {
		return os.Remove(dest)
	}
	if err != nil {
		return err
	}
	all := map[string]bool{}
	leveldb := false
	for _, e := range entries {
		all[e.Name()] = true
		leveldb = leveldb || (!top && e.Name() == "CURRENT" && e.Type().IsRegular())
	}
	if leveldb {
		if err := c.add(&group{src: src, dest: dest, rel: c.rel(src), main: dest, leveldb: true}); err != nil {
			return err
		}
	}
	for _, e := range entries {
		if excluded(e.Name(), top) {
			continue
		}
		s, d := filepath.Join(src, e.Name()), filepath.Join(dest, e.Name())
		switch {
		case e.Type()&fs.ModeSymlink != 0:
			t, err := os.Readlink(s)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			if !inside(c.root, s, t) {
				c.report.Skipped = append(c.report.Skipped, c.rel(s))
				continue
			}
			if err := os.Symlink(t, d); err != nil {
				return err
			}
		case e.IsDir():
			if err := c.tree(s, d, false); err != nil {
				return err
			}
		case e.Type().IsRegular() && !leveldb:
			if strings.HasSuffix(e.Name(), "-shm") {
				continue // SQLite's shared-memory index: rebuilt on open
			}
			if base, ok := sidecarOf(e.Name()); ok && all[base] {
				continue // copied with its database, or left out with it
			}
			g := &group{src: src, dest: dest, rel: c.rel(s), main: d, base: e.Name()}
			if err := c.add(g); err != nil {
				return err
			}
		}
		// Sockets, FIFOs and devices are not part of a profile.
	}
	return nil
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
	return fmt.Errorf("could not remove the Chrome sign-in identity from the copy: %w. Nothing was launched, "+
		"and the copy was removed", err)
}
