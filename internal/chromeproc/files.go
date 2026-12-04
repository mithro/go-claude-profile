package chromeproc

import (
	"errors"
	"io"
	"os"
	"syscall"
)

// OpenForRead opens path for reading. O_NONBLOCK keeps the open itself from
// waiting on a FIFO; ReadRegular then refuses anything but a regular file
// before reading it.
func OpenForRead(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
}

// Errors of ReadRegular.
var (
	ErrNotRegular = errors.New("not a regular file")
	ErrTooLarge   = errors.New("too large to be one of Chrome's files; not read")
)

// MaxProcFile bounds a /proc file: a command line or environment.
const MaxProcFile = 8 << 20

// ReadRegular reads the regular file at path, opened with open (nil:
// OpenForRead) and checked with fstat, so that what is checked is what is
// read. A file over max bytes is ErrTooLarge, unless cut is set: then its
// first max bytes are returned.
func ReadRegular(open func(string) (*os.File, error), path string, max int64, cut bool) ([]byte, error) {
	if open == nil {
		open = OpenForRead
	}
	f, err := open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, ErrNotRegular
	}
	if st.Size() > max && !cut {
		return nil, ErrTooLarge
	}
	// /proc files say they are empty: the limit is on what is read.
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		if !cut {
			return nil, ErrTooLarge
		}
		data = data[:max]
	}
	return data, nil
}
