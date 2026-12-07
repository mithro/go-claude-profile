package monitor

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
)

// clockTick is USER_HZ: what /proc counts CPU time in. It is 100 on every
// Linux, whatever the kernel's own tick.
const clockTick = 100

// proc is one process, from /proc/<pid>/stat.
type proc struct {
	pid, ppid int
	ticks     int64 // utime + stime
	threads   int
	rssPages  int64
	start     string // field 22: what tells this process from a later one with its PID
}

// readProcs reads every process's stat line.
func readProcs(procRoot string) map[int]proc {
	out := map[int]proc{}
	entries, _ := os.ReadDir(procRoot)
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		data, err := os.ReadFile(filepath.Join(procRoot, e.Name(), "stat"))
		if err != nil {
			continue
		}
		// The command name, in brackets, may hold spaces and brackets:
		// the fields are counted from after its last one.
		i := bytes.LastIndexByte(data, ')')
		f := bytes.Fields(data[i+1:])
		if i < 0 || len(f) < 20 {
			continue
		}
		// A field that is not there counts as 0.
		num := func(n int) int64 {
			if n >= len(f) {
				return 0
			}
			v, _ := strconv.ParseInt(string(f[n]), 10, 64)
			return v
		}
		out[pid] = proc{pid: pid, ppid: int(num(1)), ticks: num(11) + num(12), threads: int(num(17)),
			start: string(f[19]), rssPages: num(21)}
	}
	return out
}

// tree adds up pid and everything below it, not going into stop: the other
// sessions' own processes, which are counted for those sessions.
func tree(procs map[int]proc, children map[int][]int, pid int, stop map[int]bool, pageSize int64) Usage {
	var u Usage
	queue, seen := []int{pid}, map[int]bool{}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		if seen[p] || (p != pid && stop[p]) {
			continue
		}
		seen[p] = true
		pr, ok := procs[p]
		if !ok {
			continue
		}
		u.CPUUsec += pr.ticks * (1000000 / clockTick)
		u.MemoryBytes += pr.rssPages * pageSize
		u.Tasks += pr.threads
		u.Procs++
		queue = append(queue, children[p]...)
	}
	return u
}
