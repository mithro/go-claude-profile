package slice

import (
	"maps"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/managed"
	"github.com/mithro/go-claude-profile/internal/profile"
)

func TestUnitName(t *testing.T) {
	for in, want := range map[string]string{
		"default":   "claude-default.slice",
		"west-corp": `claude-west\x2dcorp.slice`,
		"fo2":       "claude-fo2.slice",
	} {
		if got := UnitName(in); got != want {
			t.Errorf("UnitName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRender(t *testing.T) {
	got := Render("Claude Code profile work", config.Limits{"MemoryMax": "24G", "CPUQuota": "400%"})
	want := managed.Marker + "\n[Unit]\nDescription=Claude Code profile work\n\n[Slice]\nCPUQuota=400%\nMemoryMax=24G\n"
	if got != want {
		t.Errorf("Render:\n%s\nwant:\n%s", got, want)
	}
}

func TestDesired(t *testing.T) {
	ps := []profile.Profile{{Name: "default"}, {Name: "west-corp"}}
	cfg := &config.File{Profiles: map[string]config.Profile{"west-corp": {SliceLimits: config.Limits{"MemoryMax": "24G"}}}}
	got := Desired(ps, cfg)
	keys := slices.Sorted(maps.Keys(got))
	if want := []string{"claude-default.slice", `claude-west\x2dcorp.slice`, "claude.slice"}; !reflect.DeepEqual(keys, want) {
		t.Errorf("Desired keys = %q, want %q", keys, want)
	}
	if got[`claude-west\x2dcorp.slice`] != Render("Claude Code profile west-corp", config.Limits{"MemoryMax": "24G"}) {
		t.Errorf("west-corp unit = %q", got[`claude-west\x2dcorp.slice`])
	}
}

func TestInSlice(t *testing.T) {
	in := "0::/user.slice/user-1000.slice/user@1000.service/claude.slice/claude-west\\x2dcorp.slice/run-p1-i2.scope\n"
	if !InSlice(in, "west-corp") {
		t.Error("InSlice(scope in west-corp) = false")
	}
	if InSlice(in, "west") || InSlice(in, "default") {
		t.Error("InSlice matched another profile")
	}
	if InSlice("0::/user.slice/user-1000.slice/user@1000.service/app.slice/x.scope\n", "default") {
		t.Error("InSlice matched app.slice")
	}
	if !InSlice("0::/user.slice/user-1000.slice/user@1000.service/claude.slice/claude-default.slice\n", "default") {
		t.Error("InSlice(the slice itself) = false")
	}
}

func TestUnitDir(t *testing.T) {
	if got := UnitDir(map[string]string{}, "/h"); got != "/h/.config/systemd/user" {
		t.Errorf("UnitDir = %q", got)
	}
	if got := UnitDir(map[string]string{"XDG_CONFIG_HOME": "/x"}, "/h"); got != "/x/systemd/user" {
		t.Errorf("UnitDir(XDG) = %q", got)
	}
	// A relative one is ignored: the units are written after the launcher
	// has changed to the session's directory.
	for _, rel := range []string{"rel", "./rel", "../rel"} {
		if got := UnitDir(map[string]string{"XDG_CONFIG_HOME": rel}, "/h"); got != "/h/.config/systemd/user" {
			t.Errorf("UnitDir(XDG_CONFIG_HOME=%q) = %q", rel, got)
		}
	}
}

// escaped is what the real `systemd-escape -- NAME` printed (systemd 259)
// for names a profile may have.
var escaped = map[string]string{
	"work":                        "work",
	"my-work":                     `my\x2dwork`,
	"me@example.com":              `me\x40example.com`,
	"first.last@example.com":      `first.last\x40example.com`,
	"my-name@my-host.example.com": `my\x2dname\x40my\x2dhost.example.com`,
	"old-20251011-170244":         `old\x2d20251011\x2d170244`,
	"a--b":                        `a\x2d\x2db`,
	"work-":                       `work\x2d`,
	"9lives":                      "9lives",
	// A dot without an @ (issue #90): kept, as in an address.
	"platform.wafer.space": "platform.wafer.space",
	"a.sb":                 "a.sb",
	"work.bak-2":           `work.bak\x2d2`,
}

func TestEscapeIsSystemdEscape(t *testing.T) {
	for in, want := range escaped {
		if got := Escape(in); got != want {
			t.Errorf("Escape(%q) = %q, want %q", in, got, want)
		}
		if err := config.ValidProfileName(in); err != nil {
			t.Errorf("%q is not a profile's name: %v", in, err)
		}
	}
}

// TestEscapeAgainstSystemdEscape asks the systemd-escape installed here,
// where there is one.
func TestEscapeAgainstSystemdEscape(t *testing.T) {
	prog, err := exec.LookPath("systemd-escape")
	if err != nil {
		t.Skip("no systemd-escape")
	}
	for in := range escaped {
		out, err := exec.Command(prog, "--", in).Output()
		if err != nil {
			t.Fatalf("systemd-escape -- %s: %v", in, err)
		}
		if want := strings.TrimSuffix(string(out), "\n"); Escape(in) != want {
			t.Errorf("Escape(%q) = %q, systemd-escape says %q", in, Escape(in), want)
		}
	}
}

// TestUnitNameOfAnAddress: the @ of a profile named after its account is
// escaped (a raw @ would make the unit a template's instance) and its dots
// are not, and the name is the one the kernel shows in a cgroup path.
func TestUnitNameOfAnAddress(t *testing.T) {
	for in, want := range map[string]string{
		"work":           "claude-work.slice",
		"my-work":        `claude-my\x2dwork.slice`,
		"me@example.com": `claude-me\x40example.com.slice`,
		// A dotted name (issue #90): its dots are kept too.
		"platform.wafer.space": "claude-platform.wafer.space.slice",
	} {
		if got := UnitName(in); got != want {
			t.Errorf("UnitName(%q) = %q, want %q", in, got, want)
		}
	}
	in := "0::/user.slice/user-1000.slice/user@1000.service/claude.slice/claude-me\\x40example.com.slice/run-p1-i2.scope\n"
	if !InSlice(in, "me@example.com") {
		t.Error("InSlice(scope in me@example.com) = false")
	}
	for _, other := range []string{"me", "example", "me@example", "me@example.com.au", "x@example.com", "default"} {
		if InSlice(in, other) {
			t.Errorf("InSlice matched %s", other)
		}
	}
	if InSlice("0::/user.slice/user-1000.slice/user@1000.service/claude.slice/claude-me.slice/run-p1-i2.scope\n", "me@example.com") {
		t.Error("a scope of profile me is taken for one of me@example.com")
	}
}

// TestUnitNameFits: the longest names a profile may have give a unit name
// systemd takes (255 bytes at most), and one byte more is not a name.
func TestUnitNameFits(t *testing.T) {
	for _, name := range []string{
		strings.Repeat("a", 242),
		strings.Repeat("a", 238) + "-",
		"a@" + strings.Repeat("a", 237),
		// A dot costs one byte, as a letter does.
		strings.Repeat("a.", 120) + "aa",
	} {
		if err := config.ValidProfileName(name); err != nil {
			t.Errorf("%d bytes: %v", len(name), err)
		}
		if n := len(UnitName(name)); n != 255 {
			t.Errorf("len(UnitName) = %d for a name of %d bytes, want 255", n, len(name))
		}
		if err := config.ValidProfileName(name + "a"); err == nil {
			t.Errorf("a name whose unit name is %d bytes is valid", len(UnitName(name+"a")))
		}
	}
}
