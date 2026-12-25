package config

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mithro/go-claude-profile/internal/colour"
)

// The functions here change the configuration for the user. They write the
// local file (config.local.json, the path they are given) and no other: the
// base and host files are only read, so a change to what one of them says
// is made in the local file, which is merged over it. The file may have
// been written by hand (some settings have no command yet), so a change
// keeps every key the file has, in the order the file has them: only the
// value asked for is replaced. The one exception is the note on who writes
// the file, "_comment": every write puts it first, with ManagedComment as
// its text, wherever it was and whatever it said. The layout is normalised
// (two-space indentation, a list of plain values on one line).
//
// Nothing locks the file. A write replaces the whole file with what was
// read a moment before plus the one change, so an edit saved by hand
// between that read and the rename is lost, and so is the command's change
// when an editor that had the file open saves its older text afterwards.
// The README tells the person editing; the comment in the file does not.

// ManagedComment is the value of the "_comment" key that every write puts
// first in the file. JSON has no comments, so the note is a key: Load
// accepts it and ignores what it says. It says only what is true whatever
// commands exist: it names no key and no command (the README does), and it
// does not say the file must not be edited, because most keys have no
// command. A file with an older text gets this one at the next write.
const ManagedComment = "claude-profile writes this file: each of its commands that changes a setting rewrites the layout and puts this comment first. " +
	"Use the command for a setting that has one and edit the other keys by hand; claude-profile's README says which are which."

// commentKey is the key the note is written under.
const commentKey = "_comment"

// member is one key of an object, in the file's order.
type member struct {
	key string
	val any
}

// object is a JSON object that remembers the order of its keys.
type object []member

func (o object) get(key string) (any, bool) {
	for _, m := range o {
		if m.key == key {
			return m.val, true
		}
	}
	return nil, false
}

// set replaces key's value, or adds the key at the end.
func (o *object) set(key string, val any) {
	for i, m := range *o {
		if m.key == key {
			(*o)[i].val = val
			return
		}
	}
	*o = append(*o, member{key, val})
}

// field is the key the object has for a field of the config: Load reads a
// field's name whatever its case ("Profiles" is profiles), so an edit must
// change that key and not add a second one beside it. A key that names a
// profile or a Chrome is not a field: there case matters.
func (o object) field(name string) string {
	for _, m := range o {
		if strings.EqualFold(m.key, name) {
			return m.key
		}
	}
	return name
}

// setFirst makes key the first key, with val, and removes every other
// spelling of it (Load reads a field's name whatever its case).
func (o *object) setFirst(key string, val any) {
	out := object{{key, val}}
	for _, m := range *o {
		if !strings.EqualFold(m.key, key) {
			out = append(out, m)
		}
	}
	*o = out
}

// child returns the object at key, making it if the key is absent.
func (o *object) child(key string) (*object, error) {
	for i, m := range *o {
		if m.key != key {
			continue
		}
		sub, ok := m.val.(*object)
		if !ok {
			return nil, fmt.Errorf("%q is not an object", key)
		}
		(*o)[i].val = sub
		return sub, nil
	}
	sub := &object{}
	*o = append(*o, member{key, sub})
	return sub, nil
}

func parseOrdered(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := parseValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("text after the JSON value")
	}
	return v, nil
}

func parseValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil // string, json.Number, bool or nil
	}
	switch delim {
	case '{':
		obj := &object{}
		for dec.More() {
			k, err := dec.Token()
			if err != nil {
				return nil, err
			}
			v, err := parseValue(dec)
			if err != nil {
				return nil, err
			}
			if _, twice := obj.get(k.(string)); twice {
				// Load would use the last, an edit would change the
				// first: neither is what the file's owner meant.
				return nil, fmt.Errorf("the key %q is there twice in one object", k)
			}
			*obj = append(*obj, member{k.(string), v})
		}
		_, err := dec.Token()
		return obj, err
	case '[':
		arr := []any{}
		for dec.More() {
			v, err := parseValue(dec)
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		_, err := dec.Token()
		return arr, err
	}
	return nil, fmt.Errorf("unexpected %v", delim)
}

func scalarJSON(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

func isScalar(v any) bool {
	switch v.(type) {
	case *object, []any:
		return false
	}
	return true
}

func writeOrdered(b *strings.Builder, v any, indent string) {
	switch t := v.(type) {
	case *object:
		if len(*t) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for i, m := range *t {
			b.WriteString(indent + "  " + scalarJSON(m.key) + ": ")
			writeOrdered(b, m.val, indent+"  ")
			if i < len(*t)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString(indent + "}")
	case []any:
		if len(t) == 0 {
			b.WriteString("[]")
			return
		}
		if !slices.ContainsFunc(t, func(e any) bool { return !isScalar(e) }) {
			parts := make([]string, len(t))
			for i, e := range t {
				parts[i] = scalarJSON(e)
			}
			b.WriteString("[" + strings.Join(parts, ", ") + "]")
			return
		}
		b.WriteString("[\n")
		for i, e := range t {
			b.WriteString(indent + "  ")
			writeOrdered(b, e, indent+"  ")
			if i < len(t)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString(indent + "]")
	default:
		b.WriteString(scalarJSON(v))
	}
}

// SetDefaultChrome makes chrome the default Chrome of profile in the
// local file at path: it moves to the front of profiles.<profile>.chromes,
// or is added there. The other Chromes the profile may use stay, in their
// order. chrome must be one of the file's chromes. The result is checked
// as Load checks a config before it replaces the file, so a change that
// would leave a configuration Load rejects changes nothing.
func SetDefaultChrome(path, home, profile, chrome string) error {
	return edit(path, home, func(root *object, f *File) error {
		if _, ok := f.Chromes[chrome]; !ok {
			return fmt.Errorf("no Chrome named %q in %s (chromes: %s)", chrome, path, strings.Join(f.ChromeNames(), ", "))
		}
		profiles, err := root.child(root.field("profiles"))
		if err != nil {
			return err
		}
		prof, err := profiles.child(f.ProfileKey(profile))
		if err != nil {
			return err
		}
		list := []any{chrome}
		for _, name := range f.ProfileChromes(profile) {
			if name != chrome {
				list = append(list, name)
			}
		}
		prof.set(prof.field("chromes"), list)
		return nil
	}, func(after *File) error {
		if got := after.ProfileChromes(profile); len(got) == 0 || got[0] != chrome {
			return fmt.Errorf("%s would still not be the default Chrome of %s", chrome, profile)
		}
		return nil
	})
}

// AddChrome adds the purpose Chrome name to the chromes of the local file
// at path: its purpose and account, and its hosts, home and cdp when it has
// them (a colour is not written: the Chrome has its account's). A Chrome
// of that name that is already there is left as it is when it has the same
// purpose and account, and is an error otherwise. Like SetDefaultChrome, a
// change the result of which Load would reject changes nothing.
func AddChrome(path, home, name string, c Chrome) error {
	same := func(have Chrome) bool {
		return have.Purpose == c.Purpose && strings.EqualFold(have.Account, c.Account)
	}
	return edit(path, home, func(root *object, f *File) error {
		if err := ValidChromeName(name); err != nil {
			return err
		}
		if c.Purpose == "" {
			return fmt.Errorf("chromes.%s: only a purpose Chrome is added by a command", name)
		}
		if have, ok := f.Chromes[name]; ok {
			if same(have) {
				return nil
			}
			return fmt.Errorf("a Chrome named %q is already in %s, and is not the %s Chrome of %s", name, path, c.Purpose, c.Account)
		}
		chromes, err := root.child(root.field("chromes"))
		if err != nil {
			return err
		}
		entry := &object{{"purpose", c.Purpose}, {"account", c.Account}}
		if len(c.Hosts) > 0 {
			hosts := make([]any, len(c.Hosts))
			for i, h := range c.Hosts {
				hosts[i] = h
			}
			entry.set("hosts", hosts)
		}
		if c.Home != "" {
			entry.set("home", c.Home)
		}
		if c.CDP {
			entry.set("cdp", true)
		}
		chromes.set(name, entry)
		return nil
	}, func(after *File) error {
		if have, ok := after.Chromes[name]; !ok || !same(have) {
			return fmt.Errorf("%s would not be the %s Chrome of %s", name, c.Purpose, c.Account)
		}
		return nil
	})
}

// SetProfileConfig records name as the config of profile in the local file
// at path (profiles.<profile>.config). name must be a config the file knows.
// Like SetDefaultChrome, a change the result of which Load would reject
// changes nothing.
func SetProfileConfig(path, home, profile, name string) error {
	return RecordNewProfile(path, home, profile, name, "")
}

// RecordNewProfile is SetProfileConfig for a profile that was just made:
// in the same change it records account as the account the profile is
// expected to be logged in as (profiles.<profile>.account), unless account
// is "" or the file already gives the profile one.
func RecordNewProfile(path, home, profile, name, account string) error {
	return edit(path, home, func(root *object, f *File) error {
		if _, ok := f.ConfigNamed(name); !ok {
			return fmt.Errorf("no config named %q in %s (configs: %s)", name, path, strings.Join(f.ConfigNames(), ", "))
		}
		profiles, err := root.child(root.field("profiles"))
		if err != nil {
			return err
		}
		// Under the key the file has for the profile, in either spelling:
		// both would be a file Load rejects.
		prof, err := profiles.child(f.ProfileKey(profile))
		if err != nil {
			return err
		}
		prof.set(prof.field("config"), name)
		if account != "" && f.ProfileConf(profile).Account == "" {
			prof.set(prof.field("account"), account)
		}
		return nil
	}, func(after *File) error {
		if got := after.ProfileConf(profile).Config; got != name {
			return fmt.Errorf("the config of %s would be %q, not %q", profile, got, name)
		}
		if account != "" && after.ProfileConf(profile).Account == "" {
			return fmt.Errorf("the account of %s would not be recorded", profile)
		}
		return nil
	})
}

// accountList is the file's "accounts" as a list, with the key it is
// under: an empty list under "accounts" when the file has none (or null).
func accountList(root *object) (key string, list []any, err error) {
	key = root.field("accounts")
	v, _ := root.get(key)
	switch t := v.(type) {
	case nil:
		return key, nil, nil
	case []any:
		return key, t, nil
	}
	return "", nil, fmt.Errorf("%q is not a list", key)
}

// accountEntry is where in list the account email is, or -1: an entry is
// an email, or an object with one, and Load compares them without their
// case or the space around them.
func accountEntry(list []any, email string) int {
	for i, e := range list {
		var has any = e
		if obj, ok := e.(*object); ok {
			has, _ = obj.get(obj.field("email"))
		}
		if s, ok := has.(string); ok && strings.EqualFold(strings.TrimSpace(s), email) {
			return i
		}
	}
	return -1
}

// SetAccountColour makes c the colour of the account email in the config
// file at path: its entry in "accounts" gets c as its "color". An entry
// that was only the email becomes {"email", "color"}, with the email as
// it was written; an account that is not in the list is added at its end.
// No other entry, and no other key, changes. c must be a colour Load
// accepts, and neither the one reserved for accounts without a colour nor
// one whose light or dark value looks like it (colour.LooksReserved: Load
// itself refuses only the reserved values, in a file written by hand). Like
// SetDefaultChrome, a change the result of which Load would reject changes
// nothing.
func SetAccountColour(path, home, email string, c colour.Colour) error {
	email = strings.TrimSpace(email)
	if email == "" {
		return errors.New("an account's email is required")
	}
	if err := c.Validate(); err != nil {
		return err
	}
	if err := c.CheckNotNearReserved(); err != nil {
		return err
	}
	return edit(path, home, func(root *object, f *File) error {
		key, list, err := accountList(root)
		if err != nil {
			return err
		}
		col := &object{{"light", c.Light}, {"dark", c.Dark}, {"xterm", c.Xterm}}
		switch i := accountEntry(list, email); {
		case i < 0:
			list = append(list, &object{{"email", email}, {"color", col}})
		default:
			obj, ok := list[i].(*object)
			if !ok {
				obj = &object{{"email", list[i]}}
				list[i] = obj
			}
			obj.set(obj.field("color"), col)
		}
		root.set(key, list)
		return nil
	}, func(after *File) error {
		if got, src := after.ColourFor(email); got != c || src != ColourFromConfig {
			return fmt.Errorf("the colour of %s would be %+v, not %+v", email, got, c)
		}
		return nil
	})
}

// ClearAccountColour takes the colour of the account email away. Its entry
// in "accounts" of the local file becomes its email alone (an entry holds
// nothing but the email and the colour), and is added when only the base or
// host file has the account: it takes the place of theirs. The account
// from then on has the reserved colour. An account that has no colour is an
// error, and nothing is written.
func ClearAccountColour(path, home, email string) error {
	email = strings.TrimSpace(email)
	return edit(path, home, func(root *object, f *File) error {
		if _, src := f.ColourFor(email); email == "" || src != ColourFromConfig {
			return fmt.Errorf("%s has no colour in %s", cmp.Or(email, "no account"), path)
		}
		key, list, err := accountList(root)
		if err != nil {
			return err
		}
		if i := accountEntry(list, email); i < 0 {
			list = append(list, email)
		} else if obj, ok := list[i].(*object); ok {
			list[i], _ = obj.get(obj.field("email"))
		}
		root.set(key, list)
		return nil
	}, func(after *File) error {
		if _, src := after.ColourFor(email); src == ColourFromConfig {
			return fmt.Errorf("%s would still have a colour", email)
		}
		if !slices.ContainsFunc(after.AccountEmails(), func(e string) bool { return strings.EqualFold(e, email) }) {
			return fmt.Errorf("%s would no longer be in accounts", email)
		}
		return nil
	})
}

// edit loads the configuration of path, the local file, lets change alter
// that file's own ordered form, and replaces the file with the result if
// the three files still load with it and check accepts what they load as:
// the change is judged by what Load makes of the new text, not by what was
// meant. change is given the merged configuration. The new text is written
// beside the file and renamed over it, so a crash leaves the old file or the
// new one.
func edit(path, home string, change func(root *object, f *File) error, check func(after *File) error) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		data = []byte("{}")
	} else if err != nil {
		return err
	}
	f, err := Load(path, home)
	if err != nil {
		return err
	}
	parsed, err := parseOrdered(data)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	root, ok := parsed.(*object)
	if !ok {
		return fmt.Errorf("%s: not a JSON object", path)
	}
	if err := change(root, f); err != nil {
		return err
	}
	root.setFirst(commentKey, ManagedComment)
	var b strings.Builder
	writeOrdered(&b, root, "")
	b.WriteByte('\n')

	// A file that is a symlink (kept in a dotfiles repository) stays
	// one: the file it leads to is the one replaced. A symlinked directory
	// above it needs nothing special.
	target := path
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		// Load has refused a link that leads nowhere.
		if target, err = filepath.EvalSymlinks(path); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	if fi, err := os.Stat(target); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(b.String()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	after, err := load(filepath.Join(dir, BaseFile), filepath.Join(dir, HostFile), tmp.Name(), path, home)
	if err != nil {
		return fmt.Errorf("the change would leave a configuration that does not load, so nothing was written: %w", err)
	}
	if err := check(after); err != nil {
		return fmt.Errorf("%s was not changed: %w (is a key there in two spellings?)", path, err)
	}
	return os.Rename(tmp.Name(), target)
}
