package discovery

import (
	"path/filepath"
	"testing"
)

func TestRunningBrowsers(t *testing.T) {
	w := newWorld(t)
	a := filepath.Join(w.r.ConfigHome, "a")
	b := filepath.Join(w.r.ConfigHome, "b")
	w.mkdir(a)
	w.mkdir(b)
	// The browser on a, with a debugging port chosen by Chrome (port 0).
	w.process(100, proc{exe: "/opt/google/chrome/chrome", start: 10,
		cmdline: "/opt/google/chrome/chrome\x00--user-data-dir=" + a + "\x00--remote-debugging-port=0\x00",
		environ: "DISPLAY=:5\x00WAYLAND_DISPLAY=wayland-1\x00"})
	w.write(filepath.Join(a, "DevToolsActivePort"), "41234\n/devtools/browser/x\n")
	// A later `chrome URL` on a only hands its URL over; it does not replace it,
	// though its pid is lower.
	w.process(90, proc{exe: "/opt/google/chrome/chrome", start: 20,
		cmdline: "/opt/google/chrome/chrome\x00--user-data-dir=" + a + "\x00https://example.com/\x00"})
	// Its renderer.
	w.process(101, proc{exe: "/opt/google/chrome/chrome", start: 11,
		cmdline: "/opt/google/chrome/chrome --type=renderer --user-data-dir=" + a})
	// Something that is not a browser.
	w.process(102, proc{exe: "/usr/bin/python3", cmdline: "python3\x00--user-data-dir=" + b + "\x00"})
	// A chromium replaced by an update while running, with a fixed port, on b.
	w.process(200, proc{exe: "/usr/lib/chromium/chromium (deleted)", start: 5,
		cmdline: "/usr/lib/chromium/chromium --user-data-dir=" + b + " --remote-debugging-port=9222 about:blank"})
	// A default Chrome: no --user-data-dir.
	w.process(300, proc{exe: "/opt/google/chrome/chrome", start: 6, cmdline: "/opt/google/chrome/chrome\x00"})
	// Not a process directory.
	w.mkdir(filepath.Join(w.r.ProcRoot, "self"))

	got := RunningBrowsers(w.r)
	if len(got) != 3 {
		t.Fatalf("got %d browsers: %+v", len(got), got)
	}
	ba := got[a]
	if ba.PID != 100 || ba.Exe != "/opt/google/chrome/chrome" || ba.CDPPort == nil || *ba.CDPPort != 41234 ||
		ba.Display == nil || *ba.Display != "DISPLAY=:5 WAYLAND_DISPLAY=wayland-1" {
		t.Errorf("a: %+v", ba)
	}
	bb := got[b]
	if bb.PID != 200 || bb.Exe != "/usr/lib/chromium/chromium" || bb.CDPPort == nil || *bb.CDPPort != 9222 || bb.Display != nil {
		t.Errorf("b: %+v", bb)
	}
	def := got[filepath.Join(w.r.ConfigHome, "google-chrome")]
	if def.PID != 300 || def.CDPPort != nil {
		t.Errorf("default: %+v (all %+v)", def, got)
	}
}

func TestStartTimeAndExited(t *testing.T) {
	w := newWorld(t)
	w.process(5, proc{exe: "/bin/x", start: 1234})
	w.process(6, proc{exe: "/bin/x", state: "Z"})
	w.process(7, proc{exe: "/bin/x", state: "Z"})
	w.mkdir(filepath.Join(w.r.ProcRoot, "7", "task", "7"))
	w.mkdir(filepath.Join(w.r.ProcRoot, "7", "task", "8"))
	p := func(pid string) string { return filepath.Join(w.r.ProcRoot, pid) }
	if got := startTime(w.r, p("5")); got != 1234 {
		t.Errorf("startTime = %d", got)
	}
	tests := []struct {
		pid  string
		want bool
	}{{"5", false}, {"6", true}, {"7", false}, {"12345", true}}
	for _, tc := range tests {
		if got := exited(w.r, p(tc.pid)); got != tc.want {
			t.Errorf("exited(%s) = %v, want %v", tc.pid, got, tc.want)
		}
	}
}
