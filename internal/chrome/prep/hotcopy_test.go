package prep

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The copy is taken while the user's Chrome runs, so these tests change
// the source while it is copied: through the hooks between a group's
// first look and its copy (before) and between its copy and its second
// look (after), and from a goroutine.

// quickCopy shortens the waits and clears the hooks for one test.
func quickCopy(t *testing.T) {
	t.Helper()
	tries, backoff, fresh, checks, before, after := copyTries, copyBackoff, freshWindow, checkTries, beforeCopy, afterCopy
	budget, coarse, file, lh := leveldbBudget, coarseWindow, afterFile, lookHook
	copyBackoff, freshWindow, leveldbBudget = time.Millisecond, 0, 100*time.Millisecond
	beforeCopy, afterCopy, afterFile, lookHook = nil, nil, nil, nil
	t.Cleanup(func() {
		copyTries, copyBackoff, freshWindow, checkTries, beforeCopy, afterCopy = tries, backoff, fresh, checks, before, after
		leveldbBudget, coarseWindow, afterFile, lookHook = budget, coarse, file, lh
	})
}

// hotWorld is a source profile and an empty build directory.
type hotWorld struct {
	t          *testing.T
	src, build string
	mu         sync.Mutex
	tries      map[string]int // copies of each group, by the group's name
}

func newHotWorld(t *testing.T) *hotWorld {
	quickCopy(t)
	root := t.TempDir()
	w := &hotWorld{t: t, src: filepath.Join(root, "Profile"), build: filepath.Join(root, "build"), tries: map[string]int{}}
	os.MkdirAll(w.src, 0o700)
	os.MkdirAll(w.build, 0o700)
	w.write("Preferences", "{}")
	return w
}

func (w *hotWorld) write(rel, body string) {
	w.t.Helper()
	p := filepath.Join(w.src, rel)
	os.MkdirAll(filepath.Dir(p), 0o700)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

// count records each copy of a group in w.tries, then calls f.
func (w *hotWorld) count(f func(rel, dest string, try int)) func(rel, dest string, try int) {
	return func(rel, dest string, try int) {
		w.mu.Lock()
		w.tries[rel]++
		w.mu.Unlock()
		if f != nil {
			f(rel, dest, try)
		}
	}
}

func (w *hotWorld) copy(sql SQL) (CopyReport, error) {
	return CopyProfile(w.src, w.build, sql)
}

func (w *hotWorld) read(rel string) string {
	w.t.Helper()
	b, err := os.ReadFile(filepath.Join(w.build, "Default", rel))
	if err != nil {
		w.t.Fatal(err)
	}
	return string(b)
}

func (w *hotWorld) has(rel string) bool {
	_, err := os.Lstat(filepath.Join(w.build, "Default", rel))
	return err == nil
}

func noSQL(db, script string) (string, error) {
	panic("no database expected: " + db)
}

func TestHotCopyFiles(t *testing.T) {
	t.Run("a file changed while it is copied is copied again", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("Data", "version 1")
		afterCopy = w.count(func(rel, dest string, try int) {
			if rel == "Data" && try == 0 {
				w.write("Data", "version 2, longer")
			}
		})
		r, err := w.copy(noSQL)
		if err != nil {
			t.Fatal(err)
		}
		if got := w.read("Data"); got != "version 2, longer" {
			t.Errorf("copy %q", got)
		}
		if w.tries["Data"] != 2 || len(r.Unsettled) != 0 {
			t.Errorf("tries %d, %+v", w.tries["Data"], r)
		}
	})
	t.Run("a file replaced by a rename is copied again", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("Data", "same")
		afterCopy = w.count(func(rel, dest string, try int) {
			if rel == "Data" && try == 0 { // same size, same text: only the inode tells
				w.write("Data.new", "same")
				os.Rename(filepath.Join(w.src, "Data.new"), filepath.Join(w.src, "Data"))
			}
		})
		if _, err := w.copy(noSQL); err != nil {
			t.Fatal(err)
		}
		if w.tries["Data"] != 2 {
			t.Errorf("tries %d", w.tries["Data"])
		}
	})
	t.Run("a file that changes on every try is given up on and reported", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("Data", "v")
		n := 0
		afterCopy = w.count(func(rel, dest string, try int) {
			if rel == "Data" {
				n++
				w.write("Data", strings.Repeat("v", n+1))
			}
		})
		r, err := w.copy(noSQL)
		if err != nil {
			t.Fatal(err)
		}
		if w.tries["Data"] != copyTries || !slices.Equal(r.Unsettled, []string{"Data"}) {
			t.Errorf("tries %d, %+v", w.tries["Data"], r)
		}
		if got := w.read("Data"); got != strings.Repeat("v", copyTries) { // the last try's copy
			t.Errorf("copy %q", got)
		}
	})
	t.Run("a file written just now waits until it is quiet", func(t *testing.T) {
		w := newHotWorld(t)
		freshWindow = 200 * time.Millisecond // mtimes this recent may hide a change
		w.write("Data", "x")
		st, err := os.Stat(filepath.Join(w.src, "Data")) // measured from the mtime: a coarse clock may stamp it a little early
		if err != nil {
			t.Fatal(err)
		}
		afterCopy = w.count(nil)
		r, err := w.copy(noSQL)
		if err != nil {
			t.Fatal(err)
		}
		if w.tries["Data"] < 2 || time.Since(st.ModTime()) < freshWindow || len(r.Unsettled) != 0 {
			t.Errorf("tries %d, %v after its mtime, %+v", w.tries["Data"], time.Since(st.ModTime()), r)
		}
	})
	t.Run("a file deleted before it is copied is left out", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("Gone", "x")
		beforeCopy = func(rel, dest string, try int) {
			if rel == "Gone" {
				os.Remove(filepath.Join(w.src, "Gone"))
			}
		}
		r, err := w.copy(noSQL)
		if err != nil || w.has("Gone") || len(r.Unsettled) != 0 {
			t.Errorf("%v %+v", err, r)
		}
	})
	t.Run("the shared-memory index is never copied", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("DB-shm", "x")
		if _, err := w.copy(noSQL); err != nil || w.has("DB-shm") {
			t.Errorf("%v", err)
		}
	})
	t.Run("a writer goroutine never leaves a torn copy", func(t *testing.T) {
		w := newHotWorld(t)
		copyBackoff, freshWindow = 20*time.Millisecond, 25*time.Millisecond
		const size = 1 << 20
		path := filepath.Join(w.src, "Data")
		w.write("Data", strings.Repeat("a", size))
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		started, stop, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			stopping := false
			for i := 1; ; i++ { // rewritten in place, in pieces: a reader can see two versions
				b := bytes.Repeat([]byte{byte('a' + i%26)}, size/4)
				for off := 0; off < size; off += len(b) {
					f.WriteAt(b, int64(off))
				}
				if i == 1 {
					close(started)
				}
				if stopping {
					return // a whole version written after the copy's first try, then quiet
				}
				select {
				case <-stop:
					stopping = true
				default:
				}
				time.Sleep(time.Millisecond)
			}
		}()
		<-started // the copy starts while the writer writes
		var once sync.Once
		afterCopy = w.count(func(rel, dest string, try int) {
			if rel == "Data" { // the writer runs on at least until the first try has copied the file
				once.Do(func() { close(stop); <-done })
			}
		})
		r, err := w.copy(noSQL)
		once.Do(func() { close(stop); <-done })
		if err != nil {
			t.Fatal(err)
		}
		if w.tries["Data"] < 2 {
			t.Errorf("the copy never met the writer: %d tries", w.tries["Data"])
		}
		got := w.read("Data")
		if len(r.Unsettled) != 0 || len(got) != size || strings.Count(got, got[:1]) != size {
			t.Errorf("%+v: %d bytes, first %q", r, len(got), got[:1])
		}
	})
}

func TestHotCopySQLiteGroup(t *testing.T) {
	t.Run("a database and its journal are copied and checked together", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("DB", "db")
		w.write("DB-journal", "journal")
		w.write("DB-wal", "wal")
		afterCopy = w.count(func(rel, dest string, try int) {
			if rel == "DB" && try == 0 {
				w.write("DB-journal", "journal 2") // only a sidecar changes
			}
		})
		if _, err := w.copy(noSQL); err != nil {
			t.Fatal(err)
		}
		if w.tries["DB"] != 2 || w.tries["DB-journal"] != 0 || w.read("DB-journal") != "journal 2" || w.read("DB-wal") != "wal" {
			t.Errorf("tries %v", w.tries)
		}
	})
	t.Run("a commit between the database's copy and its journal's copies the group again", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("DB", "db 1")
		w.write("DB-journal", "journal")
		afterCopy = w.count(nil)
		committed := false
		afterFile = func(rel, name string) {
			if rel == "DB" && name == "DB" && !committed { // the commit: database written, journal deleted
				committed = true
				w.write("DB", "db 2")
				os.Remove(filepath.Join(w.src, "DB-journal"))
			}
		}
		if _, err := w.copy(noSQL); err != nil {
			t.Fatal(err)
		}
		if w.tries["DB"] != 2 || w.read("DB") != "db 2" || w.has("DB-journal") {
			t.Errorf("tries %v, journal copied %v", w.tries, w.has("DB-journal"))
		}
	})
	t.Run("a journal that appears mid-copy makes the group copy again", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("DB", "db")
		afterCopy = w.count(func(rel, dest string, try int) {
			if rel == "DB" && try == 0 {
				w.write("DB-journal", "journal")
			}
		})
		if _, err := w.copy(noSQL); err != nil {
			t.Fatal(err)
		}
		if w.tries["DB"] != 2 || w.read("DB-journal") != "journal" {
			t.Errorf("tries %v", w.tries)
		}
	})
}

func TestHotCopyLevelDB(t *testing.T) {
	t.Run("a compaction mid-copy copies the directory again", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("Local Storage/leveldb/CURRENT", "MANIFEST-000001\n")
		w.write("Local Storage/leveldb/MANIFEST-000001", "m1")
		w.write("Local Storage/leveldb/000005.ldb", "old table")
		w.write("Local Storage/leveldb/000003.log", "log")
		w.write("Local Storage/leveldb/LOCK", "")
		afterCopy = w.count(func(rel, dest string, try int) {
			if rel == "Local Storage/leveldb" && try == 0 {
				d := filepath.Join(w.src, "Local Storage/leveldb")
				os.WriteFile(filepath.Join(d, "000007.ldb"), []byte("new table"), 0o600)
				os.WriteFile(filepath.Join(d, "MANIFEST-000001"), []byte("m1 m2"), 0o600)
				os.Remove(filepath.Join(d, "000005.ldb"))
			}
		})
		r, err := w.copy(noSQL)
		if err != nil {
			t.Fatal(err)
		}
		if w.tries["Local Storage/leveldb"] != 2 || len(r.Unsettled) != 0 {
			t.Errorf("tries %v %+v", w.tries, r)
		}
		if w.has("Local Storage/leveldb/000005.ldb") || w.read("Local Storage/leveldb/000007.ldb") != "new table" ||
			w.read("Local Storage/leveldb/MANIFEST-000001") != "m1 m2" || !w.has("Local Storage/leveldb/LOCK") {
			t.Error("copy is not the compacted directory")
		}
	})
	t.Run("one compacted on every try is left out, and said so", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("Local Storage/leveldb/CURRENT", "MANIFEST-000001\n")
		w.write("Local Storage/leveldb/MANIFEST-000001", "m")
		w.write("Local Storage/leveldb/000005.ldb", "table")
		n := 0
		start := time.Now()
		afterCopy = w.count(func(rel, dest string, try int) {
			if rel == "Local Storage/leveldb" {
				n++ // a MANIFEST naming tables the copy may not hold
				w.write("Local Storage/leveldb/MANIFEST-000001", strings.Repeat("m", n+1))
			}
		})
		r, err := w.copy(noSQL)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(r.DroppedStores, []string{"Local Storage/leveldb"}) || len(r.Unsettled) != 0 || w.has("Local Storage/leveldb") {
			t.Errorf("%+v", r)
		}
		if w.tries["Local Storage/leveldb"] <= copyTries || time.Since(start) < leveldbBudget {
			t.Errorf("gave up after %d tries, %v: a LevelDB directory gets the longer budget", w.tries["Local Storage/leveldb"], time.Since(start))
		}
	})
	t.Run("a log written on every try is taken as it is", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("IndexedDB/x.leveldb/CURRENT", "MANIFEST-000001\n")
		w.write("IndexedDB/x.leveldb/MANIFEST-000001", "m1")
		w.write("IndexedDB/x.leveldb/000003.log", "l")
		n := 0
		afterCopy = w.count(func(rel, dest string, try int) {
			if rel == "IndexedDB/x.leveldb" {
				n++
				w.write("IndexedDB/x.leveldb/000003.log", strings.Repeat("l", n+1))
			}
		})
		r, err := w.copy(noSQL)
		if err != nil || len(r.Unsettled) != 0 || w.tries["IndexedDB/x.leveldb"] != copyTries {
			t.Errorf("%v %+v %v", err, r, w.tries) // LevelDB drops a torn tail of its log
		}
	})
}

func TestHotCopyJSON(t *testing.T) {
	t.Run("a copy that does not parse is copied again", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("Bookmarks", `{"roots":{}}`)
		afterCopy = w.count(func(rel, dest string, try int) {
			if rel == "Bookmarks" && w.tries[rel] == 1 {
				os.WriteFile(dest, []byte(`{"roo`), 0o600)
			}
		})
		if _, err := w.copy(noSQL); err != nil {
			t.Fatal(err)
		}
		if w.read("Bookmarks") != `{"roots":{}}` || w.tries["Bookmarks"] != 2 {
			t.Errorf("tries %v", w.tries)
		}
	})
	t.Run("one that never parses is an error", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("Secure Preferences", `{"a":`)
		_, err := w.copy(noSQL)
		if err == nil || !strings.Contains(err.Error(), "Secure Preferences") {
			t.Errorf("%v", err)
		}
	})
}

// sqliteDB makes a database at path with a table t of n rows.
func sqliteDB(t *testing.T, sql SQL, path string, n int) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o700)
	if _, err := sql(path, "pragma page_size=1024; create table t (v); with recursive c(i) as (select 1 union all select i+1 from c where i<"+
		strconv.Itoa(n)+") insert into t select printf('row %d %s', i, hex(randomblob(100))) from c;"); err != nil {
		t.Fatal(err)
	}
}

// tear damages a copied database the way a copy taken mid-write can: a
// b-tree page overwritten with another page's bytes.
func tear(path string) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return
	}
	defer f.Close()
	junk := bytes.Repeat([]byte{0x0d, 0xff}, 512)
	for _, page := range []int64{2, 3, 4} {
		f.WriteAt(junk, page*1024)
	}
}

func rows(t *testing.T, sql SQL, path string) string {
	t.Helper()
	out, err := sql(path, "select count(*) from t;")
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return strings.TrimSpace(out)
}

func TestHotCopyChecksDatabases(t *testing.T) {
	sql := sqlite3(t)
	t.Run("a torn copy is found by the check and copied again", func(t *testing.T) {
		w := newHotWorld(t)
		sqliteDB(t, sql, filepath.Join(w.src, "History"), 200)
		afterCopy = w.count(func(rel, dest string, try int) {
			if rel == "History" && w.tries[rel] == 1 {
				tear(dest)
			}
		})
		r, err := w.copy(sql)
		if err != nil {
			t.Fatal(err)
		}
		if w.tries["History"] != 2 || len(r.Dropped) != 0 || rows(t, sql, filepath.Join(w.build, "Default", "History")) != "200" {
			t.Errorf("tries %v %+v", w.tries, r)
		}
	})
	t.Run("an unimportant database that never checks out is left out", func(t *testing.T) {
		w := newHotWorld(t)
		sqliteDB(t, sql, filepath.Join(w.src, "Favicons"), 200)
		w.write("Favicons-journal", "")
		afterCopy = w.count(func(rel, dest string, try int) {
			if rel == "Favicons" {
				tear(dest)
			}
		})
		r, err := w.copy(sql)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(r.Dropped, []string{"Favicons"}) || w.has("Favicons") || w.has("Favicons-journal") || w.tries["Favicons"] != checkTries {
			t.Errorf("tries %v %+v", w.tries, r)
		}
	})
	for _, name := range []string{"Login Data", "Web Data", "History", "Cookies", "Network/Cookies"} {
		t.Run(name+" that never checks out is an error", func(t *testing.T) {
			w := newHotWorld(t)
			sqliteDB(t, sql, filepath.Join(w.src, name), 200)
			afterCopy = func(rel, dest string, try int) {
				if rel == name {
					tear(dest)
				}
			}
			_, err := w.copy(sql)
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%v", err)
			}
		})
	}
	t.Run("a database is told by its header, not its name", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("Favicons", strings.Repeat("not a database", 100))
		w.write("random.bin", "SQLite format 3\x00 but nothing after")
		r, err := w.copy(sql)
		if err != nil || !slices.Equal(r.Dropped, []string{"random.bin"}) || !w.has("Favicons") {
			t.Errorf("%v %+v", err, r)
		}
	})
	t.Run("a hot journal is rolled back in the copy", func(t *testing.T) {
		w := newHotWorld(t)
		live := filepath.Join(w.src, "live")
		os.MkdirAll(live, 0o700)
		sqliteDB(t, sql, filepath.Join(live, "History"), 200)
		before, _ := os.ReadFile(filepath.Join(live, "History"))
		// Chrome mid-transaction: a writer that has spilled changed pages
		// into the database file, its journal still hot, caught by the copy.
		path, _ := exec.LookPath("sqlite3")
		cmd := exec.Command(path, "-init", os.DevNull, filepath.Join(live, "History"))
		stdin, _ := cmd.StdinPipe()
		stdout, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		io.WriteString(stdin, "pragma cache_size=2; begin; delete from t; insert into t select printf('new %d %s', i, hex(randomblob(100))) from (with recursive c(i) as (select 1 union all select i+1 from c where i<2000) select i from c); select 'ready';\n")
		if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || strings.TrimSpace(line) != "ready" {
			t.Fatalf("%q %v", line, err)
		}
		for _, f := range []string{"History", "History-journal"} {
			b, err := os.ReadFile(filepath.Join(live, f))
			if err != nil {
				t.Fatal(err)
			}
			os.WriteFile(filepath.Join(w.src, f), b, 0o600)
		}
		stdin.Close()
		cmd.Wait()
		os.RemoveAll(live)
		if after, _ := os.ReadFile(filepath.Join(w.src, "History")); bytes.Equal(before, after) {
			t.Fatal("the writer did not spill into the database: the test shows nothing")
		}
		r, err := w.copy(sql)
		if err != nil || len(r.Dropped) != 0 {
			t.Fatalf("%v %+v", err, r)
		}
		if w.has("History-journal") { // the check's open rolled it back and deleted it
			t.Error("journal still there")
		}
		if got := rows(t, sql, filepath.Join(w.build, "Default", "History")); got != "200" {
			t.Errorf("rows %s, want the 200 before the transaction", got)
		}
	})
	t.Run("no sqlite3 is said as such", func(t *testing.T) {
		w := newHotWorld(t)
		sqliteDB(t, sql, filepath.Join(w.src, "Favicons"), 10)
		missing := func(db, script string) (string, error) {
			return "", errors.New("sqlite3 is not installed")
		}
		_, err := w.copy(missing)
		if err == nil || !strings.Contains(err.Error(), "cannot check the copied databases: sqlite3 is not installed") {
			t.Errorf("%v", err)
		}
	})
}

// Only a source file gone since the look is taken in stride: a copy that
// cannot be written is an error, never a silently missing file.
func TestHotCopyDestinationErrors(t *testing.T) {
	w := newHotWorld(t)
	w.write("sub/Data", "x")
	beforeCopy = func(rel, dest string, try int) {
		if rel == "sub/Data" {
			os.RemoveAll(filepath.Dir(dest))
		}
	}
	if _, err := w.copy(noSQL); err == nil {
		t.Error("no error")
	}
}

// An extension directory that is gone is an error, as before the hot copy.
func TestCopyTreeIntoMissingSource(t *testing.T) {
	root := t.TempDir()
	if err := copyTreeInto(filepath.Join(root, "gone"), filepath.Join(root, "out", "ext")); err == nil {
		t.Error("no error")
	}
}

// touch gives a file the nth of a series of mtimes (in the past, so not
// too fresh to judge), as a write of the same size would.
func touch(path string, n int) {
	t := time.Now().Add(-time.Hour + time.Duration(n)*time.Second)
	os.Chtimes(path, t, t)
}

// A database that never held still may hold pages from two moments even
// when its structure checks out (a restarted WAL with one new commit):
// quick_check cannot tell, so it is copied again, then refused or left out.
func TestHotCopyUnsettledDatabases(t *testing.T) {
	sql := sqlite3(t)
	t.Run("an essential one that never settles is an error", func(t *testing.T) {
		w := newHotWorld(t)
		sqliteDB(t, sql, filepath.Join(w.src, "History"), 10)
		n := 0
		afterCopy = w.count(func(rel, dest string, try int) {
			if rel == "History" {
				n++
				touch(filepath.Join(w.src, "History"), n)
			}
		})
		_, err := w.copy(sql)
		if err == nil || !strings.Contains(err.Error(), "History") || !strings.Contains(err.Error(), "kept changing") {
			t.Errorf("%v", err)
		}
		if w.tries["History"] != copyTries*checkTries {
			t.Errorf("tries %v", w.tries)
		}
	})
	t.Run("another that never settles is left out", func(t *testing.T) {
		w := newHotWorld(t)
		sqliteDB(t, sql, filepath.Join(w.src, "Favicons"), 10)
		n := 0
		afterCopy = func(rel, dest string, try int) {
			if rel == "Favicons" {
				n++
				touch(filepath.Join(w.src, "Favicons"), n)
			}
		}
		r, err := w.copy(sql)
		if err != nil || !slices.Equal(r.Dropped, []string{"Favicons"}) || len(r.Unsettled) != 0 || w.has("Favicons") {
			t.Errorf("%v %+v", err, r)
		}
	})
	t.Run("one that settles on a later copy is kept", func(t *testing.T) {
		w := newHotWorld(t)
		sqliteDB(t, sql, filepath.Join(w.src, "History"), 10)
		afterCopy = w.count(func(rel, dest string, try int) {
			if rel == "History" && w.tries[rel] <= copyTries {
				touch(filepath.Join(w.src, "History"), w.tries[rel])
			}
		})
		r, err := w.copy(sql)
		if err != nil || len(r.Dropped)+len(r.Unsettled) != 0 || w.tries["History"] != copyTries+1 {
			t.Errorf("%v %+v %v", err, r, w.tries)
		}
	})
	t.Run("an essential one without a SQLite header is a failed check", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("Login Data", string(make([]byte, 4096))) // a zeroed first page
		w.write("Web Data", "")                           // empty: nothing to check
		_, err := w.copy(sql)
		if err == nil || !strings.Contains(err.Error(), "Login Data") || !strings.Contains(err.Error(), "no SQLite header") {
			t.Errorf("%v", err)
		}
	})
}

// On a filesystem that keeps whole seconds, a rewrite of the same size
// within the second leaves the file looking the same: such a file must
// be a second or two old before its copy is taken as settled.
func TestCoarseTimestamps(t *testing.T) {
	quickCopy(t)
	freshWindow = 25 * time.Millisecond
	fine := fileState{exists: true, mtime: 1_700_000_000_123_456_789}
	coarse := fileState{exists: true, mtime: 1_700_000_000_000_000_000}
	if got := freshFor(fine); got != freshWindow {
		t.Errorf("fine: %v", got)
	}
	if got := freshFor(coarse); got != coarseWindow {
		t.Errorf("coarse: %v", got)
	}
	t.Run("a whole-second mtime waits out the coarse window", func(t *testing.T) {
		w := newHotWorld(t)
		freshWindow, coarseWindow = 0, 1500*time.Millisecond
		w.write("Data", "x")
		mt := time.Now().Truncate(time.Second)
		os.Chtimes(filepath.Join(w.src, "Data"), mt, mt)
		afterCopy = w.count(nil)
		r, err := w.copy(noSQL)
		if err != nil || len(r.Unsettled) != 0 || w.tries["Data"] < 2 || time.Now().Before(mt.Add(coarseWindow)) {
			t.Errorf("%v %+v, tries %d", err, r, w.tries["Data"])
		}
	})
}

// A WAL-mode database written by a live writer (sqlite3 standing in for
// Chrome) while it is copied: the commits only in its -wal reach the copy,
// and the copy checks out.
func TestHotCopyWALDatabase(t *testing.T) {
	sql := sqlite3(t)
	w := newHotWorld(t)
	copyBackoff, freshWindow = 20*time.Millisecond, 25*time.Millisecond
	db := filepath.Join(w.src, "History")
	sqliteDB(t, sql, db, 10)
	path, _ := exec.LookPath("sqlite3")
	cmd := exec.Command(path, "-init", os.DevNull, db)
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer stdin.Close() // the writer exits on end of input
	out := bufio.NewReader(stdout)
	say := func(script string) {
		t.Helper()
		io.WriteString(stdin, script+" select 'ready';\n")
		for { // pragma journal_mode answers too
			line, err := out.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(line) == "ready" {
				return
			}
		}
	}
	// Kept open, without checkpoints: the new rows are in the -wal only.
	say("pragma journal_mode=wal; pragma wal_autocheckpoint=0; insert into t select 'wal' from (with recursive c(i) as (select 1 union all select i+1 from c where i<100) select i from c);")
	if st, err := os.Stat(db + "-wal"); err != nil || st.Size() == 0 {
		t.Fatalf("no -wal: %v", err)
	}
	stop := make(chan struct{})
	writing := make(chan struct{})
	go func() { // one commit every few milliseconds while the copy runs
		defer close(writing)
		for {
			select {
			case <-stop:
				return
			default:
			}
			io.WriteString(stdin, "insert into t values ('more');\n")
			time.Sleep(3 * time.Millisecond)
		}
	}()
	time.AfterFunc(100*time.Millisecond, func() { close(stop) })
	afterCopy = w.count(nil)
	r, err := w.copy(sql)
	<-writing
	if err != nil || len(r.Dropped)+len(r.Unsettled) != 0 {
		t.Fatalf("%v %+v", err, r)
	}
	if w.tries["History"] < 2 {
		t.Errorf("the copy never met the writer: %d tries", w.tries["History"])
	}
	if w.has("History-shm") {
		t.Error("-shm copied")
	}
	n, _ := strconv.Atoi(rows(t, sql, filepath.Join(w.build, "Default", "History")))
	if n < 110 {
		t.Errorf("%d rows: the commits in the -wal are missing", n)
	}
	if ok := checkDB(sql, filepath.Join(w.build, "Default", "History")); ok != "" {
		t.Errorf("copy: %s", ok)
	}
}

// A clock that was, or is, ahead (a localtime RTC under dual boot, a
// profile restored from a machine ahead) leaves mtimes in the future.
// Those say nothing about how recent a write was: the copy is taken once
// the same look has held for the file's fresh window (one wait in all, as
// the whole profile was looked at first), and never given up on.
func TestFutureMtimes(t *testing.T) {
	sql := sqlite3(t)
	future := func(path string, whole bool) {
		t.Helper()
		mt := time.Now().Add(time.Hour + 123)
		if whole {
			mt = mt.Truncate(time.Second)
		}
		if err := os.Chtimes(path, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	for _, whole := range []bool{false, true} {
		t.Run(fmt.Sprintf("whole seconds %v", whole), func(t *testing.T) {
			w := newHotWorld(t)
			freshWindow, coarseWindow = 25*time.Millisecond, 2*time.Second
			sqliteDB(t, sql, filepath.Join(w.src, "History"), 10)
			future(filepath.Join(w.src, "History"), whole)
			w.write("Local Storage/leveldb/CURRENT", "MANIFEST-000001\n")
			w.write("Local Storage/leveldb/MANIFEST-000001", "m")
			future(filepath.Join(w.src, "Local Storage/leveldb/MANIFEST-000001"), whole)
			old := time.Now().Add(-time.Hour)
			for _, f := range []string{"Preferences", "Local Storage/leveldb/CURRENT"} {
				if err := os.Chtimes(filepath.Join(w.src, f), old, old); err != nil {
					t.Fatal(err)
				}
			}
			afterCopy = w.count(nil)
			start := time.Now()
			r, err := w.copy(sql)
			if err != nil || len(r.Unsettled)+len(r.Dropped)+len(r.DroppedStores) != 0 {
				t.Fatalf("%v %+v", err, r)
			}
			limit := time.Second // one fresh window in all
			if whole {
				limit = coarseWindow + time.Second
			}
			if w.tries["History"] != 2 || w.tries["Local Storage/leveldb"] > 2 || time.Since(start) > limit {
				t.Errorf("tries %v in %v", w.tries, time.Since(start))
			}
		})
	}
}

// LevelDB's own text log (LOG, LOG.old) is a log too: a change to it alone
// does not keep a store from being taken.
func TestLevelDBInfoLog(t *testing.T) {
	w := newHotWorld(t)
	w.write("Session Storage/CURRENT", "MANIFEST-000001\n")
	w.write("Session Storage/MANIFEST-000001", "m")
	w.write("Session Storage/LOG", "l")
	w.write("Session Storage/LOG.old", "o")
	n := 0
	afterCopy = w.count(func(rel, dest string, try int) {
		n++
		w.write("Session Storage/LOG", strings.Repeat("l", n+1))
		w.write("Session Storage/LOG.old", strings.Repeat("o", n+1))
	})
	r, err := w.copy(noSQL)
	if err != nil || len(r.DroppedStores)+len(r.Unsettled) != 0 || w.tries["Session Storage"] != copyTries {
		t.Errorf("%v %+v %v", err, r, w.tries)
	}
}

// An empty main file beside a non-empty sidecar is not a state SQLite
// leaves (in WAL mode the main file is never empty, and an empty one's
// -wal is deleted on open), but it may be a moment of a live write: as a
// conservative guard, such a group must hold still while copied too.
func TestEmptyMainWithSidecar(t *testing.T) {
	// still is the hook that keeps the sidecar changing on every try.
	still := func(w *hotWorld, rel, sidecar string) {
		n := 0
		afterCopy = w.count(func(r, dest string, try int) {
			if r == rel {
				n++
				touch(filepath.Join(w.src, rel+sidecar), n)
			}
		})
	}
	t.Run("an essential one whose -wal keeps changing is an error", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("History", "")
		w.write("History-wal", "wal frames")
		still(w, "History", "-wal")
		_, err := w.copy(noSQL)
		if err == nil || !strings.Contains(err.Error(), "History") || !strings.Contains(err.Error(), "kept changing") {
			t.Errorf("%v", err)
		}
	})
	t.Run("an essential one whose -journal keeps changing is an error", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("Login Data", "")
		w.write("Login Data-journal", "journal")
		still(w, "Login Data", "-journal")
		_, err := w.copy(noSQL)
		if err == nil || !strings.Contains(err.Error(), "Login Data") || !strings.Contains(err.Error(), "kept changing") {
			t.Errorf("%v", err)
		}
	})
	t.Run("another one only a -wal that never settles is left out", func(t *testing.T) {
		w := newHotWorld(t)
		w.write("Favicons", "")
		w.write("Favicons-wal", "wal frames")
		still(w, "Favicons", "-wal")
		r, err := w.copy(noSQL)
		if err != nil || !slices.Equal(r.Dropped, []string{"Favicons"}) || w.has("Favicons-wal") {
			t.Errorf("%v %+v", err, r)
		}
	})
}

// A writer whose clock is ahead (an NFS or SMB server's) stamps every
// write in the future, so an mtime says nothing about how recent a write
// was: a rewrite of the same size within the writer's own timestamp tick
// would leave the file looking the same. Such a file is taken only once
// the same look has held for its fresh window.
func TestFutureClockWriter(t *testing.T) {
	for _, whole := range []bool{false, true} {
		t.Run(fmt.Sprintf("whole seconds %v", whole), func(t *testing.T) {
			w := newHotWorld(t)
			freshWindow, coarseWindow = 25*time.Millisecond, 200*time.Millisecond
			stamp := time.Now().Add(time.Hour + 123) // the writer's clock
			if whole {
				stamp = stamp.Truncate(time.Second)
			}
			path := filepath.Join(w.src, "Data")
			set := func(body string) {
				w.write("Data", body)
				if err := os.Chtimes(path, stamp, stamp); err != nil {
					t.Fatal(err)
				}
			}
			set("version 1")
			// The server stamps the change time from the same clock and tick.
			lookHook = func(p string, st fileState) fileState {
				st.ctime = st.mtime
				return st
			}
			afterCopy = w.count(func(rel, dest string, try int) {
				if rel == "Data" && w.tries[rel] == 1 {
					set("version 2") // same size, same tick
				}
			})
			if _, err := w.copy(noSQL); err != nil {
				t.Fatal(err)
			}
			if got := w.read("Data"); got != "version 2" || w.tries["Data"] < 2 {
				t.Errorf("copy %q after %d tries: a rewrite in the writer's tick was taken as settled", got, w.tries["Data"])
			}
		})
	}
}

// Many files with future mtimes (a profile restored from a machine ahead,
// a dual-boot clock) cost about one fresh window in all, not one each.
func TestManyFutureMtimes(t *testing.T) {
	for _, tc := range []struct {
		whole bool
		n     int
	}{{false, 200}, {true, 50}} {
		t.Run(fmt.Sprintf("whole seconds %v", tc.whole), func(t *testing.T) {
			w := newHotWorld(t)
			freshWindow, coarseWindow = 25*time.Millisecond, 300*time.Millisecond
			stamp := time.Now().Add(time.Hour + 123)
			window := freshWindow
			if tc.whole {
				stamp, window = stamp.Truncate(time.Second), coarseWindow
			}
			for i := range tc.n {
				name := fmt.Sprintf("f/%03d", i)
				w.write(name, "x")
				if err := os.Chtimes(filepath.Join(w.src, name), stamp, stamp); err != nil {
					t.Fatal(err)
				}
			}
			start := time.Now()
			r, err := w.copy(noSQL)
			took := time.Since(start)
			if err != nil || len(r.Unsettled) != 0 {
				t.Fatalf("%v %+v", err, r)
			}
			if limit := 3*window + time.Second; took > limit { // well under n windows
				t.Errorf("%d files took %v, over %v: each waited its own window", tc.n, took, limit)
			}
		})
	}
}

// A future-stamped file whose look changes starts its wait again: the
// time an earlier look held says nothing about the new one.
func TestFutureClockWriterLookChanges(t *testing.T) {
	w := newHotWorld(t)
	freshWindow = 25 * time.Millisecond
	path := filepath.Join(w.src, "Data")
	set := func(body string, stamp time.Time) {
		w.write("Data", body)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	first, second := time.Now().Add(time.Hour+123), time.Now().Add(2*time.Hour+456)
	set("version A", first)
	lookHook = func(p string, st fileState) fileState { // the server's ctime, in its own tick
		st.ctime = st.mtime
		return st
	}
	afterCopy = w.count(func(rel, dest string, try int) {
		switch {
		case rel != "Data":
		case w.tries[rel] == 1: // A has been seen for longer than its window by try 1
			time.Sleep(2 * freshWindow)
			set("version B1", second) // a new look
		case w.tries[rel] == 2:
			set("version B2", second) // same size, same stamp: in the writer's tick
		}
	})
	if _, err := w.copy(noSQL); err != nil {
		t.Fatal(err)
	}
	if got := w.read("Data"); got != "version B2" || w.tries["Data"] < 3 {
		t.Errorf("copy %q after %d tries: the time A was seen counted for B", got, w.tries["Data"])
	}
}

// futureFiles writes n files under dir, each with the same mtime an hour
// ahead in whole seconds, and returns the fresh window they need.
func futureFiles(t *testing.T, dir string, n int) time.Duration {
	t.Helper()
	stamp := time.Now().Add(time.Hour).Truncate(time.Second)
	for i := range n {
		p := filepath.Join(dir, fmt.Sprintf("f/%03d", i))
		os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	return coarseWindow
}

// The one wait in all for future mtimes holds for every tree copied: an
// extension's directory, and a profile reached through a symbolic link.
func TestFutureMtimesOneWait(t *testing.T) {
	t.Run("an extension directory", func(t *testing.T) {
		quickCopy(t)
		freshWindow, coarseWindow = 25*time.Millisecond, 300*time.Millisecond
		root := t.TempDir()
		window := futureFiles(t, filepath.Join(root, "ext"), 50)
		start := time.Now()
		if err := copyTreeInto(filepath.Join(root, "ext"), filepath.Join(root, "out", "ext")); err != nil {
			t.Fatal(err)
		}
		if took, limit := time.Since(start), 3*window+time.Second; took > limit {
			t.Errorf("50 files took %v, over %v: each waited its own window", took, limit)
		}
	})
	t.Run("a profile that is a symbolic link", func(t *testing.T) {
		w := newHotWorld(t)
		freshWindow, coarseWindow = 25*time.Millisecond, 300*time.Millisecond
		window := futureFiles(t, w.src, 50)
		link := filepath.Join(filepath.Dir(w.src), "Link")
		if err := os.Symlink("Profile", link); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if _, err := CopyProfile(link, w.build, noSQL); err != nil {
			t.Fatal(err)
		}
		if took, limit := time.Since(start), 3*window+time.Second; took > limit {
			t.Errorf("50 files took %v, over %v: the survey did not follow the link", took, limit)
		}
	})
}

// The survey leaves the excluded top-level entries alone however the
// profile's path is written.
func TestSurveyUncleanPath(t *testing.T) {
	w := newHotWorld(t)
	w.write("Cache/data_0", "x")
	w.write("Kept", "x")
	c := newCopier(w.src+"/", "", nil)
	if _, ok := c.seen[filepath.Join(w.src, "Kept")]; !ok {
		t.Errorf("Kept not looked at: %v", c.seen)
	}
	for p := range c.seen {
		if strings.Contains(p, "/Cache/") {
			t.Errorf("excluded %s looked at", p)
		}
	}
}
