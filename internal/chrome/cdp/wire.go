// Package cdp gives a session the Chrome DevTools Protocol of a Chrome
// started with --remote-debugging-pipe, without a TCP port.
//
// Chrome reads the protocol on its fd 3 and writes it on its fd 4: one JSON
// message per NUL-terminated record. The broker (claude-chrome cdp-broker),
// started in the Chrome's scope with the other ends of those pipes, serves
// the same records on a 0600 Unix socket in a 0700 directory, to peers of
// its own uid only, one client at a time. The client (claude-chrome cdp)
// lists tabs and evaluates JavaScript through it.
package cdp

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

// MaxMessage bounds one message, both ways.
const MaxMessage = 64 << 20

// ErrTooLarge is a message longer than the bound; it was skipped.
var ErrTooLarge = errors.New("CDP message too large")

// ReadMsg reads one NUL-terminated message of at most max bytes. A longer
// one is skipped up to its NUL and ErrTooLarge returned, so the next
// message is read intact. A stream that ends inside a message is
// io.ErrUnexpectedEOF; one that ends between messages, io.EOF.
func ReadMsg(r *bufio.Reader, max int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice(0)
		if len(buf)+len(chunk) > max+1 {
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = r.ReadSlice(0)
			}
			if err != nil {
				return nil, unexpected(err)
			}
			return nil, ErrTooLarge
		}
		buf = append(buf, chunk...)
		switch {
		case err == nil:
			return buf[:len(buf)-1], nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF) && len(buf) == 0:
			return nil, io.EOF
		default:
			return nil, unexpected(err)
		}
	}
}

func unexpected(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// WriteMsg writes one message and its NUL.
func WriteMsg(w io.Writer, msg []byte) error {
	if bytes.IndexByte(msg, 0) >= 0 {
		return errors.New("CDP message contains a NUL")
	}
	if len(msg) > MaxMessage {
		return ErrTooLarge
	}
	_, err := w.Write(append(msg[:len(msg):len(msg)], 0))
	return err
}
