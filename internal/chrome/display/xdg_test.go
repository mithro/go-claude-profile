package display

import (
	"slices"
	"testing"
)

// The display manager's Xauthority is looked for under XDG_RUNTIME_DIR
// only when that is an absolute path: a relative one is ignored, as when
// it is unset.
func TestXauthoritiesIgnoreARelativeXDGRuntimeDir(t *testing.T) {
	w := newWorld(t)
	base := w.h.xauthorities()
	w.h.Env["XDG_RUNTIME_DIR"] = "/run/user/1"
	if got := w.h.xauthorities(); !slices.Equal(got, append(slices.Clone(base), "/run/user/1/gdm/Xauthority")) {
		t.Errorf("absolute: %q, want %q and gdm's", got, base)
	}
	for _, rel := range []string{"rel", "./rel", "../rel"} {
		w.h.Env["XDG_RUNTIME_DIR"] = rel
		if got := w.h.xauthorities(); !slices.Equal(got, base) {
			t.Errorf("XDG_RUNTIME_DIR=%q: %q, want %q", rel, got, base)
		}
	}
}
