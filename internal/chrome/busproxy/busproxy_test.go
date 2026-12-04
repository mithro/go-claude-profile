package busproxy

import (
	"slices"
	"strings"
	"testing"
)

func TestProxyArgs(t *testing.T) {
	got := strings.Join(ProxyArgs("unix:path=/run/bus", "/r/bus-x"), " ")
	want := "xdg-dbus-proxy --fd=3 unix:path=/run/bus /r/bus-x --filter --talk=org.freedesktop.secrets " +
		"--call=org.freedesktop.portal.Desktop=org.freedesktop.portal.Settings.*@/org/freedesktop/portal/desktop " +
		"--broadcast=org.freedesktop.portal.Desktop=org.freedesktop.portal.Settings.*@/org/freedesktop/portal/desktop"
	if got != want {
		t.Errorf("%s", got)
	}
	if strings.Contains(got, "FileChooser") || strings.Contains(got, "--talk=org.freedesktop.portal") {
		t.Error("the file chooser is reachable")
	}
}

func TestWithBus(t *testing.T) {
	got := WithBus([]string{"A=1", "DBUS_SESSION_BUS_ADDRESS=unix:path=/real"}, "/r/bus-x")
	if !slices.Equal(got, []string{"A=1", "DBUS_SESSION_BUS_ADDRESS=unix:path=/r/bus-x"}) {
		t.Errorf("%v", got)
	}
}
