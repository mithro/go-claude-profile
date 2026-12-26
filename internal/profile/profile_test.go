package profile

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/usage"
)

func mkfile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func account(email string) string { return `{"oauthAccount": {"emailAddress": "` + email + `"}}` }

func TestDiscover(t *testing.T) {
	home := t.TempDir()
	// The default profile's account lives in ~/.claude.json, not ~/.claude/.claude.json.
	mkfile(t, filepath.Join(home, ".claude.json"), account("me@example.com"))
	mkfile(t, filepath.Join(home, ".claude", ".claude.json"), account("stale@example.com"))
	mkfile(t, filepath.Join(home, ".claude-work", ".claude.json"), account("work@example.com"))
	mkfile(t, filepath.Join(home, ".claude-fresh", ".credentials.json"), `{}`)
	mkfile(t, filepath.Join(home, ".claude-old", ".claude.json"), account("old@example.com"))
	mkfile(t, filepath.Join(home, ".claude-empty", "unrelated"), "")
	mkfile(t, filepath.Join(home, ".claude-Bad", ".claude.json"), account("x@example.com"))
	mkfile(t, filepath.Join(home, ".claude-tmp", ".claude.json"), account("x@example.com"))
	// profile is reserved as tmp is: claude-profile is the program.
	mkfile(t, filepath.Join(home, ".claude-profile", ".claude.json"), account("x@example.com"))
	mkfile(t, filepath.Join(home, ".claude-profile-x", ".claude.json"), account("x@example.com"))
	mkfile(t, filepath.Join(home, ".claude-profiles", ".credentials.json"), `{}`)
	mkfile(t, filepath.Join(home, ".claude-broken", ".claude.json"), `{not json`)
	mkfile(t, filepath.Join(home, ".claude.json.backup"), "")
	extra := filepath.Join(home, "elsewhere")
	mkfile(t, filepath.Join(extra, ".claude.json"), account("extra@example.com"))
	cfg := &config.File{
		IgnoreProfiles: []string{"old"},
		ExtraProfiles:  map[string]string{"far": extra},
		Profiles:       map[string]config.Profile{"work": {Account: "BOSS@example.com"}},
	}

	got, err := Discover(home, cfg)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		Name, Account string
		Default       bool
		Expected      string
		HasNote       bool
	}
	var rows []row
	for _, p := range got {
		rows = append(rows, row{p.Name, p.Account, p.Default, p.Expected, p.Note != ""})
	}
	want := []row{
		{"default", "me@example.com", true, "", false},
		{"broken", "", false, "", true},
		{"far", "extra@example.com", false, "", false},
		{"fresh", "", false, "", false},
		{"work", "work@example.com", false, "BOSS@example.com", false},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("Discover:\n got %+v\nwant %+v", rows, want)
	}

	work, _ := Find(got, "work")
	if !work.Mismatch() {
		t.Error("work.Mismatch() = false, want true")
	}
	if work.GlobalJSON(home) != filepath.Join(home, ".claude-work", ".claude.json") {
		t.Errorf("work.GlobalJSON = %q", work.GlobalJSON(home))
	}
	def, _ := Find(got, "default")
	if def.Mismatch() {
		t.Error("default.Mismatch() = true")
	}
	if def.GlobalJSON(home) != filepath.Join(home, ".claude.json") {
		t.Errorf("default.GlobalJSON = %q", def.GlobalJSON(home))
	}
	if _, ok := Find(got, "old"); ok {
		t.Error("ignored profile old was found")
	}
}

func TestMismatchIgnoresCase(t *testing.T) {
	p := Profile{Account: "A@Example.com", Expected: "a@example.COM"}
	if p.Mismatch() {
		t.Error("Mismatch() = true for the same address in another case")
	}
	if (Profile{Expected: "a@example.com"}).Mismatch() {
		t.Error("Mismatch() = true for a profile that is not logged in")
	}
}

func TestByDirFollowsSymlinks(t *testing.T) {
	home := t.TempDir()
	real := filepath.Join(home, "dot-claude")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(home, ".claude")); err != nil {
		t.Fatal(err)
	}
	ps := []Profile{{Name: "default", Dir: filepath.Join(home, ".claude"), Default: true}}
	if p, ok := ByDir(ps, real); !ok || p.Name != "default" {
		t.Errorf("ByDir(real) = %+v, %v", p, ok)
	}
	if _, ok := ByDir(ps, filepath.Join(home, "other")); ok {
		t.Error("ByDir(other) found a profile")
	}
}

func TestCreate(t *testing.T) {
	home := t.TempDir()
	dir, err := Create(home, "new")
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if dir != filepath.Join(home, ".claude-new") || fi.Mode().Perm() != 0o700 {
		t.Errorf("Create made %s with mode %v", dir, fi.Mode().Perm())
	}
	for _, name := range []string{"new", "default", "tmp", "profile", "profile-x", "Bad"} {
		if _, err := Create(home, name); !usage.Is(err) {
			t.Errorf("Create(%q) err = %v, want a usage error", name, err)
		}
	}
}

// The default profile (~/.claude) is reserved for Claude Desktop; a profile
// elsewhere is not. (TestInDesktop has the other names for its directory.)
func TestReserved(t *testing.T) {
	home := t.TempDir()
	mkfile(t, filepath.Join(home, ".claude.json"), account("me@example.com"))
	mkfile(t, filepath.Join(home, ".claude", "settings.json"), `{}`)
	mkfile(t, filepath.Join(home, ".claude-work", ".claude.json"), account("me@example.com"))
	mkfile(t, filepath.Join(home, ".claude-fresh", ".credentials.json"), `{}`)
	extra := filepath.Join(home, "elsewhere")
	mkfile(t, filepath.Join(extra, ".claude.json"), account("extra@example.com"))
	got, err := Discover(home, &config.File{ExtraProfiles: map[string]string{"far": extra}})
	if err != nil {
		t.Fatal(err)
	}
	reserved := map[string]bool{}
	for _, p := range got {
		reserved[p.Name] = p.Reserved()
	}
	if want := map[string]bool{"default": true, "far": false, "fresh": false, "work": false}; !reflect.DeepEqual(reserved, want) {
		t.Errorf("Reserved: got %v, want %v", reserved, want)
	}
	if (Profile{}).Reserved() || (Profile{Name: "default"}).Reserved() || !(Profile{Name: "x", Default: true}).Reserved() {
		t.Error("Reserved does not follow Default")
	}
	if ReservedNote != "reserved for Claude Desktop" {
		t.Errorf("ReservedNote = %q", ReservedNote)
	}
}

func TestInDesktop(t *testing.T) {
	home := t.TempDir()
	mkfile(t, filepath.Join(home, ".claude", "sub", "x"), "")
	mkfile(t, filepath.Join(home, ".claude-work", "x"), "")
	mkfile(t, filepath.Join(home, ".claudex", "x"), "")
	link := func(target, name string) string {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(home, name)); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(home, name)
	}
	cases := []struct {
		path           string
		in, insideOnly bool // InDesktop, InsideDesktop
	}{
		{filepath.Join(home, ".claude"), true, true},
		{filepath.Join(home, ".claude") + "/", true, true},
		{filepath.Join(home, ".claude", "sub"), true, true},
		{filepath.Join(home, ".claude", "not", "there", "yet"), true, true},
		{filepath.Join(home, ".claude-work", "..", ".claude"), true, true},
		{link(filepath.Join(home, ".claude"), "alias"), true, true},
		{link(filepath.Join(home, ".claude", "sub"), "into"), true, true},
		{home, true, false},
		{link(home, "homelink"), true, false},
		{filepath.Join(home, ".claude-work"), false, false},
		{filepath.Join(home, ".claudex"), false, false},
		{filepath.Join(home, "not-there"), false, false},
		{filepath.Dir(home), false, false},
		{"/", false, false},
	}
	for _, c := range cases {
		if got := InDesktop(home, c.path); got != c.in {
			t.Errorf("InDesktop(%s) = %v, want %v", c.path, got, c.in)
		}
		if got := InsideDesktop(home, c.path); got != c.insideOnly {
			t.Errorf("InsideDesktop(%s) = %v, want %v", c.path, got, c.insideOnly)
		}
	}
}

// A relative path starts at the working directory, so one that lands on
// Claude Desktop's files from there is as reserved as the whole path.
func TestInDesktopOfARelativePath(t *testing.T) {
	home := t.TempDir()
	mkfile(t, filepath.Join(home, ".claude", "sub", "x"), "")
	mkfile(t, filepath.Join(home, "far", "x"), "")
	for _, c := range []struct {
		cwd, path string
		in        bool
	}{
		{home, "", true},
		{home, ".", true},
		{home, ".claude", true},
		{home, ".claude/not/yet", true},
		{home, "far", false},
		{filepath.Join(home, "far"), "..", true},
		{filepath.Join(home, "far"), "../.claude/sub", true},
		{filepath.Join(home, "far"), ".", false},
		{filepath.Join(home, ".claude"), "sub", true},
	} {
		t.Chdir(c.cwd)
		if got := InDesktop(home, c.path); got != c.in {
			t.Errorf("in %s: InDesktop(%q) = %v, want %v", c.cwd, c.path, got, c.in)
		}
		ps, err := Discover(home, &config.File{ExtraProfiles: map[string]string{"px": c.path}})
		if err != nil {
			t.Fatal(err)
		}
		if p, ok := Find(ps, "px"); !ok || p.Reserved() != c.in {
			t.Errorf("in %s: the profile in %q: Reserved() = %v, want %v", c.cwd, c.path, p.Reserved(), c.in)
		}
	}
}

// TestDiscoverNamedAfterAccount: a directory named with its account's
// address is a profile, and so is one with a dot in its name (issue #90),
// a copy such as ~/.claude-work.bak included; what merely looks like one
// is not. A directory
// is a profile under the rule that validates a name (config.ValidProfileName):
// each one found here can be made by Create, and each one passed over cannot.
func TestDiscoverNamedAfterAccount(t *testing.T) {
	home := t.TempDir()
	logged := account("me@example.com")
	// In the order Discover gives them.
	found := []string{
		"example.com",
		"first.last@example.com",
		"me@example.com",
		// A copy of such a profile is one too, as ~/.claude-work-bak is.
		"me@example.com.bak",
		// A dot needs no @ (issue #90): the owner accepts that a copy of a
		// profile's directory is a profile under its own name.
		"old.2025",
		"platform.wafer.space",
		"work",
		"work-bak",
		"work.2025-10-11",
		"work.bak",
	}
	passed := []string{
		"me@example.com.", "me@example.com~", "me@example.com@host", "me@example..com", // not an address
		"Me@example.com", "@example.com", ".me@example.com", ".hidden", "me@",
		"work.", "work..bak", "work.@example.com", "work~", // a dot first, last or beside another
	}
	for _, n := range append(slices.Clone(found), passed...) {
		mkfile(t, filepath.Join(home, ".claude-"+n, ".claude.json"), logged)
	}
	// Not directories, and a directory that holds no login.
	mkfile(t, filepath.Join(home, ".claude-x@example.com.json"), logged)
	mkfile(t, filepath.Join(home, ".claude-y@example.com.lock"), "")
	mkfile(t, filepath.Join(home, ".claude-empty@example.com", "unrelated"), "")
	mkfile(t, filepath.Join(home, ".claude.json.backup"), logged)

	got, err := Discover(home, &config.File{})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range got {
		names = append(names, p.Name)
		if p.Dir != filepath.Join(home, ".claude-"+p.Name) || p.Account != "me@example.com" {
			t.Errorf("%s: dir %q, account %q", p.Name, p.Dir, p.Account)
		}
	}
	if !slices.Equal(names, found) {
		t.Fatalf("Discover = %q, want %q", names, found)
	}
	for _, n := range found {
		if err := config.ValidProfileName(n); err != nil {
			t.Errorf("found %q, which is not a name: %v", n, err)
		}
	}
	for _, n := range passed {
		if err := config.ValidProfileName(n); err == nil {
			t.Errorf("passed over %q, which is a name", n)
		}
		if _, err := Create(t.TempDir(), n); err == nil {
			t.Errorf("Create(%q) made a profile discovery passes over", n)
		}
	}

	hidden, err := Discover(home, &config.File{IgnoreProfiles: []string{"me@example.com.bak"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := Find(hidden, "me@example.com.bak"); ok {
		t.Error("ignore_profiles did not hide me@example.com.bak")
	}
}

func TestCreateNamedAfterAccount(t *testing.T) {
	home := t.TempDir()
	dir, err := Create(home, "me@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if dir != filepath.Join(home, ".claude-me@example.com") {
		t.Errorf("dir = %q", dir)
	}
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("stat %s: %v, %v", dir, fi, err)
	}
	for _, bad := range []string{"..", ".", "me@example.com/..", "work.", "a..b", "me@example.com."} {
		if _, err := Create(home, bad); err == nil {
			t.Errorf("Create(%q) = nil", bad)
		}
	}
	if left := dirEntries(t, home); !slices.Equal(left, []string{".claude-me@example.com"}) {
		t.Errorf("home holds %q", left)
	}
}

func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// An address and its dashed spelling are one profile: Find takes either,
// and the name is the one on disk. Both on disk are twins: each says the
// other's directory.
func TestTwoSpellings(t *testing.T) {
	home := t.TempDir()
	mkfile(t, filepath.Join(home, ".claude-me-example-org", ".claude.json"), account("me@example.org"))
	mkfile(t, filepath.Join(home, ".claude-work@example.com", ".claude.json"), account("work@example.com"))
	cfg := &config.File{Profiles: map[string]config.Profile{"me@example.org": {Account: "me@example.org"}}}
	ps, err := Discover(home, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"me@example.org": "me-example-org", "me-example-org": "me-example-org",
		"work-example-com": "work@example.com", "work@example.com": "work@example.com"} {
		p, ok := Find(ps, name)
		if !ok || p.Name != want {
			t.Errorf("Find(%q) = %q, %v; want %s", name, p.Name, ok, want)
		}
	}
	if p, _ := Find(ps, "me-example-org"); p.Expected != "me@example.org" || p.Twin != "" {
		t.Errorf("profiles.me@example.org is not the dashed one's: %+v", p)
	}
	if _, ok := Find(ps, "me-example.org"); ok {
		t.Error("a half-dashed name found a profile")
	}
	// ignore_profiles in either spelling.
	ps, _ = Discover(home, &config.File{IgnoreProfiles: []string{"me@example.org"}})
	if _, ok := Find(ps, "me-example-org"); ok {
		t.Error("ignore_profiles in the other spelling did not ignore it")
	}

	// Both on disk: both are listed, each a twin of the other.
	mkfile(t, filepath.Join(home, ".claude-me@example.org", ".claude.json"), account("me@example.org"))
	ps, err = Discover(home, &config.File{})
	if err != nil {
		t.Fatal(err)
	}
	a, okA := Find(ps, "me@example.org")
	b, okB := Find(ps, "me-example-org")
	if !okA || !okB || a.Name != "me@example.org" || b.Name != "me-example-org" ||
		a.Twin != filepath.Join(home, ".claude-me-example-org") || b.Twin != filepath.Join(home, ".claude-me@example.org") {
		t.Errorf("twins: %+v %+v", a, b)
	}
	if w, _ := Find(ps, "work@example.com"); w.Twin != "" {
		t.Errorf("work is a twin: %+v", w)
	}

	// A dashed name that is two addresses' finds neither.
	mkfile(t, filepath.Join(home, ".claude-a@b.c", ".claude.json"), account("a@b.c"))
	mkfile(t, filepath.Join(home, ".claude-a.b@c", ".claude.json"), account("a.b@c"))
	ps, _ = Discover(home, &config.File{})
	if p, ok := Find(ps, "a-b-c"); ok {
		t.Errorf("Find(a-b-c) = %+v", p)
	}
	if got := Matches(ps, "a-b-c"); len(got) != 2 {
		t.Errorf("Matches(a-b-c) = %+v", got)
	}
	for _, n := range []string{"a@b.c", "a.b@c"} {
		if p, ok := Find(ps, n); !ok || p.Twin != "" {
			t.Errorf("Find(%q) = %+v, %v", n, p, ok)
		}
	}
}

// A new profile is refused when its other spelling is on disk.
func TestCreateRefusesTheOtherSpelling(t *testing.T) {
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, ".claude-me-example-org"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(home, "me@example.org"); err == nil || !strings.Contains(err.Error(), ".claude-me-example-org") {
		t.Errorf("Create: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude-me@example.org")); err == nil {
		t.Error("made all the same")
	}
}

// One rule for an account's own profile, which the picker and the monitor
// share: named as its account in either spelling, logged in to it, not
// Claude Desktop's, not on disk twice, the account a name a profile may
// have and not ignored.
func TestIsOwn(t *testing.T) {
	none := func(string) bool { return false }
	for _, c := range []struct {
		p       Profile
		ignored func(string) bool
		want    bool
	}{
		{Profile{Name: "me@example.org", Account: "me@example.org"}, none, true},
		{Profile{Name: "me-example-org", Account: "me@example.org"}, none, true},
		{Profile{Name: "me-example.org", Account: "me@example.org"}, none, false},
		{Profile{Name: "work", Account: "me@example.org"}, none, false},
		{Profile{Name: "me@example.org", Account: "other@example.org"}, none, false},
		{Profile{Name: "me@example.org"}, none, false},
		{Profile{Name: "me-example-org", Account: "me@example.org", Twin: "/h/.claude-me@example.org"}, none, false},
		{Profile{Name: "me@example.org", Account: "me@example.org", Desktop: true}, none, false},
		{Profile{Name: "me@example.org", Account: "Me@example.org"}, none, false},
		{Profile{Name: "me@example.org", Account: "me@example.org"}, func(n string) bool { return config.SameName(n, "me-example-org") }, false},
		{Profile{Name: "me@example.org", Account: "me@example.org"}, nil, true},
	} {
		if got := c.p.IsOwn(c.ignored); got != c.want {
			t.Errorf("%+v: IsOwn = %v", c.p, got)
		}
	}
}

func TestReadAccountIDs(t *testing.T) {
	for _, tc := range []struct{ body, account, organization, kind string }{
		{`{"oauthAccount": {"emailAddress": "me@example.com", "accountUuid": "a", "organizationUuid": "o", "organizationType": "claude_team"}}`, "a", "o", "claude_team"},
		{`{"oauthAccount": {"accountUuid": "a"}}`, "a", "", ""},
		{account("me@example.com"), "", "", ""},
		{`{"oauthAccount": null}`, "", "", ""},
		{`{}`, "", "", ""},
		{`not JSON`, "", "", ""},
	} {
		path := filepath.Join(t.TempDir(), ".claude.json")
		if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}
		if a, o, k := ReadAccountIDs(path); a != tc.account || o != tc.organization || k != tc.kind {
			t.Errorf("%s: %q, %q, %q", tc.body, a, o, k)
		}
	}
	if a, o, k := ReadAccountIDs(filepath.Join(t.TempDir(), "none")); a != "" || o != "" || k != "" {
		t.Errorf("a missing file: %q, %q, %q", a, o, k)
	}
}

func TestLoginLapsed(t *testing.T) {
	empty := `{"claudeAiOauth": {"accessToken": "", "refreshToken": "", "expiresAt": 0}}`
	good := `{"claudeAiOauth": {"accessToken": "sk-ant-oat01-abc", "refreshToken": "sk-ant-ort01-def", "expiresAt": 1900000000000}}`
	noOauth := `{"someOtherKey": true}`
	cases := []struct {
		name string
		file string // "" means no .credentials.json at all
		want bool
	}{
		{"no file", "", false},
		{"empty tokens", empty, true},
		{"a working login", good, false},
		{"no claudeAiOauth entry", noOauth, false},
		{"not JSON", "not json", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if c.file != "" {
				mkfile(t, filepath.Join(dir, ".credentials.json"), c.file)
			}
			if got := LoginLapsed(dir); got != c.want {
				t.Fatalf("LoginLapsed() = %v, want %v", got, c.want)
			}
		})
	}
}
