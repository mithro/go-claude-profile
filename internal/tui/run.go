package tui

import (
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"

	"github.com/mithro/go-claude-profile/internal/term"
)

const (
	enterScreen = "\x1b[?1049h\x1b[?25l\x1b[2J" // alternate screen, no cursor
	leaveScreen = "\x1b[?25h\x1b[?1049l"
)

// Run shows the picker on tty until the user asks for something that ends
// it, and returns that action. msgs is data arriving from the caller's
// loaders; stay is called for an action the picker goes on after
// (ActSetChrome, ActRefresh), and may send more on msgs.
//
// The terminal is put back as it was before Run returns, and nothing is
// left reading it: the caller may hand it to another program straight away.
func Run(tty *os.File, m *Model, msgs <-chan any, stay func(Action)) (Action, error) {
	fd := int(tty.Fd())
	old, err := term.MakeRaw(fd)
	if err != nil {
		return Action{}, err
	}
	var stop atomic.Bool
	keys := make(chan []term.Key)
	readerDone := make(chan struct{})
	quit := make(chan struct{})
	restore := func() {
		stop.Store(true)
		close(quit)
		<-readerDone
		_, _ = tty.WriteString(leaveScreen)
		_ = term.Restore(fd, old)
	}
	go readKeys(fd, keys, &stop, quit, readerDone)

	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer signal.Stop(winch)

	if w, h, err := term.Size(fd); err == nil {
		m.Update(MsgResize{w, h})
	}
	if _, err := tty.WriteString(enterScreen); err != nil {
		restore()
		return Action{}, err
	}
	draw := func() {
		var b strings.Builder
		b.WriteString("\x1b[H")
		for i, l := range m.View() {
			if i > 0 {
				b.WriteString("\r\n")
			}
			b.WriteString(l)
			b.WriteString("\x1b[K")
		}
		b.WriteString("\x1b[J")
		_, _ = tty.WriteString(b.String())
	}
	draw()
	for {
		var act Action
		select {
		case ks, ok := <-keys:
			if !ok {
				restore()
				return Action{Kind: ActQuit}, nil
			}
			for _, k := range ks {
				if k.Type == term.KeyCtrlL {
					_, _ = tty.WriteString("\x1b[2J")
				}
				if act = m.Update(k); act.Kind != ActNone {
					break
				}
			}
		case msg := <-msgs:
			act = m.Update(msg)
			// Take what else has already arrived before drawing once.
		drain:
			for act.Kind == ActNone {
				select {
				case more := <-msgs:
					act = m.Update(more)
				default:
					break drain
				}
			}
		case <-winch:
			if w, h, err := term.Size(fd); err == nil {
				m.Update(MsgResize{w, h})
			}
		}
		if act.Stays() {
			if act.Kind != ActNone && stay != nil {
				stay(act)
			}
			draw()
			continue
		}
		restore()
		return act, nil
	}
}

// readKeys sends what is typed on fd until stop is set. It waits for input
// a tenth of a second at a time, so that it ends soon after stop is set
// rather than taking the next key press from whoever reads the terminal
// after the picker.
func readKeys(fd int, keys chan<- []term.Key, stop *atomic.Bool, quit <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	buf := make([]byte, 256)
	for !stop.Load() {
		var set syscall.FdSet
		set.Bits[fd/64] |= 1 << (uint(fd) % 64)
		tv := syscall.Timeval{Usec: 100_000}
		n, err := syscall.Select(fd+1, &set, nil, nil, &tv)
		if err == syscall.EINTR || (err == nil && n == 0) {
			continue
		}
		if err != nil {
			close(keys)
			return
		}
		n, err = syscall.Read(fd, buf)
		if err == syscall.EINTR || err == syscall.EAGAIN {
			continue
		}
		if err != nil || n == 0 {
			close(keys)
			return
		}
		select {
		case keys <- term.Parse(buf[:n]):
		case <-quit:
			return
		}
	}
}
