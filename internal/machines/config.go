// Package machines is what claude-profile global-monitor knows of other
// machines: which ones (machines.json), and the link to each one's
// reporter, an ssh that runs claude-profile global-monitor --report there
// and is started again when it ends.
package machines

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/mithro/go-claude-profile/internal/xdg"
)

// DefaultCommand is what is run on a machine whose entry names none.
const DefaultCommand = "claude-profile global-monitor --report"

// Entry is one machine: the name it is shown under, what ssh is given to
// reach it, and what is run there.
type Entry struct {
	Name    string
	SSH     string
	Command string
}

// Path is machines.json, beside config.json. It is a file of its own
// because config.json takes no key an older claude-profile does not know,
// and the machines this is for may share one config and differ in version.
func Path(env map[string]string, home string) string {
	return filepath.Join(xdg.Dir(env, "XDG_CONFIG_HOME", filepath.Join(home, ".config")), "claude-profile", "machines.json")
}

// check refuses what ssh would take for something else: a name that is an
// option, or two arguments.
func check(what, s string) error {
	switch {
	case strings.HasPrefix(s, "-"):
		return fmt.Errorf("%s %q starts with -: ssh would take it for an option", what, s)
	case strings.ContainsFunc(s, unicode.IsControl):
		return fmt.Errorf("%s %q has a control character in it", what, s)
	case strings.ContainsFunc(s, unicode.IsSpace):
		return fmt.Errorf("%s %q has a space in it", what, s)
	}
	return nil
}

// fill gives an entry what it left out, and checks it.
func fill(e Entry) (Entry, error) {
	if e.Name == "" {
		return e, errors.New("a machine has no name")
	}
	if e.SSH == "" {
		e.SSH = e.Name
	}
	if e.Command == "" {
		e.Command = DefaultCommand
	}
	if err := check("the name", e.Name); err != nil {
		return e, err
	}
	if err := check("the ssh name", e.SSH); err != nil {
		return e, err
	}
	return e, nil
}

// Load reads machines.json: {"machines": [...]}, each a name, or an
// object with name and, when they differ from the name and the default,
// ssh and command. A missing file is no machines.
func Load(path string) ([]Entry, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	fail := func(err error) ([]Entry, error) { return nil, fmt.Errorf("%s: %w", path, err) }
	var file struct {
		Machines []json.RawMessage `json:"machines"`
	}
	if err := strict(data, &file); err != nil {
		return fail(err)
	}
	var out []Entry
	seen := map[string]bool{}
	for _, raw := range file.Machines {
		var e Entry
		var name string
		var object struct {
			Name    string  `json:"name"`
			SSH     string  `json:"ssh"`
			Command *string `json:"command"`
		}
		switch {
		case json.Unmarshal(raw, &name) == nil:
			e.Name = name
		case len(bytes.TrimSpace(raw)) > 0 && bytes.TrimSpace(raw)[0] == '{':
			if err := strict(raw, &object); err != nil {
				return fail(err)
			}
			e = Entry{Name: object.Name, SSH: object.SSH}
			if object.Command != nil {
				if strings.TrimSpace(*object.Command) == "" {
					return fail(fmt.Errorf("the machine %q has an empty command", object.Name))
				}
				e.Command = *object.Command
			}
		default:
			return fail(fmt.Errorf("the entry %s is neither a name nor an object", raw))
		}
		e, err := fill(e)
		if err != nil {
			return fail(err)
		}
		if seen[e.Name] {
			return fail(fmt.Errorf("the machine %q is there twice", e.Name))
		}
		seen[e.Name] = true
		out = append(out, e)
	}
	return out, nil
}

// strict decodes JSON, an unknown key being an error that names it.
func strict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// Pick is the machines to show: those named on the command line when any
// are, else the file's. One named there that the file has by name is
// reached as the file says.
func Pick(file []Entry, args []string) ([]Entry, error) {
	if len(args) == 0 {
		return file, nil
	}
	var out []Entry
	seen := map[string]bool{}
	for _, arg := range args {
		e := Entry{Name: arg}
		for _, f := range file {
			if f.Name == arg {
				e = f
			}
		}
		e, err := fill(e)
		if err != nil {
			return nil, err
		}
		if seen[e.Name] {
			return nil, fmt.Errorf("the machine %q is given twice", e.Name)
		}
		seen[e.Name] = true
		out = append(out, e)
	}
	return out, nil
}

// IsThisMachine reports whether e names the machine whose host name is
// hostname: by it, with or without its domain and whatever the case, or
// as localhost. One that ssh reaches by another name is told by its
// hello (Link.Self).
func IsThisMachine(e Entry, hostname string) bool {
	short := func(s string) string {
		if i := strings.LastIndexByte(s, '@'); i >= 0 {
			s = s[i+1:]
		}
		s = strings.ToLower(s)
		if s == "localhost" || s == "127.0.0.1" || s == "::1" {
			return "localhost"
		}
		host, _, _ := strings.Cut(s, ".")
		return host
	}
	for _, name := range []string{e.Name, e.SSH} {
		if s := short(name); s == "localhost" || (hostname != "" && s == short(hostname)) {
			return true
		}
	}
	return false
}

// SSHArgv is the command that reaches e's reporter. BatchMode keeps ssh
// from asking for a password in the middle of a screen: a machine that
// would ask fails, and says so. The options come before --, so
// ~/.ssh/config still sets everything else; the name comes after it, so
// it is never an option; and the command is one argument, for the shell
// there.
func SSHArgv(e Entry) []string {
	return []string{"ssh", "-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3",
		"--", e.SSH, e.Command}
}
