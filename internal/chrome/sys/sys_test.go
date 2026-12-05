package sys

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunToWriters(t *testing.T) {
	var out, errb bytes.Buffer
	r, err := OS{}.Run(Cmd{Argv: []string{"sh", "-c", "read x; echo got $x; echo oops >&2; exit 4"},
		Stdin: strings.NewReader("typed\n"), Stdout: &out, Stderr: &errb})
	if err != nil || r.Code != 4 || r.Stdout != "" || r.Stderr != "" {
		t.Fatalf("%+v %v", r, err)
	}
	if out.String() != "got typed\n" || errb.String() != "oops\n" {
		t.Errorf("%q %q", out.String(), errb.String())
	}
}
