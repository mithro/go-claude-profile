package cli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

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
	name   string // as the list has it
	path   string // with every link followed
	values map[string]any
	keys   []imported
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
	failed := false
	var files []*importFile
	var parts []string // what is said of the keys that are part of a value
	for _, key := range keys {
		v, ok := layers.Get(have[key.kind], key.path)
		if unit := layers.Unit(key.kind, key.path); ok && len(unit) < len(key.path) {
			whole := importKey{key.kind, unit}
			parts = append(parts, fmt.Sprintf("%s is part of %s, which is one value: all of %s was imported", key, whole, whole))
			key = whole
			v, _ = layers.Get(have[key.kind], key.path)
		}
		switch {
		case !ok:
			fail(d, fmt.Errorf("%s has no %s", from.Name, key))
			failed = true
			continue
		case v == nil && *drift:
			notes = append(notes, fmt.Sprintf("%s is null in the profile, and null in a settings file says that it must be absent", key))
			continue
		case v == nil:
			fail(d, fmt.Errorf("%s is null in profile %s, and null in a settings file says that it must be absent", key, from.Name))
			failed = true
			continue
		}
		f, err := w.importFileFor(&files, to.Name, e.Lists, key.kind, *file)
		if err != nil {
			return fail(d, err)
		}
		if err := setOverNull(f.values, key.path, v); err != nil {
			return fail(d, fmt.Errorf("%s: %w", f.name, err))
		}
		if !slices.ContainsFunc(f.keys, func(k imported) bool { return k.String() == key.String() }) {
			f.keys = append(f.keys, imported{key, v})
		}
	}
	if failed {
		return exitFail
	}
	for _, f := range files {
		if err := w.checkImport(f, e.Lists); err != nil {
			return fail(d, err)
		}
	}
	for _, f := range files {
		if err := w.writeImport(d, f); err != nil {
			return fail(d, fmt.Errorf("%s: %w", f.name, err))
		}
		for _, key := range f.keys {
			fmt.Fprintln(d.Stdout, term.Printable(f.name+": "+key.String()))
		}
	}
	for _, part := range parts {
		fmt.Fprintln(d.Stderr, term.Printable(part))
	}
	for _, note := range notes {
		fmt.Fprintln(d.Stdout, term.Printable("not imported: "+note))
	}
	if *drift && len(files) == 0 && len(notes) == 0 {
		fmt.Fprintf(d.Stdout, "profile %s: nothing to import\n", from.Name)
	}
	if e, err = w.resolveFor(to.Name, ""); err != nil {
		return fail(d, err)
	}
	for _, f := range files {
		if err := warnOverridden(d, f, e); err != nil {
			return fail(d, err)
		}
	}
	return exitOK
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
	for kind, path := range map[layers.Kind]string{
		layers.Settings: filepath.Join(dir.Path, "settings.json"),
		layers.Global:   dir.GlobalJSON,
	} {
		if !both && !slices.ContainsFunc(keys, func(k importKey) bool { return k.kind == kind }) {
			continue
		}
		values, err := readLayer("", "", path)
		if err != nil {
			return nil, err
		}
		out[kind] = values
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

// importFileFor is the file that a key of the kind goes into: the last that
// the lists of the profile called name have for the kind, or the one that
// file ("" for none) names. It is added to files when it is not among them:
// keys of both kinds may go into one file.
func (w *world) importFileFor(files *[]*importFile, name string, lists config.Lists, kind layers.Kind, file string) (*importFile, error) {
	list := listOf(lists, kind)
	if len(list) == 0 {
		return nil, usage.Errorf("profile %s lists no %s files, so there is none to import into", name, kind)
	}
	entry := list[len(list)-1]
	if file != "" {
		i := slices.Index(list, file)
		if i < 0 {
			i = slices.IndexFunc(list, func(s string) bool { return w.layerPath(s) == w.layerPath(file) })
		}
		if i < 0 {
			return nil, usage.Errorf("%s is not one of %s's settings files (they are: %s)", file, name, strings.Join(list, ", "))
		}
		entry = list[i]
	}
	path := followed(w.layerPath(entry))
	for _, f := range *files {
		if f.path == path {
			return f, nil
		}
	}
	if err := w.notAProfiles(entry, path); err != nil {
		return nil, err
	}
	values, err := readLayer(w.cfg.Dir, w.home, entry)
	if err != nil {
		return nil, err
	}
	f := &importFile{name: entry, path: path, values: values}
	*files = append(*files, f)
	return f, nil
}

func listOf(lists config.Lists, kind layers.Kind) []string {
	if kind == layers.Global {
		return lists.Global
	}
	return lists.Settings
}

// layerPath is the clean absolute path of a listed file.
func (w *world) layerPath(name string) string {
	return filepath.Clean(layers.Path(w.cfg.Dir, w.home, name))
}

// followed is path with every link in it followed, or path when nothing is
// there.
func followed(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

// notAProfiles is an error when the file at path, which a list has as name,
// is one that Claude Code reads in a profile. A list may name it, but only
// apply writes there, and nothing does in ~/.claude.
func (w *world) notAProfiles(name, path string) error {
	refused := func(whose string) error {
		return fmt.Errorf("%s leads to %s, which is profile %s's own file: import does not write there", name, w.tilde(path), whose)
	}
	if profile.InsideDesktop(w.home, path) || path == followed(filepath.Join(w.home, ".claude.json")) {
		return refused("default")
	}
	for _, p := range w.profiles {
		dir := dirOf(w, p)
		if path == followed(filepath.Join(dir.Path, "settings.json")) || path == followed(dir.GlobalJSON) {
			return refused(p.Name)
		}
	}
	return nil
}

// setOverNull is layers.Set, but for a null on the way: it says that what is
// there must be absent, and a key imported under it overrides that.
func setOverNull(values map[string]any, path []string, v any) error {
	for i := 1; i < len(path); i++ {
		if have, ok := layers.Get(values, path[:i]); ok && have == nil {
			if err := layers.Set(values, path[:i], map[string]any{}); err != nil {
				return err
			}
		}
	}
	return layers.Set(values, path, v)
}

// checkImport is an error when the file, once written, could not be merged
// into what the profile with the lists is managed to have. The other files
// were merged already, and whether a file can be depends on it alone.
func (w *world) checkImport(f *importFile, lists config.Lists) error {
	for _, kind := range []layers.Kind{layers.Settings, layers.Global} {
		for _, name := range listOf(lists, kind) {
			if followed(w.layerPath(name)) != f.path {
				continue
			}
			if _, err := layers.Merge(kind, []layers.Layer{{Name: name, Path: f.path, Values: f.values}}); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeImport writes the file, and makes its directory if need be. When a
// value that goes into it may be a token, a new file is the user's alone to
// read, and one that is there is made so first; but one that a link leads to
// is another place's (a checkout's, say), so its mode stays, and a warning
// says where the value went.
func (w *world) writeImport(d Deps, f *importFile) error {
	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
		return err
	}
	if !slices.ContainsFunc(f.keys, func(k imported) bool { return layers.Secret(k.kind, k.path) }) {
		return configs.WriteSettings(f.path, f.values, 0o644)
	}
	target, linked := w.throughLink(f)
	tightened := ""
	if info, err := os.Stat(f.path); err == nil && !linked && info.Mode().Perm()&0o044 != 0 {
		if err := os.Chmod(f.path, 0o600); err != nil {
			return err
		}
		tightened = fmt.Sprintf("%s: its mode was %04o and is now 0600, as what was written may hold a token", f.name, info.Mode().Perm())
	}
	if err := configs.WriteSettings(f.path, f.values, 0o600); err != nil {
		return err
	}
	if tightened != "" {
		fmt.Fprintln(d.Stderr, term.Printable(tightened))
	}
	if linked {
		warn(d, "%s is a link to %s: what was written may hold a token; check it before it is committed", f.name, target)
	}
	return nil
}

// throughLink is where the file really is, and whether a link leads there:
// the file itself, or a directory on the way to it. A link on the way to the
// home folder is not one, as all there is in it is reached through that. The
// file's directory must be there.
func (w *world) throughLink(f *importFile) (target string, linked bool) {
	target = filepath.Join(followed(filepath.Dir(f.path)), filepath.Base(f.path))
	plain := w.layerPath(f.name)
	if rest, ok := strings.CutPrefix(plain, w.home+"/"); ok {
		plain = filepath.Join(followed(w.home), rest)
	}
	return target, target != plain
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
		alone := map[string]any{}
		if err := layers.Set(alone, key.path, key.value); err != nil {
			return err
		}
		want, err := layers.Merge(key.kind, []layers.Layer{{Name: f.name, Values: alone}})
		if err != nil {
			return err
		}
		for _, drift := range layers.Diff(want, now.Values) {
			// A null in what was imported, which is still one.
			if have, ok := layers.Get(now.Values, drift.Path); ok && have == nil && drift.What == layers.Present {
				continue
			}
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
