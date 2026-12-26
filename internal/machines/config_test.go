package machines

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func load(t *testing.T, body string) ([]Entry, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "machines.json")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func TestLoad(t *testing.T) {
	got, err := load(t, `{"machines": ["x1c-work", {"name": "big", "ssh": "tim@big.example.net", "command": "/opt/bin/claude-profile global-monitor --report"}, {"name": "plain"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{{Name: "x1c-work", SSH: "x1c-work", Command: DefaultCommand},
		{Name: "big", SSH: "tim@big.example.net", Command: "/opt/bin/claude-profile global-monitor --report"},
		{Name: "plain", SSH: "plain", Command: DefaultCommand}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	// No file is no machines; an empty list too.
	if got, err := Load(filepath.Join(t.TempDir(), "none.json")); err != nil || len(got) != 0 {
		t.Errorf("a missing file: %v, %v", got, err)
	}
	if got, err := load(t, `{"machines": []}`); err != nil || len(got) != 0 {
		t.Errorf("an empty list: %v, %v", got, err)
	}
	if got, err := load(t, `{}`); err != nil || len(got) != 0 {
		t.Errorf("no list: %v, %v", got, err)
	}
}

func TestLoadRefuses(t *testing.T) {
	for body, want := range map[string]string{
		`nonsense`:                                     "machines.json",
		`{"machines": ["a"], "other": 1}`:              `"other"`,
		`{"machines": [{"name": "a", "port": 22}]}`:    `"port"`,
		`{"machines": [12]}`:                           "neither a name nor an object",
		`{"machines": [{"ssh": "a"}]}`:                 "has no name",
		`{"machines": [""]}`:                           "has no name",
		`{"machines": ["a", {"name": "a"}]}`:           `"a" is there twice`,
		`{"machines": ["-oProxyCommand=x"]}`:           "starts with -",
		`{"machines": [{"name": "a", "ssh": "-x"}]}`:   "starts with -",
		`{"machines": ["a b"]}`:                        "a space",
		`{"machines": [{"name": "a", "ssh": "h x"}]}`:  "a space",
		`{"machines": ["a\u0007"]}`:                    "a control character",
		`{"machines": [{"name": "a", "command": ""}]}`: "an empty command",
		`{"machines": "a"}`:                            "machines.json",
	} {
		if _, err := load(t, body); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "machines.json") {
			t.Errorf("%s: %v, want %q and the file's name", body, err, want)
		}
	}
}

// Machines named on the command line take the file's place; one the file
// has by name is reached as the file says.
func TestPick(t *testing.T) {
	file := []Entry{{Name: "x1c", SSH: "x1c", Command: DefaultCommand}, {Name: "big", SSH: "tim@big.example.net", Command: "/opt/cp --report"}}
	if got, err := Pick(file, nil); err != nil || !reflect.DeepEqual(got, file) {
		t.Errorf("no arguments: %+v, %v", got, err)
	}
	got, err := Pick(file, []string{"big", "other.example"})
	want := []Entry{file[1], {Name: "other.example", SSH: "other.example", Command: DefaultCommand}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"a", "a"}, `"a" is given twice`},
		{[]string{"-oProxyCommand=x"}, "starts with -"},
		{[]string{"a b"}, "a space"},
		{[]string{""}, "has no name"},
	} {
		if _, err := Pick(file, tc.args); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: %v, want %q", tc.args, err, tc.want)
		}
	}
}

// ssh is given options that keep it from asking anything, then --, then
// the machine and the command as two arguments: no shell on this side,
// and a name can never be an option.
func TestSSHArgv(t *testing.T) {
	got := SSHArgv(Entry{Name: "big", SSH: "tim@big.example.net", Command: "claude-profile global-monitor --report"})
	want := []string{"ssh", "-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3",
		"--", "tim@big.example.net", "claude-profile global-monitor --report"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestIsThisMachine(t *testing.T) {
	for _, tc := range []struct {
		e    Entry
		host string
		want bool
	}{
		{Entry{Name: "x1c", SSH: "x1c"}, "x1c", true},
		{Entry{Name: "x1c", SSH: "x1c"}, "x1c.example.net", true},
		{Entry{Name: "x1c.example.net", SSH: "x1c.example.net"}, "x1c", true},
		{Entry{Name: "laptop", SSH: "tim@x1c"}, "x1c", true},
		{Entry{Name: "laptop", SSH: "X1C"}, "x1c", true},
		{Entry{Name: "me", SSH: "localhost"}, "x1c", true},
		{Entry{Name: "me", SSH: "tim@127.0.0.1"}, "x1c", true},
		{Entry{Name: "big", SSH: "big"}, "x1c", false},
		{Entry{Name: "x1c2", SSH: "x1c2"}, "x1c", false},
		{Entry{Name: "big", SSH: "big"}, "", false},
		// What ssh is given decides, not what the machine is called here.
		{Entry{Name: "x1c", SSH: "other.example.net"}, "x1c", false},
		{Entry{Name: "dev", SSH: "dev.site-b"}, "dev.site-a", false},
		{Entry{Name: "dev", SSH: "dev.site-a"}, "dev.site-a", true},
	} {
		if got := IsThisMachine(tc.e, tc.host); got != tc.want {
			t.Errorf("%+v on %q: %v, want %v", tc.e, tc.host, got, tc.want)
		}
	}
}

func TestPath(t *testing.T) {
	if got := Path(map[string]string{}, "/home/u"); got != "/home/u/.config/claude-profile/machines.json" {
		t.Errorf("got %q", got)
	}
	if got := Path(map[string]string{"XDG_CONFIG_HOME": "/x"}, "/home/u"); got != "/x/claude-profile/machines.json" {
		t.Errorf("got %q", got)
	}
}
