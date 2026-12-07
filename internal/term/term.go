// Package term is the little of a terminal library the picker needs: raw
// mode, the window size, decoding key presses, and measuring and cutting
// text by the columns it takes up. It is written here because the module
// has no dependencies outside the standard library.
package term

import (
	"syscall"
	"unsafe"
)

// State is a terminal's settings, as saved by MakeRaw.
type State struct{ termios syscall.Termios }

func ioctl(fd int, req uintptr, arg unsafe.Pointer) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, uintptr(arg)); errno != 0 {
		return errno
	}
	return nil
}

// IsTerminal reports whether fd is a terminal.
func IsTerminal(fd int) bool {
	var t syscall.Termios
	return ioctl(fd, syscall.TCGETS, unsafe.Pointer(&t)) == nil
}

// MakeRaw puts the terminal in raw mode (no echo, no line editing, no
// signals from keys: Ctrl-C arrives as a key) and returns what it was.
func MakeRaw(fd int) (*State, error) {
	var old syscall.Termios
	if err := ioctl(fd, syscall.TCGETS, unsafe.Pointer(&old)); err != nil {
		return nil, err
	}
	raw := old
	raw.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP |
		syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON
	raw.Oflag &^= syscall.OPOST
	raw.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	raw.Cflag &^= syscall.CSIZE | syscall.PARENB
	raw.Cflag |= syscall.CS8
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0
	if err := ioctl(fd, syscall.TCSETS, unsafe.Pointer(&raw)); err != nil {
		return nil, err
	}
	return &State{old}, nil
}

// Restore puts back the settings MakeRaw returned.
func Restore(fd int, s *State) error {
	if s == nil {
		return nil
	}
	return ioctl(fd, syscall.TCSETS, unsafe.Pointer(&s.termios))
}

// FlushInput discards what was typed on the terminal and not read yet
// (tcflush with TCIFLUSH).
func FlushInput(fd int) error {
	// Not in package syscall. TCFLSH is this number wherever Linux uses its
	// generic ioctl numbers: amd64, arm64 and arm among them, which are
	// what this is built for.
	const tcflsh, tciflush = 0x540B, 0
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), tcflsh, tciflush); errno != 0 {
		return errno
	}
	return nil
}

// Size is the terminal's size in columns and rows.
func Size(fd int) (cols, rows int, err error) {
	var ws struct{ Row, Col, Xpixel, Ypixel uint16 }
	if err := ioctl(fd, syscall.TIOCGWINSZ, unsafe.Pointer(&ws)); err != nil {
		return 0, 0, err
	}
	return int(ws.Col), int(ws.Row), nil
}
