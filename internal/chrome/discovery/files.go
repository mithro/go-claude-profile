package discovery

import (
	"errors"
	"io"
	"os"
	"syscall"
)

// OpenForRead opens path for reading. O_NONBLOCK keeps the open itself from
// waiting on a FIFO; readFile then refuses anything but a regular file
// before reading it.
func OpenForRead(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
}

func (r Roots) open(path string) (*os.File, error) {
	if r.Open != nil {
		return r.Open(path)
	}
	return OpenForRead(path)
}

var (
	errNotRegular = errors.New("not a regular file")
	errTooLarge   = errors.New("too large to be one of Chrome's files; not read")
)

// maxProcFile bounds a /proc file: a command line or environment.
const maxProcFile = 8 << 20

// readFile reads the regular file at path, opened through r and checked
// with fstat, so that what is checked is what is read. A file over max bytes
// is errTooLarge, unless cut is set: then its first max bytes are returned.
func (r Roots) readFile(path string, max int64, cut bool) ([]byte, error) {
	f, err := r.open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errNotRegular
	}
	if st.Size() > max && !cut {
		return nil, errTooLarge
	}
	// /proc files say they are empty: the limit is on what is read.
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		if !cut {
			return nil, errTooLarge
		}
		data = data[:max]
	}
	return data, nil
}
