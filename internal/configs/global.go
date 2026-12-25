package configs

import (
	"bytes"
	"encoding/json"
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
	"unicode"
	"unicode/utf8"

	"github.com/mithro/go-claude-profile/internal/config"
)

// The keys of .claude.json a config sets. Claude Code (2.1.346) shows the
// theme choice and the security note when the first is not true, and asks
// before it uses a folder unless projects.PATH has the last true, for the
// folder or for one above it. It looks no higher than the top of the
// folder's own git repository (a linked worktree counts as in the main
// one), so trust of a folder does not reach the repositories in it. There
// is no command of its own for either.
const (
	keyOnboarded = "hasCompletedOnboarding"
	keyProjects  = "projects"
	keyTrusted   = "hasTrustDialogAccepted"
)

// onboarded reports whether a .claude.json object says its user has been
// through the first-run screens.
func onboarded(global map[string]any) bool {
	done, _ := global[keyOnboarded].(bool)
	return done
}

// trusts reports whether a .claude.json object has an entry of its own that
// says folder is trusted.
func trusts(global map[string]any, folder string) bool {
	projects, _ := global[keyProjects].(map[string]any)
	entry, _ := projects[folder].(map[string]any)
	yes, _ := entry[keyTrusted].(bool)
	return yes
}

// firstRun takes from the default profile's .claude.json whether the person
// has been through Claude Code's first-run screens. Nobody else can say it
// for them, so it is that file whatever files the profile lists.
func (e *Expected) firstRun(globalJSON string) {
	global, err := readObject(globalJSON)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		e.Notes = append(e.Notes, fmt.Sprintf("%s cannot be read, so the first run is not marked as done", globalJSON))
		return
	}
	e.FirstRunDone = onboarded(global)
}

// trusted works out the folders the config has its profiles trust, each
// under the path Claude Code looks it up by: with every link followed (an
// entry under a link's own path is never matched), as far as the path is
// there. A path that leads to the home folder, or to one that holds it, is
// refused as naming it is, and so is one that cannot be followed: there is
// no telling where it leads.
func (e *Expected) trusted(folders []string, home string) error {
	homes := []string{home}
	if real, err := realPath(home); err == nil {
		homes = append(homes, real)
	}
	for _, folder := range folders {
		real, err := realPath(folder)
		if err != nil {
			return fmt.Errorf("config %s: trusted_folders: %s cannot be followed: %w", e.Config, folder, err)
		}
		if slices.ContainsFunc(homes, func(h string) bool { return config.Holds(real, h) }) {
			return fmt.Errorf("config %s: trusted_folders: %s leads to %s, which is or holds the home folder", e.Config, folder, real)
		}
		if !utf8.ValidString(real) || strings.ContainsFunc(real, unicode.IsControl) {
			return fmt.Errorf("config %s: trusted_folders: %s leads to %q, which is not a plain path", e.Config, folder, real)
		}
		e.Trusted = append(e.Trusted, real)
	}
	slices.Sort(e.Trusted)
	e.Trusted = slices.Compact(e.Trusted)
	return nil
}

// maxLinks is how many links realPath follows, as many as the C library's
// realpath allows: more are taken for a loop.
const maxLinks = 40

// realPath is the absolute path with every link in it followed, those that
// lead to something that is not there included. What is not there is kept
// as it is written: it is what the path will be once it is made.
func realPath(path string) (string, error) {
	at, links := "/", 0
	for rest := strings.Split(path, "/"); len(rest) > 0; {
		part := rest[0]
		rest = rest[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			at = filepath.Dir(at)
			continue
		}
		next := filepath.Join(at, part)
		fi, err := os.Lstat(next)
		switch {
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
			at = next
		case err != nil:
			return "", err
		case fi.Mode()&fs.ModeSymlink == 0:
			at = next
		default:
			if links++; links > maxLinks {
				return "", fmt.Errorf("%s: %w", next, syscall.ELOOP)
			}
			target, err := os.Readlink(next)
			if err != nil {
				return "", err
			}
			if filepath.IsAbs(target) {
				at = "/"
			}
			rest = append(strings.Split(target, "/"), rest...)
		}
	}
	return at, nil
}

// TrustedAbove is the folder the profile in dir trusts that is path or
// holds it, "" for none: one its .claude.json has, whoever put it there,
// or one e's config has put there by the next apply. Claude Code may stop
// looking sooner (at the top of a git repository); this does not.
func TrustedAbove(e *Expected, dir Dir, path string) (string, error) {
	global, err := readObject(dir.GlobalJSON)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	at, err := realPath(path)
	if err != nil {
		return "", err
	}
	for ; ; at = filepath.Dir(at) {
		if trusts(global, at) || slices.Contains(e.Trusted, at) {
			return at, nil
		}
		if at == "/" {
			return "", nil
		}
	}
}

// globalDiffs is what a .claude.json object lacks of what the config has
// in it. Trust the profile has for any other folder is its own, and is not
// mentioned.
func globalDiffs(e *Expected, global map[string]any) []Difference {
	var out []Difference
	if e.FirstRunDone && !onboarded(global) {
		out = append(out, Difference{Kind: KindFirstRun, Key: keyOnboarded, What: "missing (the first launch asks for the theme and shows the security note)"})
	}
	for _, folder := range e.Trusted {
		if !trusts(global, folder) {
			out = append(out, Difference{Kind: KindTrust, Key: folder, What: "missing (Claude Code asks there before it uses the folder)"})
		}
	}
	return out
}

// ErrSharedFile is ApplyGlobal's for a .claude.json that is a link: it is
// another profile's file too, and is not changed.
var ErrSharedFile = errors.New("a link to a file other profiles use")

// ApplyGlobal marks the first run as done in the profile's .claude.json,
// and the config's folders as trusted there, as far as they are not yet,
// and returns what it changed. With dryRun it changes nothing and returns
// what it would change. The file is Claude Code's and holds the account:
// nothing but those values changes in it, down to the byte, and no text of
// it is in what is returned. It is written as Claude Code writes it: under
// its lock, beside the file and renamed over it. One that is not there is
// not made.
func ApplyGlobal(e *Expected, dir Dir, dryRun bool) ([]Change, error) {
	global, err := readObject(dir.GlobalJSON)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var out []Change
	for _, d := range globalDiffs(e, global) {
		what := "the first run marked as done (" + keyOnboarded + ")"
		if d.Kind == KindTrust {
			what = "the folder " + d.Key + " recorded as trusted"
		}
		out = append(out, Change{Path: ".claude.json", What: what})
	}
	if len(out) == 0 {
		return nil, nil
	}
	fi, lerr := os.Lstat(dir.GlobalJSON)
	switch {
	case lerr != nil:
		return out, lerr
	case fi.Mode()&fs.ModeSymlink != 0:
		return out, fmt.Errorf("%s is %w", dir.GlobalJSON, ErrSharedFile)
	case !fi.Mode().IsRegular():
		return out, fmt.Errorf("%s is not a file", dir.GlobalJSON)
	}
	if dryRun {
		return out, nil
	}
	for deadline := time.Now().Add(globalLockWait); ; time.Sleep(globalLockPoll) {
		release, held, err := lockGlobal(dir.GlobalJSON, deadline)
		if err != nil {
			return out, err
		}
		err = writeGlobal(e, dir.GlobalJSON, held)
		release()
		if !errors.Is(err, errChanged) && !errors.Is(err, errLostLock) {
			return out, err
		}
		if time.Now().After(deadline) {
			return out, fmt.Errorf("%s could not be written: %w", dir.GlobalJSON, err)
		}
	}
}

// What writeGlobal gives when it wrote nothing because something else was
// at work: the file was written meanwhile, or the lock is another's now
// (two programs can both take over one that a crash left). Both are tried
// again.
var (
	errChanged  = errors.New("something else keeps writing to it")
	errLostLock = errors.New("another program keeps taking over its lock")
)

// beforeGlobalRename and afterGlobalLock are for the tests.
var (
	beforeGlobalRename = func() {}
	afterGlobalLock    = func() {}
)

// writeGlobal reads the .claude.json at path, sets what e has in it that is
// missing, and replaces it, if it is still the file that was read and held
// says the lock is still this program's.
func writeGlobal(e *Expected, path string, held func() bool) error {
	was, err := os.Lstat(path)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// Read again: Claude Code may have changed it before the lock was had.
	global, err := wholeObject(data)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	for _, d := range globalDiffs(e, global) {
		keys := []string{keyOnboarded}
		if d.Kind == KindTrust {
			keys = []string{keyProjects, d.Key, keyTrusted}
		}
		if data, err = setTrue(data, keys); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	if global, err = wholeObject(data); err != nil || len(globalDiffs(e, global)) > 0 {
		return fmt.Errorf("%s could not be changed as meant, so nothing was written", path)
	}
	return replaceIf(path, data, newMode, false, func() error {
		beforeGlobalRename()
		now, err := os.Lstat(path)
		switch {
		case err != nil:
			return err
		case !os.SameFile(was, now) || !now.ModTime().Equal(was.ModTime()) || now.Size() != was.Size():
			return errChanged
		case !held():
			return errLostLock
		}
		return nil
	})
}

// wholeObject decodes data, which must be one JSON object and nothing more.
func wholeObject(data []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err != nil || v == nil {
		return nil, errNotObject
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errNotObject
	}
	return v, nil
}

// setTrue gives the JSON object obj with the value at keys, one inside the
// other, true: every other byte stays as it is. What is not there is added
// after the object's last key. A value on the way that is null counts as
// not there; one that is anything else but an object is an error.
func setTrue(obj []byte, keys []string) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(obj))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errNotObject
	}
	open := int(dec.InputOffset())
	end, n := open, 0     // after the last value, or the brace
	start, stop := -1, -1 // the value of keys[0]: the last, if there are two
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		end, n = int(dec.InputOffset()), n+1
		if key == keys[0] {
			start, stop = end-len(raw), end
		}
	}
	splice := func(from, to int, text []byte) []byte {
		return slices.Concat(obj[:from], text, obj[to:])
	}
	if start >= 0 && string(obj[start:stop]) != "null" {
		if len(keys) == 1 {
			return splice(start, stop, []byte("true")), nil
		}
		inner, err := setTrue(obj[start:stop], keys[1:])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", keys[0], err)
		}
		return splice(start, stop, inner), nil
	}
	val := []byte("true")
	for _, key := range slices.Backward(keys[1:]) {
		val = slices.Concat([]byte("{"), quoted(key), []byte(": "), val, []byte("}"))
	}
	if start >= 0 {
		return splice(start, stop, val), nil
	}
	// Laid out as the first key is.
	space := obj[open : open+len(obj[open:])-len(bytes.TrimLeft(obj[open:], " \t\r\n"))]
	text := slices.Concat(quoted(keys[0]), []byte(": "), val)
	if n > 0 {
		text = slices.Concat([]byte(","), space, text)
	}
	return splice(end, end, text), nil
}

// quoted is s as a JSON string, as Claude Code writes one: < > and & as
// they are.
func quoted(s string) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// Claude Code (2.1.346) makes the directory .claude.json.lock while it
// rewrites .claude.json, and takes over one that was last touched more than
// 10 seconds ago (it touches its own more often than that): a crash left
// it.
const globalLockStale = 10 * time.Second

// globalLockWait is how long another's lock is waited for: past the time it
// takes one that a crash left to be old enough.
var globalLockWait = 15 * time.Second

// globalLockPoll is how often it is tried for meanwhile.
const globalLockPoll = 50 * time.Millisecond

// lockGlobal takes Claude Code's lock on the .claude.json at path, waiting
// for it until deadline. Only a directory is ever removed: the lock is one,
// and an empty one (so syscall.Rmdir: os.Remove removes files too). held
// reports whether it is still this program's, and release gives it back.
func lockGlobal(path string, deadline time.Time) (release func(), held func() bool, err error) {
	lock := path + ".lock"
	var mine fs.FileInfo
	for ; ; time.Sleep(globalLockPoll) {
		if err := os.Mkdir(lock, 0o755); err == nil {
			afterGlobalLock()
			// One that is gone already was taken over by a program that
			// saw the crash's lock in its place: it is tried for again.
			if mine, err = os.Lstat(lock); err == nil {
				break
			} else if !errors.Is(err, fs.ErrNotExist) {
				return nil, nil, err
			}
		} else if !errors.Is(err, fs.ErrExist) {
			return nil, nil, err
		}
		fi, err := os.Lstat(lock)
		if err == nil && !fi.IsDir() {
			return nil, nil, fmt.Errorf("%s is not a directory, so it is not Claude Code's lock, and it is in the way of it: remove it if it is nobody's", lock)
		}
		if err == nil && time.Since(fi.ModTime()) > globalLockStale {
			if err := syscall.Rmdir(lock); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, nil, fmt.Errorf("%s is a lock a crash left, and cannot be removed: %w", lock, err)
			}
			continue
		}
		if time.Now().After(deadline) {
			return nil, nil, fmt.Errorf("Claude Code is writing %s (it holds %s); try again", path, lock)
		}
	}
	held = func() bool {
		now, err := os.Lstat(lock)
		return err == nil && os.SameFile(mine, now) && now.ModTime().Equal(mine.ModTime())
	}
	return func() {
		if held() {
			_ = syscall.Rmdir(lock)
		}
	}, held, nil
}
