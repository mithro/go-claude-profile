package monitor

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mithro/go-claude-profile/internal/slice"
)

// Usage is what a cgroup, or a set of processes, is using now.
type Usage struct {
	// CPUUsec is the CPU time used so far, in microseconds; CPUPercent is
	// the rate since the reading before (100 is one whole CPU), nil when
	// there was none to compare with.
	CPUUsec    int64    `json:"cpu_usec"`
	CPUPercent *float64 `json:"cpu_percent"`
	// MemoryBytes is memory.current for a cgroup and the resident sizes
	// added up for processes; the peak and swap are a cgroup's only.
	MemoryBytes     int64 `json:"memory_bytes"`
	MemoryPeakBytes int64 `json:"memory_peak_bytes"`
	SwapBytes       int64 `json:"swap_bytes"`
	// Tasks counts threads, which is what TasksMax limits; Procs counts
	// processes.
	Tasks int `json:"tasks"`
	Procs int `json:"procs"`
	// OOMKills is how many processes the kernel has killed in the cgroup
	// for memory.
	OOMKills int64 `json:"oom_kills"`
}

// Limits are a cgroup's own limits, as the kernel has them: nil for none.
type Limits struct {
	MemoryHighBytes *int64 `json:"memory_high_bytes"`
	MemoryMaxBytes  *int64 `json:"memory_max_bytes"`
	SwapMaxBytes    *int64 `json:"swap_max_bytes"`
	TasksMax        *int64 `json:"tasks_max"`
	// CPUQuotaPercent is cpu.max as systemd's CPUQuota: 200 is two CPUs.
	CPUQuotaPercent *float64 `json:"cpu_quota_percent"`
}

// cgroupOf is the cgroup v2 path of a process ("/user.slice/…"), "" when
// it cannot be read.
func cgroupOf(procRoot string, pid int) string {
	data, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "cgroup"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if path, ok := strings.CutPrefix(line, "0::"); ok {
			return path
		}
	}
	return ""
}

func readInt(dir, name string) (int64, bool) {
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	return n, err == nil
}

// readLimit is a limit file's value: nil for "max", for a file that is not
// there (the controller is not on) and for one that does not parse.
func readLimit(dir, name string) *int64 {
	if n, ok := readInt(dir, name); ok {
		return &n
	}
	return nil
}

// keyed is the value after key in a "key value" per line file (cpu.stat,
// memory.events).
func keyed(dir, name, key string) int64 {
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return 0
	}
	for _, line := range bytes.Split(data, []byte("\n")) {
		if f := bytes.Fields(line); len(f) == 2 && string(f[0]) == key {
			n, _ := strconv.ParseInt(string(f[1]), 10, 64)
			return n
		}
	}
	return 0
}

// readCgroup reads one cgroup directory. ok is false when it is not there.
func readCgroup(dir string) (u Usage, l Limits, ok bool) {
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return u, l, false
	}
	u.CPUUsec = keyed(dir, "cpu.stat", "usage_usec")
	u.MemoryBytes, _ = readInt(dir, "memory.current")
	u.MemoryPeakBytes, _ = readInt(dir, "memory.peak")
	u.SwapBytes, _ = readInt(dir, "memory.swap.current")
	tasks, _ := readInt(dir, "pids.current")
	u.Tasks = int(tasks)
	if data, err := os.ReadFile(filepath.Join(dir, "cgroup.procs")); err == nil {
		u.Procs = len(bytes.Fields(data))
	}
	u.OOMKills = keyed(dir, "memory.events", "oom_kill")
	l.MemoryHighBytes = readLimit(dir, "memory.high")
	l.MemoryMaxBytes = readLimit(dir, "memory.max")
	l.SwapMaxBytes = readLimit(dir, "memory.swap.max")
	l.TasksMax = readLimit(dir, "pids.max")
	if data, err := os.ReadFile(filepath.Join(dir, "cpu.max")); err == nil {
		if f := strings.Fields(string(data)); len(f) == 2 && f[0] != "max" {
			quota, err1 := strconv.ParseFloat(f[0], 64)
			period, err2 := strconv.ParseFloat(f[1], 64)
			if err1 == nil && err2 == nil && period > 0 {
				pct := quota / period * 100
				l.CPUQuotaPercent = &pct
			}
		}
	}
	return u, l, true
}

// Props are the limits as systemd properties (slice.Props), written as
// slice.ParseLimit writes them: infinity for none.
func (l Limits) Props() map[string]string {
	return map[string]string{
		"MemoryHigh":    slice.FormatBytes(l.MemoryHighBytes),
		"MemoryMax":     slice.FormatBytes(l.MemoryMaxBytes),
		"MemorySwapMax": slice.FormatBytes(l.SwapMaxBytes),
		"CPUQuota":      slice.FormatPercent(l.CPUQuotaPercent),
		"TasksMax":      slice.FormatCount(l.TasksMax),
	}
}
