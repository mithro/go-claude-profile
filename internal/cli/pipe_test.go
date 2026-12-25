package cli

import (
	"bufio"
	"io"
	"testing"
	"time"
)

// A program started with pipes is written to and read from, and Kill
// ends it and whatever it started, though it would run on.
func TestPipeProgram(t *testing.T) {
	p, err := pipeProgram([]string{"/bin/sh", "-c", "echo hello; read x; echo \"$x\" >&2; sleep 300 & sleep 300"})
	if err != nil {
		t.Fatal(err)
	}
	out, errs := bufio.NewReader(p.Stdout), bufio.NewReader(p.Stderr)
	if line, _ := out.ReadString('\n'); line != "hello\n" {
		t.Errorf("it said %q", line)
	}
	io.WriteString(p.Stdin, "to you\n")
	if line, _ := errs.ReadString('\n'); line != "to you\n" {
		t.Errorf("on standard error it said %q", line)
	}
	done := make(chan error, 1)
	go func() { done <- p.Wait() }()
	p.Kill()
	p.Kill()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a killed program ended well")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Kill did not end the program")
	}
	if _, err := pipeProgram([]string{"/no/such/program"}); err == nil {
		t.Error("a program that is not there was started")
	}
}
