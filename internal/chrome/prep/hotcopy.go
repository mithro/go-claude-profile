package prep

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// The user's profile is copied while their Chrome may be running and
// writing it. The live profile is only ever read as plain files: no
// database in it is opened and no lock is taken on anything in it (a
// SQLite reader's shared lock can make Chrome's own writes fail). A file
// is copied together with the files it must agree with (a group), and the
// group is looked at (stat) before and after the copy; a group that
// changed in between is copied again. Every check that needs SQLite runs
// on the copy (checkCopy).

var (
	// copyTries bounds the copies of one group; copyBackoff is the wait
	// before the second, doubled before each later one (20+40+80+160 ms).
	copyTries   = 5
	copyBackoff = 20 * time.Millisecond
	// leveldbBudget: a LevelDB directory whose tables or MANIFEST still
	// change after copyTries copies is tried on until this long has
	// passed since its first, with waits of at most maxBackoff. One that
	// never settles is left out (copier.checkCopy): its MANIFEST could name
	// tables the copy does not hold, and Chrome deletes a store it finds
	// corrupt.
	leveldbBudget = 3 * time.Second
	maxBackoff    = 500 * time.Millisecond
	// freshWindow: a file whose mtime is this recent may have been written
	// again within the same clock tick without its mtime moving (kernels
	// stamp files with a coarse clock), so it is not yet taken as settled.
	freshWindow = 25 * time.Millisecond
	// coarseWindow replaces freshWindow for a file whose mtime is a whole
	// second, as on filesystems that keep only seconds: a rewrite of the
	// same size within that second would not show.
	coarseWindow = 2 * time.Second
	// futureSkew: an mtime later than a try's start by more than this was
	// stamped by a clock that was or is ahead (a localtime RTC under dual
	// boot, a profile restored from a machine ahead, an NFS or SMB server
	// ahead of this one). It says nothing about how recent a write was, so
	// such a file is taken only when the same look has held for its fresh
	// window, timed on this machine's clock: a writer ahead in time could
	// otherwise rewrite it within its own timestamp tick unseen. One a
	// little ahead resolves itself by waiting.
	futureSkew = time.Second
	// checkTries bounds the copies of a database, or a JSON file, made
	// until the copy checks out (checkCopy).
	checkTries = 3
	// Test hooks: called with the group's name (relative to the profile,
	// with /), its path in the copy and the try (from 0), just before the
	// group is copied and just after.
	beforeCopy, afterCopy func(rel, dest string, try int)
	// afterFile is called after each file of a group is copied, with the
	// group's name and the file's.
	afterFile func(rel, name string)
	// lookHook, a test hook, may change what a look at path saw.
	lookHook func(path string, st fileState) fileState
)

// fileState is what a look at a file says about its content: a change of
// size, mtime, ctime or inode (a replace by rename) is a change of content.
type fileState struct {
	exists       bool
	size         int64
	mtime, ctime int64
	dev, ino     uint64
}

func look(path string) (fileState, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fileState{}, nil
	}
	if err != nil {
		return fileState{}, err
	}
	if !fi.Mode().IsRegular() {
		return fileState{}, nil
	}
	st := fileState{exists: true, size: fi.Size(), mtime: fi.ModTime().UnixNano()}
	if s, ok := fi.Sys().(*syscall.Stat_t); ok {
		st.ctime, st.dev, st.ino = s.Ctim.Nano(), uint64(s.Dev), s.Ino
	}
	if lookHook != nil {
		st = lookHook(path, st)
	}
	return st, nil
}

// freshFor is how old the file st describes must be before its look can
// be trusted to show a change.
func freshFor(st fileState) time.Duration {
	if st.mtime%int64(time.Second) == 0 {
		return max(coarseWindow, freshWindow)
	}
	return freshWindow
}

// sidecars are the files SQLite keeps beside a database while it writes
// it: a rollback journal or a write-ahead log. They are copied with their
// database, as one group, so that opening the copy rolls back (or replays)
// the transaction the copy caught. The shared-memory index (-shm) is never
// copied: SQLite rebuilds it when the first connection opens the database.
var sidecars = []string{"-journal", "-wal"}

// sidecarOf returns the database name is a sidecar of.
func sidecarOf(name string) (string, bool) {
	for _, s := range sidecars {
		if base, ok := strings.CutSuffix(name, s); ok && base != "" {
			return base, true
		}
	}
	return "", false
}

// group is files of one directory that are copied and checked together:
// a file with its SQLite sidecars, or a whole LevelDB directory.
type group struct {
	src, dest string // the directories
	rel       string // the group's name: its file, or its LevelDB directory, relative to the profile
	main      string // the file in dest (the directory, for LevelDB)
	base      string // the file's name; "" for LevelDB
	leveldb   bool
	settled   bool // its last copy was taken while it held still
	dropped   bool // left out of the copy
	seen      sightings
}

// sighting is a look at a file and when it was taken.
type sighting struct {
	st fileState
	at time.Time // just after the look
}

// sightings are the first look at each file (by its path in the live
// profile) that every look since has matched. A file whose mtime cannot
// tell how recent its last write was (one in the future) is judged by how
// long its look has held. They are kept for the whole copy, and seeded by
// one look at every file before it (copier.survey), so that many such
// files cost one fresh window in all, not one each.
type sightings map[string]sighting

// note records the look st at path, taken just before at, unless it is
// the look already recorded: a changed look starts again.
func (s sightings) note(path string, st fileState, at time.Time) {
	if old, ok := s[path]; !ok || old.st != st {
		s[path] = sighting{st, at}
	}
}

// names lists the group's files as they are now: a file and its sidecars
// (present or not, so that one appearing is seen), or every file of a
// LevelDB directory.
func (g *group) names() ([]string, error) {
	if !g.leveldb {
		out := []string{g.base}
		for _, s := range sidecars {
			out = append(out, g.base+s)
		}
		return out, nil
	}
	entries, err := os.ReadDir(g.src)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() && !excluded(e.Name(), false) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

func (g *group) look(names []string) (map[string]fileState, error) {
	m := make(map[string]fileState, len(names))
	for _, n := range names {
		st, err := look(filepath.Join(g.src, n))
		if err != nil {
			return nil, err
		}
		m[n] = st
	}
	return m, nil
}

// copy copies the group until two looks around one copy agree, at most
// copyTries times (a LevelDB directory: for up to leveldbBudget), and
// reports whether they did. A group that never settles is left as its
// last copy, for checkCopy to judge. A LevelDB directory whose only
// changes were to its logs counts as settled: LevelDB drops a torn record
// at the end of its log when it opens.
func (g *group) copy() (settled bool, err error) {
	defer func() { g.settled = settled }()
	if err := os.MkdirAll(g.dest, 0o700); err != nil {
		return false, err
	}
	copied := map[string]fileState{} // files whose copy in dest is still good while they look like this
	logOnly := false
	var wait time.Duration
	begin := time.Now()
	if g.seen == nil {
		g.seen = sightings{}
	}
	for try := 0; try < copyTries || (g.leveldb && !logOnly && time.Since(begin) < leveldbBudget); try++ {
		if try > 0 {
			time.Sleep(max(min(copyBackoff<<min(try-1, 16), maxBackoff), wait))
		}
		start := time.Now()
		names, err := g.names()
		if err != nil {
			return false, err
		}
		before, err := g.look(names)
		if err != nil {
			return false, err
		}
		lookedAt := time.Now() // later than any of the looks: errs safe
		for _, n := range names {
			g.seen.note(filepath.Join(g.src, n), before[n], lookedAt)
		}
		if beforeCopy != nil {
			beforeCopy(g.rel, g.main, try)
		}
		if err := g.clean(names); err != nil {
			return false, err
		}
		for _, n := range names {
			if s, ok := copied[n]; ok && s == before[n] {
				continue
			}
			delete(copied, n)
			d := filepath.Join(g.dest, n)
			if err := os.Remove(d); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return false, err
			}
			if !before[n].exists {
				continue
			}
			// A source gone since the look shows in the second look.
			if err := copyFile(filepath.Join(g.src, n), d); err != nil && !errors.Is(err, errSourceGone) {
				return false, err
			}
			if afterFile != nil {
				afterFile(g.rel, n)
			}
		}
		if afterCopy != nil {
			afterCopy(g.rel, g.main, try)
		}
		after, err := g.names()
		if err != nil {
			return false, err
		}
		same := slices.Equal(names, after)
		logOnly = same
		wait = 0
		var settleAt time.Time // when the freshest file will be old enough to judge
		for _, n := range names {
			now, err := look(filepath.Join(g.src, n))
			if err != nil {
				return false, err
			}
			if now != before[n] {
				same = false
				logOnly = logOnly && isLevelDBLog(n)
				continue
			}
			if !now.exists {
				continue
			}
			mt, fresh := time.Unix(0, now.mtime), freshFor(now)
			var at time.Time // when the file will be old enough to judge; zero if it is
			switch {
			case mt.After(start.Add(futureSkew)): // the mtime cannot tell; how long this look has held can
				if s := g.seen[filepath.Join(g.src, n)]; start.Sub(s.at) < fresh {
					at = s.at.Add(fresh)
				}
			case !mt.Before(start.Add(-fresh)):
				at = mt.Add(fresh)
			}
			if !at.IsZero() {
				same = false // too recent to tell
				logOnly = logOnly && isLevelDBLog(n)
				if at.After(settleAt) {
					settleAt = at
				}
				continue
			}
			copied[n] = now
		}
		if same {
			return true, nil
		}
		if !settleAt.IsZero() {
			wait = min(time.Until(settleAt), max(coarseWindow, freshWindow))
		}
	}
	return g.leveldb && logOnly, nil
}

// isLevelDBLog tells a LevelDB directory's logs: the write-ahead logs
// (NNNNNN.log), whose torn end LevelDB drops, and its text info log (LOG,
// LOG.old), which it never reads.
func isLevelDBLog(name string) bool {
	return strings.HasSuffix(name, ".log") || name == "LOG" || name == "LOG.old"
}

// clean removes from the copy the files no longer in the group.
func (g *group) clean(names []string) error {
	if !g.leveldb {
		return nil // names are always the same three
	}
	entries, err := os.ReadDir(g.dest)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Type().IsRegular() && !slices.Contains(names, e.Name()) {
			if err := os.Remove(filepath.Join(g.dest, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// size is the size of the group's file (sidecar "" for the file itself)
// in the copy; 0 when there is none.
func (g *group) size(sidecar string) int64 {
	st, err := os.Stat(filepath.Join(g.dest, g.base+sidecar))
	if err != nil {
		return 0
	}
	return st.Size()
}

// drop removes the group's files from the copy.
func (g *group) drop() error {
	g.dropped = true
	for _, n := range []string{g.base, g.base + "-journal", g.base + "-wal", g.base + "-shm"} {
		if err := os.Remove(filepath.Join(g.dest, n)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// errSourceGone is a file to copy that no longer exists.
var errSourceGone = errors.New("gone from the profile")

// copyFile copies one file. io.Copy between two files uses
// copy_file_range, which shares the blocks (a reflink) where the
// filesystem can, so a large file is copied in a moment.
func copyFile(src, dest string) error {
	in, err := os.Open(src)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %w", errSourceGone, err)
	}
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

// essentialDBs are the databases whose loss loses what the copy is for:
// the logins (cookies, saved passwords), the autofill data and search
// engines, and the history. One of them that never checks out stops the
// copy; any other database is left out with a warning, and Chrome makes
// it anew. Paths are relative to the profile.
var essentialDBs = map[string]bool{
	"Cookies": true, "Network/Cookies": true, "Login Data": true, "Web Data": true, "History": true,
}

// jsonFiles are written by Chrome by renaming a new file over the old
// one, so one copy is whole; it must still parse.
var jsonFiles = map[string]bool{"Preferences": true, "Secure Preferences": true, "Bookmarks": true, "Bookmarks.bak": true}

var sqliteHeader = []byte("SQLite format 3\x00")

// isSQLite tells a SQLite database by its header, not its name.
func isSQLite(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, len(sqliteHeader))
	_, err = io.ReadFull(f, b)
	return err == nil && bytes.Equal(b, sqliteHeader)
}

// checkCopy checks the copy of each group: a JSON file must parse, and a
// SQLite database must have held still while it was copied and pass
// quick_check. Opening the copied database rolls back a hot journal (or
// replays a log) the copy caught; but quick_check checks the structure
// only, and a database that never held still may hold pages from two
// moments that still look sound (a restarted WAL with a commit after it),
// so that is a failure too. An essential database that is not empty must
// have SQLite's header. A group that does not check out is copied again
// from the live profile, up to checkTries copies in all.
func (c *copier) checkCopy() error {
	probed := false
	for _, g := range c.groups {
		if g.leveldb {
			if !g.settled {
				if err := os.RemoveAll(g.dest); err != nil {
					return err
				}
				g.dropped = true
				c.report.DroppedStores = append(c.report.DroppedStores, g.rel)
			}
			continue
		}
		for i := 1; ; i++ {
			var why string
			switch {
			case jsonFiles[g.rel]:
				if _, _, err := readJSON(g.main); err != nil {
					why = err.Error()
				}
			// An empty main file beside a non-empty -wal is no state SQLite
			// leaves (it never leaves the main file empty in WAL mode, and
			// deletes an empty one's -wal on open), but it may be a moment
			// of a live write: as a guard, it is judged as a database.
			case isSQLite(g.main) || (g.size("") == 0 && g.size("-wal") > 0):
				if !g.settled {
					why = "it kept changing while it was copied"
					break
				}
				if !probed {
					if err := c.probe(); err != nil {
						return err
					}
					probed = true
				}
				why = checkDB(c.sql, g.main)
			case essentialDBs[g.rel]:
				switch {
				case !g.settled && g.size("")+g.size("-journal")+g.size("-wal") > 0:
					why = "it kept changing while it was copied"
				case g.size("") > 0:
					why = "no SQLite header"
				}
			}
			if why == "" {
				break
			}
			if i < checkTries {
				if _, err := g.copy(); err != nil {
					return err
				}
				continue
			}
			switch {
			case jsonFiles[g.rel]:
				return fmt.Errorf("%s in your Chrome profile is not valid JSON in any of %d copies: %s", g.rel, checkTries, why)
			case essentialDBs[g.rel]:
				return fmt.Errorf("%s in your Chrome profile failed its check in each of %d copies (last: %s): either "+
					"Chrome kept writing it all the while, or it is damaged in your profile too", g.rel, checkTries, why)
			}
			if err := g.drop(); err != nil {
				return err
			}
			c.report.Dropped = append(c.report.Dropped, g.rel)
			break
		}
	}
	return nil
}

// probe makes sure the SQL runner runs at all, so that a missing sqlite3
// is reported as itself and not as every database failing its check.
func (c *copier) probe() error {
	p := filepath.Join(c.build, ".probe.sqlite")
	defer os.Remove(p)
	if _, err := c.sql(p, "select 1;"); err != nil {
		return fmt.Errorf("cannot check the copied databases: %w", err)
	}
	return nil
}

// checkDB returns why the database at path does not check out; "" if it
// does.
func checkDB(sql SQL, path string) string {
	out, err := sql(path, "pragma quick_check;")
	if err != nil {
		out = err.Error()
	} else if strings.TrimSpace(out) == "ok" {
		return ""
	}
	first, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	if first == "" {
		first = "no answer"
	}
	return first
}
