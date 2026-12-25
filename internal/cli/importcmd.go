package cli

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/configs"
	"github.com/mithro/go-claude-profile/internal/layers"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/usage"
)

const importUsage = "import [--file PATH] [--for PROFILE] [--drift] PROFILE [KEY...]"

func init() {
	register(command{"import", "copy a profile's value of a key into its settings files: " + importUsage, cmdImport})
}

// importKey is a key whose value is imported.
type importKey struct {
	kind layers.Kind
	path []string
}

func (k importKey) String() string { return k.kind.String() + ":" + layers.Key(k.path) }

// importFile is a settings file that import writes.
type importFile struct {
	kind   layers.Kind
	name   string         // as the list has it
	path   string         // the one path there is of it (listedPath)
	linked bool           // a link leads to it (throughLink)
	values map[string]any // what it has, and once written has
	// text is what the file holds, with each key merged in so far; nil for
	// a file that is not there or has no key, which is written anew.
	text []byte
	keys []imported
}

// imported is a key that goes into a file, and the value it gets.
type imported struct {
	importKey
	value any
}

// cmdImport copies the values that a profile has now into settings files
// that it, or the profile of --for, lists. Everything is worked out and
// checked before the first file is written. No value is ever printed.
func cmdImport(args []string, d Deps) int {
	flags := flag.NewFlagSet("import", flag.ContinueOnError)
	flags.SetOutput(d.Stderr)
	file := flags.String("file", "", "the listed settings file to write, in place of the last one")
	forName := flags.String("for", "", "the profile whose settings files are written, in place of PROFILE's")
	drift := flags.Bool("drift", false, "import every managed key that PROFILE has another value of, or has and must not")
	if code, ok := parseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() == 0 || *drift != (flags.NArg() == 1) {
		return fail(d, usage.Errorf("usage: %s %s (KEY is settings:PATH or global:PATH, and does not go with --drift)", toolName, importUsage))
	}
	if *drift && *forName != "" {
		return fail(d, usage.Errorf("--drift and --for do not go together"))
	}
	var keys []importKey
	for _, arg := range flags.Args()[1:] {
		kind, path, err := layers.ParseKey(arg)
		if err != nil {
			return fail(d, usage.Errorf("%v", err))
		}
		if unit := layers.Unit(kind, path); len(unit) < len(path) && layers.IsSet(kind, unit) {
			set := importKey{kind, unit}
			return fail(d, usage.Errorf("%s: %s is a list, whose members are not imported one by one: import %s", arg, set, set))
		}
		keys = append(keys, importKey{kind, path})
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	from, err := w.lookup(flags.Arg(0))
	if err != nil {
		return fail(d, err)
	}
	to := from
	if *forName != "" {
		if to, err = w.lookup(*forName); err != nil {
			return fail(d, err)
		}
	}
	if to.Reserved() {
		if *forName == "" && !*drift {
			return fail(d, usage.Errorf("profile %s is %s and has no settings files of its own: name the profile to import for with --for", from.Name, profile.ReservedNote))
		}
		return fail(d, w.reserved(to, "changes nothing"))
	}
	// The files must load as they are: this is an error when they do not.
	e, err := w.resolveFor(to.Name, "")
	if err != nil {
		return fail(d, err)
	}

	if err := w.checkFile(to.Name, e.Lists, keys, *file); err != nil {
		return fail(d, err)
	}

	var notes []string
	if *drift {
		diffs, err := configs.Diff(e, dirOf(w, from))
		if err != nil {
			return fail(d, err)
		}
		keys, notes = driftKeys(diffs)
	}
	have, err := valuesOf(w, from, keys, *drift)
	if err != nil {
		return fail(d, err)
	}
	plan, err := w.planImport(from.Name, to.Name, e.Lists, keys, have, *file, *drift)
	for _, null := range plan.nulls {
		fmt.Fprintln(d.Stderr, term.Printable(null+" is null in the profile: not imported"))
	}
	if err != nil {
		code := exitOK
		for _, err := range joined(err) {
			code = fail(d, err)
		}
		return code
	}
	notes = append(notes, plan.notes...)
	for _, f := range plan.files {
		if err := w.writeImport(d, f); err != nil {
			return fail(d, fmt.Errorf("%s: %w", f.name, err))
		}
		for _, key := range f.keys {
			fmt.Fprintln(d.Stdout, term.Printable(f.name+": "+key.String()))
		}
	}
	for _, part := range plan.parts {
		fmt.Fprintln(d.Stderr, term.Printable(part))
	}
	for _, note := range notes {
		fmt.Fprintln(d.Stdout, term.Printable("not imported: "+note))
	}
	if *drift && len(plan.files) == 0 && len(notes) == 0 {
		fmt.Fprintf(d.Stdout, "profile %s: nothing to import\n", from.Name)
	}
	if e, err = w.resolveFor(to.Name, ""); err != nil {
		return fail(d, err)
	}
	for _, f := range plan.files {
		if err := warnOverridden(d, f, e); err != nil {
			return fail(d, err)
		}
	}
	return exitOK
}

// importPlan is what import is about to write, and to say.
type importPlan struct {
	files []*importFile
	parts []string // of the keys that are part of a value imported whole
	notes []string // of the keys that are not imported
	nulls []string // the nulls left out of what is imported, by key
}

// planImport works out which file each key goes into and what that file then
// holds: the values have, which the profile from has, merged into what the
// file has by the rules the listed files are merged with. The lists are those
// of the profile to. A key that cannot be imported is an error, and all of
// them are told; but with drift a null is a note. A null that is an entry of
// a value merged entry by entry is left out: in a settings file it would say
// that the entry must be absent, and the profile's does not. The plan has
// those also when there is an error.
func (w *world) planImport(from, to string, lists config.Lists, keys []importKey, have map[layers.Kind]map[string]any, file string, drift bool) (*importPlan, error) {
	plan := &importPlan{}
	var errs []error
	for _, key := range keys {
		v, ok := layers.Get(have[key.kind], key.path)
		if !ok {
			errs = append(errs, fmt.Errorf("%s has no %s", from, key))
			continue
		}
		if unit := layers.Unit(key.kind, key.path); len(unit) < len(key.path) {
			whole := importKey{key.kind, unit}
			plan.parts = append(plan.parts, fmt.Sprintf("%s is part of %s, which is one value: all of %s was imported", key, whole, whole))
			key = whole
			v, _ = layers.Get(have[key.kind], key.path)
		}
		what := "is null"
		if v != nil {
			what = "has nothing but nulls"
			v = withoutNulls(key, v, func(null importKey) {
				if !slices.Contains(plan.nulls, null.String()) {
					plan.nulls = append(plan.nulls, null.String())
				}
			})
		}
		if v == nil {
			const why = "and null in a settings file says that it must be absent"
			if drift {
				plan.notes = append(plan.notes, fmt.Sprintf("%s %s in the profile, %s", key, what, why))
			} else {
				errs = append(errs, fmt.Errorf("%s %s in profile %s, %s", key, what, from, why))
			}
			continue
		}
		f, err := w.importFileFor(plan, to, lists, key.kind, file)
		if err == nil {
			err = f.add(imported{key, v})
		}
		if err != nil {
			return plan, errors.Join(append(errs, err)...)
		}
	}
	return plan, errors.Join(errs...)
}

// withoutNulls is the value v at key without the nulls that are entries of an
// object merged entry by entry, each of which is told to found. An object
// with nothing left once they are out goes too: nil when that is v itself.
// Any other value is compared as it is written, and stays whole.
func withoutNulls(key importKey, v any, found func(importKey)) any {
	if v == nil {
		found(key)
		return nil
	}
	object, ok := v.(map[string]any)
	if !ok || len(object) == 0 || !layers.IsByEntry(key.kind, key.path) {
		return v
	}
	out := map[string]any{}
	for _, name := range slices.Sorted(maps.Keys(object)) {
		if kept := withoutNulls(importKey{key.kind, append(slices.Clip(key.path), name)}, object[name], found); kept != nil {
			out[name] = kept
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// layer is a settings file, called name, that has the key alone.
func (k imported) layer(name string) (layers.Layer, error) {
	values := map[string]any{}
	err := layers.Set(values, k.path, k.value)
	return layers.Layer{Name: name, Values: values}, err
}

// add merges the key into what the file has, as if a later file gave it:
// what the file has beside it stays, and in its text every byte that is not
// of the key (configs.MergeText). It is an error when the file could then
// not be merged with the others, which depends on it alone.
func (f *importFile) add(key imported) error {
	if slices.ContainsFunc(f.keys, func(k imported) bool { return k.String() == key.String() }) {
		return nil
	}
	alone, err := key.layer(f.name)
	if err != nil {
		return err
	}
	m, err := layers.Merge(f.kind, []layers.Layer{{Name: f.name, Values: f.values}, alone})
	if err != nil {
		return err
	}
	if f.text != nil {
		text, err := configs.MergeText(f.text, f.kind, key.path, key.value)
		if err != nil {
			return fmt.Errorf("%s: %w", f.name, err)
		}
		// The text must say what the merge gave, or it is not written.
		if held, err := configs.ObjectOf(text); err != nil {
			return fmt.Errorf("%s: %w", f.name, err)
		} else if now, err := layers.Merge(f.kind, []layers.Layer{{Name: f.name, Values: held}}); err != nil || !configs.Equal(now.Values, m.Values) {
			return fmt.Errorf("%s could not be changed as meant for %s, so nothing was written", f.name, key)
		}
		f.text = text
	}
	f.values = m.Values
	f.keys = append(f.keys, key)
	return nil
}

// driftKeys are the managed keys that the profile has another value of, or
// has and must not, and a note for each that it lacks, or lacks a member of:
// there is nothing to import for those.
func driftKeys(diffs []configs.Difference) (keys []importKey, notes []string) {
	for _, diff := range diffs {
		key := importKey{layers.Global, diff.Path}
		if diff.Kind == configs.KindSettings {
			key.kind = layers.Settings
		}
		switch diff.Drift {
		case layers.Differs, layers.Present:
			keys = append(keys, key)
		case layers.Missing, layers.Lacks:
			note := key.String() + " is missing from the profile; apply puts it back"
			// A set has a difference for each member it lacks.
			if !slices.Contains(notes, note) {
				notes = append(notes, note)
			}
		}
	}
	return keys, notes
}

// valuesOf reads the files of the profile p that the keys are of, or with
// both the two of them. One that is not there has no values.
func valuesOf(w *world, p profile.Profile, keys []importKey, both bool) (map[layers.Kind]map[string]any, error) {
	dir := dirOf(w, p)
	out := map[layers.Kind]map[string]any{}
	for _, file := range []struct {
		kind layers.Kind
		path string
	}{
		{layers.Settings, filepath.Join(dir.Path, "settings.json")},
		{layers.Global, dir.GlobalJSON},
	} {
		if !both && !slices.ContainsFunc(keys, func(k importKey) bool { return k.kind == file.kind }) {
			continue
		}
		values, err := readLayer("", "", file.path)
		if err != nil {
			return nil, err
		}
		out[file.kind] = values
	}
	return out, nil
}

// readLayer is what the settings file called name holds: nothing when it is
// not there.
func readLayer(root, home, name string) (map[string]any, error) {
	ls, err := layers.Load(root, home, []string{name})
	if err != nil {
		return nil, err
	}
	if len(ls) == 0 {
		return map[string]any{}, nil
	}
	return ls[0].Values, nil
}

// checkFile is an error when the profile called name has no file to import
// one of the keys into, or when file ("" for none) is not one. With no keys,
// as they are not known yet, it may be a file of either kind.
func (w *world) checkFile(name string, lists config.Lists, keys []importKey, file string) error {
	if len(keys) == 0 && file != "" {
		_, err := w.entryFor(name, slices.Concat(lists.Settings, lists.Global), file)
		return err
	}
	for _, key := range keys {
		if len(listOf(lists, key.kind)) == 0 {
			return noFiles(name, key.kind)
		}
		if _, err := w.entryFor(name, listOf(lists, key.kind), file); err != nil {
			return err
		}
	}
	return nil
}

func noFiles(name string, kind layers.Kind) error {
	return usage.Errorf("profile %s lists no %s files, so there is none to import into", name, kind)
}

// entryFor is the entry of list that file names, as it is written or by
// where it leads; the last one when file is "". The list, which the profile
// called name has, has an entry.
func (w *world) entryFor(name string, list []string, file string) (string, error) {
	if file == "" {
		return list[len(list)-1], nil
	}
	if slices.Contains(list, file) {
		return file, nil
	}
	path, err := w.listedPath(file)
	if err != nil {
		return "", err
	}
	if i, err := w.indexOf(list, path); err != nil {
		return "", err
	} else if i >= 0 {
		return list[i], nil
	}
	return "", usage.Errorf("%s is not one of %s's settings files (they are: %s)", file, name, strings.Join(list, ", "))
}

// importFileFor is the file of the plan that a key of the kind goes into:
// the last that the lists of the profile called name have for the kind, or
// the one that file ("" for none) names. It is added when it is not there.
func (w *world) importFileFor(plan *importPlan, name string, lists config.Lists, kind layers.Kind, file string) (*importFile, error) {
	list := listOf(lists, kind)
	if len(list) == 0 {
		return nil, noFiles(name, kind)
	}
	entry, err := w.entryFor(name, list, file)
	if err != nil {
		return nil, err
	}
	// One file is of one kind, so each kind has one file here.
	if i := slices.IndexFunc(plan.files, func(f *importFile) bool { return f.kind == kind }); i >= 0 {
		return plan.files[i], nil
	}
	path, err := w.listedPath(entry)
	if err != nil {
		return nil, err
	}
	other := layers.Global
	if kind == layers.Global {
		other = layers.Settings
	}
	if i, err := w.indexOf(listOf(lists, other), path); err != nil {
		return nil, err
	} else if i >= 0 {
		return nil, fmt.Errorf("%s is in both the settings files and the global files of profile %s, and one file cannot be both: import does not write there", entry, name)
	}
	if err := w.notAProfiles(entry, path); err != nil {
		return nil, err
	}
	values, err := readLayer(w.cfg.Dir, w.home, entry)
	if err != nil {
		return nil, err
	}
	linked, err := w.throughLink(entry, path)
	if err != nil {
		return nil, err
	}
	f := &importFile{kind: kind, name: entry, path: path, linked: linked, values: values}
	// A file with keys in it keeps all of its text but the keys imported.
	if len(values) > 0 {
		if f.text, err = os.ReadFile(path); err != nil {
			return nil, err
		}
	}
	plan.files = append(plan.files, f)
	return f, nil
}

func listOf(lists config.Lists, kind layers.Kind) []string {
	if kind == layers.Global {
		return lists.Global
	}
	return lists.Settings
}

// listedPath is the one path of a listed file, under whatever name it is
// listed: with every link followed, whether or not anything is there.
func (w *world) listedPath(name string) (string, error) {
	// layers.Path has taken any .. out as text, which is how Load reads the
	// name too, so there is one reading of it.
	plain, err := filepath.Abs(layers.Path(w.cfg.Dir, w.home, name))
	if err != nil {
		return "", err
	}
	path, err := configs.RealPath(plain)
	if err != nil {
		return "", fmt.Errorf("%s cannot be followed: %w", name, err)
	}
	return path, nil
}

// indexOf is the place in list of the entry that is the file at path (a
// listedPath), -1 for none.
func (w *world) indexOf(list []string, path string) (int, error) {
	for i, name := range list {
		if have, err := w.listedPath(name); err != nil {
			return -1, err
		} else if have == path {
			return i, nil
		}
	}
	return -1, nil
}

// profileFiles are the files that Claude Code reads and writes itself in a
// profile's directory.
var profileFiles = []string{"settings.json", "settings.local.json", ".claude.json", ".credentials.json"}

// readings are the places that path, as HOME has it, may mean. With a ..
// after a link in it there are two: claude-profile takes the .. out as text
// (filepath.Join, filepath.Clean) before it asks for anything in the
// directory, and the kernel, which is asked by Claude Code for the path as it
// is written, goes up from where the link leads. One that is not a whole path
// starts at the working directory. They are not yet followed: RealPath does
// that, and nothing else may.
func readings(path string) ([]string, error) {
	if !filepath.IsAbs(path) {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		path = cwd + "/" + path
	}
	if clean := filepath.Clean(path); clean != path {
		return []string{path, clean}, nil
	}
	return []string{path}, nil
}

// below is what follows dir in path, which are both a RealPath, when path is
// in dir at any depth, and not dir itself.
func below(dir, path string) (rest string, ok bool) {
	rest, ok = strings.CutPrefix(path, strings.TrimSuffix(dir, "/")+"/")
	return rest, ok && rest != ""
}

// notAProfiles is an error when the file at path (a listedPath), which a
// list has as name, is anywhere in a profile's directory, or is a .claude.json
// of the home folder's. A list may name one, but only apply writes there, and
// nothing does in ~/.claude. Every ~/.claude-<name> counts, one that is not
// there yet too: a profile made later would own what is in it. So does the
// directory that one of them is a link to, and what a link in the place of
// one of a profile's profileFiles leads to, there or not. The home folder
// counts under each of its readings; an extra_profiles directory has one, as
// the configuration keeps it clean and absolute.
func (w *world) notAProfiles(name, path string) error {
	refused := fmt.Errorf("%s leads to %s, which is a profile's own: import does not write there", name, w.tilde(path))
	// leadsTo is where a path of a profile's leads; ok is false for a loop of
	// links, which leads nowhere.
	leadsTo := func(of string) (string, bool, error) {
		at, err := configs.RealPath(of)
		switch {
		case errors.Is(err, syscall.ELOOP):
			return "", false, nil
		case err != nil:
			return "", false, fmt.Errorf("%s cannot be followed, so there is no telling whether %s is a profile's own: %w", w.tilde(of), name, err)
		}
		return at, true, nil
	}
	homes, err := readings(w.home)
	if err != nil {
		return err
	}
	// The directories of the profiles, as they are written.
	type profileDir struct {
		path    string
		entry   bool  // one that ReadDir found in the home folder as .claude-<name>
		refused error // what is said of a file in it
	}
	var dirs []profileDir
	for _, written := range homes {
		home, err := configs.RealPath(written)
		if err != nil {
			return err
		}
		if rest, ok := below(home, path); ok {
			top, _, inside := strings.Cut(rest, "/")
			if inside && (top == ".claude" || strings.HasPrefix(top, ".claude-")) || !inside && strings.HasPrefix(top, ".claude.json") {
				return refused
			}
		}
		if at, ok, err := leadsTo(filepath.Join(home, ".claude.json")); err != nil || ok && at == path {
			return cmp.Or(err, refused)
		}
		dirs = append(dirs, profileDir{filepath.Join(home, ".claude"), false, refused})
		entries, err := os.ReadDir(home)
		// Only claude-profile's reading of HOME need be there.
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return err
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".claude-") {
				dirs = append(dirs, profileDir{filepath.Join(home, e.Name()), true, refused})
			}
		}
	}
	for _, extra := range slices.Sorted(maps.Keys(w.cfg.ExtraProfiles)) {
		dir := w.cfg.ExtraProfiles[extra]
		// One that the configuration directory is in refuses every file, so
		// the entry is named.
		refused := fmt.Errorf("%s leads to %s, which is a profile's own (extra_profiles has %q as %s): import does not write there", name, w.tilde(path), extra, w.tilde(dir))
		dirs = append(dirs, profileDir{dir, false, refused})
	}
	for _, dir := range dirs {
		// An entry of the home folder that is a file, or a link to one, is no
		// directory, whatever its name: it may be a listed file. A listed
		// ~/.claude-<name> with nothing there is written for the same reason,
		// as its name does not tell it from such a file; that is a known
		// limit. ~/.claude and an extra_profiles directory are never a file's
		// place.
		if info, err := os.Stat(dir.path); dir.entry && err == nil && !info.IsDir() {
			continue
		}
		// The place of the directory is refused with what is in it: a file
		// made there would be in the way of the directory.
		if at, ok, err := leadsTo(dir.path); err != nil {
			return err
		} else if _, in := below(at, path); ok && (in || at == path) {
			return dir.refused
		}
		for _, file := range profileFiles {
			// Not filepath.Join, which would take a .. out of dir as text.
			if at, ok, err := leadsTo(dir.path + "/" + file); err != nil || ok && at == path {
				return cmp.Or(err, dir.refused)
			}
		}
	}
	return nil
}

// write writes what the file now holds: its text with the keys merged in,
// or for a new file its values. fresh is the mode of a new file.
func (f *importFile) write(fresh fs.FileMode) error {
	if f.text != nil {
		return configs.WriteText(f.path, f.text, fresh)
	}
	return configs.WriteSettings(f.path, f.values, fresh)
}

// writeImport writes the file, and makes its directory if need be. When a
// value that goes into it may be a token, a new file is the user's alone to
// read, and one that is there is made so first; but one that a link leads to
// is another place's (a checkout's, say), so its mode stays, and a warning
// says where the value went.
func (w *world) writeImport(d Deps, f *importFile) error {
	// By the name listed: a link to a directory that is not there is an
	// error, and the directory is not made.
	if err := os.MkdirAll(filepath.Dir(layers.Path(w.cfg.Dir, w.home, f.name)), 0o755); err != nil {
		return err
	}
	if !slices.ContainsFunc(f.keys, func(k imported) bool { return layers.Secret(k.kind, k.path) }) {
		return f.write(0o644)
	}
	if info, err := os.Stat(f.path); err == nil && !f.linked && info.Mode().Perm()&0o044 != 0 {
		if err := os.Chmod(f.path, 0o600); err != nil {
			return err
		}
		fmt.Fprintln(d.Stderr, term.Printable(fmt.Sprintf("%s: its mode was %04o and is now 0600, as what is written there may hold a token", f.name, info.Mode().Perm())))
	}
	if err := f.write(0o600); err != nil {
		return err
	}
	if f.linked {
		warn(d, "%s is a link to %s: what was written may hold a token; check it before it is committed", f.name, f.path)
	}
	return nil
}

// throughLink reports whether a link leads to the listed file called name,
// which is at path (a listedPath): it is one itself, or a directory on the way
// to it is. A link on the way to the home folder does not count, as all there
// is in it is reached through that.
func (w *world) throughLink(name, path string) (bool, error) {
	plain, err := filepath.Abs(layers.Path(w.cfg.Dir, w.home, name))
	if err != nil {
		return false, err
	}
	// The home folder as layers.Path has it: with any .. taken out as text.
	clean, err := filepath.Abs(w.home)
	if err != nil {
		return false, err
	}
	if rest, ok := strings.CutPrefix(plain, clean+"/"); ok {
		home, err := configs.RealPath(clean)
		if err != nil {
			return false, err
		}
		plain = filepath.Join(home, rest)
	}
	return path != plain, nil
}

// warnOverridden warns of each value written to the file that e, what the
// profile is managed to have now, does not have as it was imported: a later
// file names the key too. What is merged may hold more than was imported.
func warnOverridden(d Deps, f *importFile, e *configs.Expected) error {
	for _, key := range f.keys {
		now := e.Settings
		if key.kind == layers.Global {
			now = e.Global
		}
		alone, err := key.layer(f.name)
		if err != nil {
			return err
		}
		want, err := layers.Merge(key.kind, []layers.Layer{alone})
		if err != nil {
			return err
		}
		for _, drift := range layers.Diff(want, now.Values) {
			// The file that gives the key, or for one that is gone what it
			// was in.
			at := drift.Path
			for len(at) > 1 && now.Source(at) == "" {
				at = at[:len(at)-1]
			}
			warn(d, "%s: %s, later in the list, gives another value: what was imported has no effect until that is changed",
				importKey{key.kind, drift.Path}, now.Source(at))
		}
	}
	return nil
}
