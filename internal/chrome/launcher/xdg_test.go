package launcher

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Without DBUS_SESSION_BUS_ADDRESS the session bus is $XDG_RUNTIME_DIR/bus,
// when XDG_RUNTIME_DIR is an absolute path. A relative one is ignored: it
// is refused as an unset one is, even with a bus file below the current
// directory.
func TestSessionBusIgnoresARelativeXDGRuntimeDir(t *testing.T) {
	w := newWorld(t)
	delete(w.l.Env, "DBUS_SESSION_BUS_ADDRESS")
	delete(w.l.Env, "XDG_RUNTIME_DIR")
	_, unset := w.l.sessionBus()
	var r *Refused
	if !errors.As(unset, &r) || !strings.Contains(unset.Error(), "there is no session bus") {
		t.Fatalf("unset: %v", unset)
	}

	from := filepath.Join(w.root, "from")
	if err := os.MkdirAll(filepath.Join(from, "relrun"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(from, "relrun", "bus"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.l.Env["XDG_RUNTIME_DIR"] = filepath.Join(from, "relrun")
	if got, err := w.l.sessionBus(); err != nil || got != "unix:path="+filepath.Join(from, "relrun", "bus") {
		t.Errorf("absolute: %q, %v", got, err)
	}

	t.Chdir(from)
	w.l.Env["XDG_RUNTIME_DIR"] = "relrun"
	got, err := w.l.sessionBus()
	if got != "" || err == nil || err.Error() != unset.Error() {
		t.Errorf("relative: %q, %v; want the refusal of an unset one: %v", got, err, unset)
	}
}
