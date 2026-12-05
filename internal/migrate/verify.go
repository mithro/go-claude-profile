package migrate

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Verified is what Verify found to be the same on both sides.
type Verified struct {
	Files int   `json:"files"` // regular files and symlinks
	Bytes int64 `json:"bytes"`
}

// maxDiffs is how many differences a Verify error spells out.
const maxDiffs = 10

// Verify reads the source and the destination again, after Apply, and
// compares them: the same files and directories, each file's content (for a
// fork, the source's with the new session ID), mode and modification time,
// each symlink's target, and the prompt-history lines. A move must not
// remove the source unless it returns no error.
func (p *Plan) Verify() (Verified, error) {
	v := verifier{copier: copier{old: p.SessionID, new: p.TargetID()}}
	for _, it := range p.Items {
		v.compare(it.Src, it.Dst, true)
	}
	if len(p.history) > 0 {
		path := filepath.Join(p.DstDir, "history.jsonl")
		if data, err := os.ReadFile(path); err != nil {
			v.diff("%v", err)
		} else if !bytes.Contains(data, p.history) {
			v.diff("%s: lacks the session's prompt history", path)
		}
	}
	if v.count > 0 {
		more := ""
		if v.count > len(v.diffs) {
			more = fmt.Sprintf("\n  and %d more", v.count-len(v.diffs))
		}
		return v.done, fmt.Errorf("the destination differs from the source in %d places:\n  %s%s", v.count, strings.Join(v.diffs, "\n  "), more)
	}
	return v.done, nil
}

type verifier struct {
	copier
	done  Verified
	diffs []string
	count int
}

func (v *verifier) diff(format string, a ...any) {
	v.count++
	if len(v.diffs) < maxDiffs {
		v.diffs = append(v.diffs, fmt.Sprintf(format, a...))
	}
}

// compare checks dst against src the way copy made it.
func (v *verifier) compare(src, dst string, rewrite bool) {
	sfi, err := os.Lstat(src)
	if err != nil {
		v.diff("%v", err)
		return
	}
	dfi, err := os.Lstat(dst)
	if err != nil {
		v.diff("%v", err)
		return
	}
	if sfi.Mode().Type() != dfi.Mode().Type() {
		v.diff("%s: is a %s, the source a %s", dst, typeName(dfi), typeName(sfi))
		return
	}
	switch {
	case sfi.Mode()&fs.ModeSymlink != 0:
		st, _ := os.Readlink(src)
		if dt, _ := os.Readlink(dst); st != dt {
			v.diff("%s: links to %q, the source to %q", dst, dt, st)
			return
		}
		v.done.Files++
		return // a symlink's own mode and time are not copied
	case sfi.IsDir():
		names := func(dir string) []string {
			entries, err := os.ReadDir(dir)
			if err != nil {
				v.diff("%v", err)
			}
			var out []string
			for _, e := range entries {
				out = append(out, e.Name())
			}
			return out
		}
		sn, dn := names(src), names(dst)
		for _, n := range dn {
			if !slices.Contains(sn, n) {
				v.diff("%s: is not in the source", filepath.Join(dst, n))
			}
		}
		for _, n := range sn {
			if !slices.Contains(dn, n) {
				v.diff("%s: is missing", filepath.Join(dst, n))
				continue
			}
			v.compare(filepath.Join(src, n), filepath.Join(dst, n), rewrite && n != "tool-results")
		}
	case sfi.Mode().IsRegular():
		want, n, err := v.digest(src, v.rewrites(src, rewrite))
		if err != nil {
			v.diff("%v", err)
			return
		}
		got, _, err := v.digest(dst, false)
		if err != nil {
			v.diff("%v", err)
			return
		}
		if got != want {
			v.diff("%s: content differs", dst)
			return
		}
		v.done.Files++
		v.done.Bytes += n
	default:
		v.diff("%s: is a %s", src, typeName(sfi))
		return
	}
	if sfi.Mode().Perm() != dfi.Mode().Perm() {
		v.diff("%s: mode %v, the source %v", dst, dfi.Mode().Perm(), sfi.Mode().Perm())
	}
	if !sfi.ModTime().Equal(dfi.ModTime()) {
		v.diff("%s: modified %v, the source %v", dst, dfi.ModTime(), sfi.ModTime())
	}
}

// digest hashes what the destination's copy of the file at path holds.
func (v *verifier) digest(path string, rewrite bool) (sum [sha256.Size]byte, n int64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return sum, 0, err
	}
	defer f.Close()
	h := sha256.New()
	cw := &countWriter{w: h}
	if err := v.transfer(cw, f, rewrite); err != nil {
		return sum, 0, err
	}
	return [sha256.Size]byte(h.Sum(nil)), cw.n, nil
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func typeName(fi fs.FileInfo) string {
	switch {
	case fi.IsDir():
		return "directory"
	case fi.Mode()&fs.ModeSymlink != 0:
		return "symlink"
	case fi.Mode().IsRegular():
		return "file"
	}
	return fi.Mode().Type().String()
}
