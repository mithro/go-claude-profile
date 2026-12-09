package tui

import (
	"bytes"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/term"
)

// fakeKeyboard is a Keyboard a test types on: what it sends on keys, and
// what is echoed, in out.
type fakeKeyboard struct {
	keys   chan []term.Key
	mu     sync.Mutex
	out    bytes.Buffer
	closed int
}

func newFakeKeyboard() *fakeKeyboard { return &fakeKeyboard{keys: make(chan []term.Key, 16)} }

func (k *fakeKeyboard) Write(b []byte) (int, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.out.Write(b)
}
func (k *fakeKeyboard) Keys() <-chan []term.Key { return k.keys }
func (k *fakeKeyboard) Width() int              { return 80 }
func (k *fakeKeyboard) Close() error            { k.closed++; return nil }

func (k *fakeKeyboard) echoed() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.out.String()
}

const testCode = "AbCdEfGhIjKlMnOp#qrsTUVWX"

// lastDraw is what the last drawing of a line put on the screen: the line,
// and what is before the cursor.
func lastDraw(t *testing.T, echoed string) (line, beforeCursor string) {
	t.Helper()
	line, beforeCursor, ok := drawn(echoed)
	if !ok {
		t.Fatalf("no line was drawn: %q", echoed)
	}
	return line, beforeCursor
}

func drawn(echoed string) (line, beforeCursor string, ok bool) {
	i := strings.LastIndex(echoed, "\x1b8\x1b[J")
	if i < 0 {
		return "", "", false
	}
	parts := strings.SplitN(echoed[i+len("\x1b8\x1b[J"):], "\x1b8", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	before := parts[1]
	if j := strings.Index(before, "\x1b8"); j >= 0 {
		before = before[:j]
	}
	return parts[0], strings.TrimSuffix(before, "\r\n"), true
}

// lockedBuffer is written by ReadMasked while the test reads it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestMask(t *testing.T) {
	for in, want := range map[string]string{
		"":        "",
		"abc":     "abc",
		"abcde":   "abcde",
		"abcdef":  "*bcdef",
		testCode:  strings.Repeat("*", len(testCode)-5) + "TUVWX",
		"ééééééé": "**ééééé",
	} {
		if got := string(mask([]rune(in))); got != want {
			t.Errorf("mask(%q) = %q, want %q", in, got, want)
		}
	}
}

// A pasted code reaches the pipe exactly, with its line's end; the echo
// shows it masked, and never in full.
func TestReadMaskedSendsAPastedLine(t *testing.T) {
	kb := newFakeKeyboard()
	var lines bytes.Buffer
	keys := term.Parse([]byte("\x1b[200~" + testCode + "\x1b[201~\r"))
	kb.keys <- keys
	close(kb.keys)
	if end := ReadMasked(kb, &lines, nil); end != MaskedGone {
		t.Errorf("ended %v, want MaskedGone (the keys were closed)", end)
	}
	if lines.String() != testCode+"\n" {
		t.Errorf("sent %q, want %q", lines.String(), testCode+"\n")
	}
	echoed := kb.echoed()
	if strings.Contains(echoed, testCode[:len(testCode)-5]) || strings.Contains(echoed, "#") {
		t.Errorf("the code was echoed: %q", echoed)
	}
	masked := strings.Repeat("*", len(testCode)-5) + "TUVWX"
	if line, before := lastDraw(t, echoed); line != masked || before != masked {
		t.Errorf("drawn %q with %q before the cursor, want %q at its end", line, before, masked)
	}
	if !strings.HasSuffix(echoed, masked+"\r\n") {
		t.Errorf("Enter does not leave the line and end the row: %q", echoed)
	}
}

// The line editor's keys work, and the cursor is drawn where it is.
func TestReadMaskedEditsTheLine(t *testing.T) {
	kb := newFakeKeyboard()
	var lines lockedBuffer
	stop := make(chan struct{})
	ended := make(chan MaskedEnd, 1)
	go func() { ended <- ReadMasked(kb, &lines, stop) }()
	// "abcdefgX", Left twice, Backspace (the f goes), Delete (the g goes),
	// Ctrl-A, Delete (the a goes): "bcdeX".
	kb.keys <- term.Parse([]byte("abcdefgX\x1b[D\x1b[D\x7f\x1b[3~"))
	wait(t, func() bool {
		line, before, _ := drawn(kb.echoed())
		return line == "*bcdeX" && before == "*bcde"
	})
	kb.keys <- term.Parse([]byte("\x01\x1b[3~"))
	wait(t, func() bool {
		line, before, ok := drawn(kb.echoed())
		return ok && line == "bcdeX" && before == ""
	})
	kb.keys <- term.Parse([]byte("\x1b[F1\r"))
	wait(t, func() bool { return lines.String() != "" })
	close(stop)
	if end := <-ended; end != MaskedStopped {
		t.Errorf("ended %v, want MaskedStopped", end)
	}
	if lines.String() != "bcdeX1\n" {
		t.Errorf("sent %q", lines.String())
	}
}

// After Enter, the next line is read afresh: a program that asks again
// (a wrong code) gets the second line, and the second line is drawn at
// a place saved anew, after what the program wrote meanwhile.
func TestReadMaskedReadsTheNextLineAfresh(t *testing.T) {
	kb := newFakeKeyboard()
	var lines bytes.Buffer
	kb.keys <- term.Parse([]byte("first-line\r"))
	kb.keys <- term.Parse([]byte("\x1b[200~second-line\x1b[201~\r"))
	close(kb.keys)
	ReadMasked(kb, &lines, nil)
	if lines.String() != "first-line\nsecond-line\n" {
		t.Errorf("sent %q", lines.String())
	}
	echoed := kb.echoed()
	if n := strings.Count(echoed, "\x1b7"); n != 2 {
		t.Errorf("the place a line starts was saved %d times, want 2: %q", n, echoed)
	}
	if line, _ := lastDraw(t, echoed); line != "******-line" {
		t.Errorf("the second line was drawn as %q", line)
	}
}

// Control characters typed or pasted are not part of the line, and Esc
// does nothing.
func TestReadMaskedDropsControlCharacters(t *testing.T) {
	kb := newFakeKeyboard()
	var lines bytes.Buffer
	kb.keys <- term.Parse([]byte("a\tb\x1b\x1b[200~c\x07d\x1b[31me\x1b[201~\r"))
	close(kb.keys)
	ReadMasked(kb, &lines, nil)
	if lines.String() != "abcd[31me\n" {
		t.Errorf("sent %q", lines.String())
	}
}

// Ctrl-C ends the reading at once, sends nothing, and ends the row.
func TestReadMaskedCtrlC(t *testing.T) {
	kb := newFakeKeyboard()
	var lines bytes.Buffer
	kb.keys <- term.Parse([]byte("secret\x03more\r"))
	if end := ReadMasked(kb, &lines, nil); end != MaskedInterrupted {
		t.Errorf("ended %v, want MaskedInterrupted", end)
	}
	if lines.Len() != 0 {
		t.Errorf("sent %q", lines.String())
	}
	if !strings.HasSuffix(kb.echoed(), "\r\n") {
		t.Errorf("the row was not ended: %q", kb.echoed())
	}
}

// Closing stop ends the reading though nothing was typed.
func TestReadMaskedStopsWithNothingTyped(t *testing.T) {
	kb := newFakeKeyboard()
	stop := make(chan struct{})
	close(stop)
	if end := ReadMasked(kb, &bytes.Buffer{}, stop); end != MaskedStopped {
		t.Errorf("ended %v", end)
	}
	if kb.echoed() != "" {
		t.Errorf("echoed %q", kb.echoed())
	}
}

// A line that can no longer be sent (the program has gone) ends it.
func TestReadMaskedEndsWhenTheLinesCannotBeWritten(t *testing.T) {
	kb := newFakeKeyboard()
	kb.keys <- term.Parse([]byte("x\r"))
	if end := ReadMasked(kb, failWriter{}, nil); end != MaskedGone {
		t.Errorf("ended %v", end)
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, syscall.EPIPE }

func wait(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out")
}

// On a terminal, OpenKeyboard reads keys without echo or signals, leaves
// the terminal's output as it was (a line's end still returns the
// cursor), asks for bracketed paste, and Close puts all of it back.
func TestOpenKeyboardOnATerminal(t *testing.T) {
	p := openPty(t)
	before := p.termios()
	kb, err := OpenKeyboard(p.tty, p.tty)
	if err != nil {
		t.Fatal(err)
	}
	defer kb.Close()
	p.shown(term.PasteOn)
	now := p.termios()
	if now.Lflag&(syscall.ICANON|syscall.ECHO|syscall.ISIG) != 0 {
		t.Errorf("the terminal still echoes, edits lines or makes signals: lflag %#x", now.Lflag)
	}
	if now.Oflag != before.Oflag {
		t.Errorf("the output flags changed: %#x, were %#x", now.Oflag, before.Oflag)
	}
	p.typed("ab\x03")
	var got []term.Key
	wait(t, func() bool {
		select {
		case ks := <-kb.Keys():
			got = append(got, ks...)
		default:
		}
		return len(got) >= 3
	})
	if got[0].Rune != 'a' || got[1].Rune != 'b' || got[2].Type != term.KeyCtrlC {
		t.Errorf("read %+v", got)
	}
	start := time.Now()
	if err := kb.Close(); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("Close took %v", d)
	}
	p.shown(term.PasteOff)
	if after := p.termios(); after != before {
		t.Errorf("the terminal was not put back:\n was %+v\n now %+v", before, after)
	}
	if err := kb.Close(); err != nil {
		t.Errorf("a second Close: %v", err)
	}
}

// A line drawn and not entered when the reading ends has its row ended
// where the cursor is (the program may have written after it, which is
// not drawn over): what is written next (claude-profile's error) is not
// glued onto it.
func TestReadMaskedEndsTheRowOfALineLeft(t *testing.T) {
	for name, end := range map[string]func(kb *fakeKeyboard, stop chan struct{}){
		"stopped": func(kb *fakeKeyboard, stop chan struct{}) { close(stop) },
		"gone":    func(kb *fakeKeyboard, stop chan struct{}) { close(kb.keys) },
	} {
		t.Run(name, func(t *testing.T) {
			kb := newFakeKeyboard()
			stop := make(chan struct{})
			ended := make(chan MaskedEnd, 1)
			go func() { ended <- ReadMasked(kb, &bytes.Buffer{}, stop) }()
			kb.keys <- term.Parse([]byte("abcdefgh\x1b[D\x1b[D"))
			wait(t, func() bool { _, before, ok := drawn(kb.echoed()); return ok && before == "***def" })
			end(kb, stop)
			<-ended
			if want := "\x1b8***def\r\n"; !strings.HasSuffix(kb.echoed(), want) {
				t.Errorf("the echo does not end with %q: %q", want, kb.echoed())
			}
		})
	}
}

// A masked line holds maskedMax characters, more than a line typed
// elsewhere, and rows are made below it as it grows, not before.
func TestReadMaskedLongLine(t *testing.T) {
	kb := newFakeKeyboard()
	var lines bytes.Buffer
	kb.keys <- term.Parse([]byte("ab"))
	long := strings.Repeat("x", maskedMax+10)
	kb.keys <- term.Parse([]byte("\x1b[200~" + long + "\x1b[201~\r"))
	close(kb.keys)
	ReadMasked(kb, &lines, nil)
	if got := lines.String(); got != "ab"+long[:maskedMax-2]+"\n" {
		t.Errorf("sent %d characters, want %d", len(got)-1, maskedMax)
	}
	echoed := kb.echoed()
	first, _, _ := strings.Cut(echoed, "\x1b8\x1b[J")
	// Two characters from at most column 79 of 80: one row below.
	if first != "\x1bD\x1b[1A\x1b7" {
		t.Errorf("rows made for a short line: %q", first)
	}
	// 1000 characters from at most column 79 of 80: 13 rows below.
	if !strings.Contains(echoed, strings.Repeat("\x1bD", 13)+"\x1b[13A\x1b7") {
		t.Errorf("no rows were made for the long line")
	}
}
