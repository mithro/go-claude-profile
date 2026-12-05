package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mithro/go-claude-profile/internal/chromeproc"
)

// StateFile is the name of a state file, in a user-data-dir or the display
// directory.
const StateFile = "nested-chrome.json"

// Keys of the processes a state records.
const (
	KeyChrome     = "chrome"
	KeyXephyr     = "xephyr"
	KeyClipbridge = "clipbridge"
	// KeyVNC is claude-chrome's own VNC server, KeyWM its window manager.
	KeyVNC = "vnc"
	KeyWM  = "wm"
)

// ModeVNC is State.Mode for claude-chrome's own VNC display; "" is a
// Xephyr nested in a desktop.
const ModeVNC = "vnc"

// processMark is text that must be in the command line of each process a
// state file names.
var processMark = map[string]string{KeyXephyr: "Xephyr", KeyClipbridge: "clipbridge", KeyChrome: "chrome",
	KeyVNC: "Xtigervnc", KeyWM: "openbox"}

// Seen is one browser that list_connected_browsers showed: its deviceId and
// connectedAt. It is a two-element JSON array, as the Python wrote it.
type Seen struct {
	ID string
	At float64
}

// MarshalJSON writes [id, at].
func (s Seen) MarshalJSON() ([]byte, error) { return json.Marshal([]any{s.ID, s.At}) }

// UnmarshalJSON reads [id, at].
func (s *Seen) UnmarshalJSON(b []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil || len(raw) != 2 {
		return fmt.Errorf("not [deviceId, connectedAt]: %s", b)
	}
	if err := json.Unmarshal(raw[0], &s.ID); err != nil {
		return err
	}
	return json.Unmarshal(raw[1], &s.At)
}

// State is what start recorded about a running Chrome (in its user-data-dir)
// or the nested display (in DisplayDir).
type State struct {
	Account string `json:"account,omitempty"`
	// Display is the nested display's number.
	Display int `json:"display"`
	// Host is the display Xephyr shows its window on, and HostXAuth the
	// Xauthority it answered with ("" none).
	Host      string `json:"host,omitempty"`
	HostXAuth string `json:"host_xauthority,omitempty"`
	// Port, WSPath and CDP are the Python's remote debugging, never used.
	Port   *int    `json:"port"`
	WSPath *string `json:"ws_path"`
	CDP    bool    `json:"cdp"`
	BootID string  `json:"boot_id"`
	// Starts are the start times of the processes, by key.
	Starts     map[string]uint64 `json:"starts"`
	Chrome     int               `json:"chrome,omitempty"`
	Xephyr     int               `json:"xephyr,omitempty"`
	Clipbridge int               `json:"clipbridge,omitempty"`
	// Mode is the nested display's kind: "" Xephyr, ModeVNC its own VNC
	// server (VNC, with the window manager WM), whose viewers connect to
	// the Unix socket RFBSocket (through ssh -L).
	Mode      string `json:"mode,omitempty"`
	VNC       int    `json:"vnc,omitempty"`
	WM        int    `json:"wm,omitempty"`
	RFBSocket string `json:"rfb_socket,omitempty"`
	// Device is the deviceId validated last; nil when not known.
	Device *string `json:"device"`
	// SetupPages is whether the login pages were opened already.
	SetupPages bool `json:"setup_pages"`
	// DevicesBefore are the browsers connected before this Chrome started.
	DevicesBefore []Seen `json:"devices_before,omitempty"`
}

// PID is the process recorded under key, 0 when none.
func (s *State) PID(key string) int {
	switch key {
	case KeyChrome:
		return s.Chrome
	case KeyXephyr:
		return s.Xephyr
	case KeyClipbridge:
		return s.Clipbridge
	case KeyVNC:
		return s.VNC
	case KeyWM:
		return s.WM
	}
	return 0
}

// ServerKey is the key of the nested display's X server.
func (s *State) ServerKey() string {
	if s.Mode == ModeVNC {
		return KeyVNC
	}
	return KeyXephyr
}

func (s *State) setPID(key string, pid int) {
	switch key {
	case KeyChrome:
		s.Chrome = pid
	case KeyXephyr:
		s.Xephyr = pid
	case KeyClipbridge:
		s.Clipbridge = pid
	case KeyVNC:
		s.VNC = pid
	case KeyWM:
		s.WM = pid
	}
}

// Load reads dir's state file; nil, nil when there is none.
func Load(dir string) (*State, error) {
	data, err := os.ReadFile(filepath.Join(dir, StateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, StateFile), err)
	}
	if s.Starts == nil {
		s.Starts = map[string]uint64{}
	}
	return &s, nil
}

// Save writes dir's state file.
func Save(dir string, s *State) error { return writeJSON(filepath.Join(dir, StateFile), s) }

// Remove deletes dir's state file, if any.
func Remove(dir string) error {
	err := os.Remove(filepath.Join(dir, StateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func writeJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Proc reads what the records need from /proc.
type Proc struct {
	Root string // /proc
	// BootID is this boot's id; "" reads /proc/sys/kernel/random/boot_id.
	BootID string
	// Cgroups is where Unit reads PID/cgroup; "" is Root (tests fake it).
	Cgroups string
}

// Boot is this boot's id.
func (p Proc) Boot() string {
	if p.BootID != "" {
		return p.BootID
	}
	data, _ := os.ReadFile(filepath.Join(p.Root, "sys", "kernel", "random", "boot_id"))
	return strings.TrimSpace(string(data))
}

func (p Proc) dir(pid int) string { return filepath.Join(p.Root, strconv.Itoa(pid)) }

// Start is the start time of a live process; ok is false when it is gone
// or a zombie.
func (p Proc) Start(pid int) (uint64, bool) {
	if pid <= 0 {
		return 0, false
	}
	f, err := chromeproc.StatFields(nil, p.dir(pid))
	if err != nil || len(f) < 20 || f[0] == "Z" {
		return 0, false
	}
	n, err := strconv.ParseUint(f[19], 10, 64)
	return n, err == nil
}

// Stopped reports whether the process is stopped (SIGSTOP).
func (p Proc) Stopped(pid int) bool { return chromeproc.State(nil, p.dir(pid)) == "T" }

// Cmdline is the process's command line with NULs as spaces.
func (p Proc) Cmdline(pid int) string {
	raw, err := chromeproc.ReadRegular(nil, filepath.Join(p.dir(pid), "cmdline"), chromeproc.MaxProcFile, true)
	if err != nil {
		return ""
	}
	return string(bytes.ReplaceAll(bytes.TrimRight(raw, "\x00"), []byte{0}, []byte{' '}))
}

// Args is the process's arguments.
func (p Proc) Args(pid int) []string {
	raw, err := chromeproc.ReadRegular(nil, filepath.Join(p.dir(pid), "cmdline"), chromeproc.MaxProcFile, true)
	if err != nil || len(raw) == 0 {
		return nil
	}
	return strings.Split(string(bytes.TrimRight(raw, "\x00")), "\x00")
}

// Unit is the systemd unit the process is in now ("" when not a scope or
// service).
func (p Proc) Unit(pid int) string {
	root := p.Cgroups
	if root == "" {
		root = p.Root
	}
	data, err := os.ReadFile(filepath.Join(root, strconv.Itoa(pid), "cgroup"))
	if err != nil || pid <= 0 {
		return ""
	}
	s := strings.TrimSpace(string(data))
	name := s[strings.LastIndexByte(s, '/')+1:]
	if strings.HasSuffix(name, ".scope") || strings.HasSuffix(name, ".service") {
		return name
	}
	return ""
}

// Alive reports whether the process s recorded under key still runs. A pid
// alone is not enough: the file outlives a reboot or crash, and the pid may
// since have gone to an unrelated process that stop would then kill. So the
// process must also look like ours (command line) and have started when
// ours did (same boot, same start time).
func (p Proc) Alive(s *State, key string) bool {
	if s == nil {
		return false
	}
	pid := s.PID(key)
	start, ok := p.Start(pid)
	if !ok || !strings.Contains(p.Cmdline(pid), processMark[key]) {
		return false
	}
	if len(s.Starts) == 0 && s.BootID == "" { // a version that recorded pids only
		return true
	}
	want, ok := s.Starts[key]
	return ok && s.BootID == p.Boot() && want == start
}

// Record notes pid under key, with its start time, and saves s in dir; it
// is saved after every spawn, so that what was started can always be
// found.
func (p Proc) Record(dir string, s *State, key string, pid int) error {
	s.setPID(key, pid)
	if s.Starts == nil {
		s.Starts = map[string]uint64{}
	}
	start, _ := p.Start(pid)
	s.Starts[key] = start
	if s.BootID == "" {
		s.BootID = p.Boot()
	}
	return Save(dir, s)
}
