package pricetracker

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// watchChromeOOM raises oom_score_adj to 1000 on every process of the browser
// whose command line names the given per-run temp profile directory (the
// browser, crashpad handlers, and all descendants of those) until ctx ends, so an out-of-memory kill takes Chromium, not
// the bot. Raising the value needs no privilege. Chromium sets its own
// renderers to 200-300 after launch, hence the polling; a no-op without /proc.
func watchChromeOOM(ctx context.Context, marker string) {
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for {
		raiseChromeOOM("/proc", marker)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// raiseChromeOOM is one pass over procRoot.
func raiseChromeOOM(procRoot, marker string) {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return
	}
	parent := map[int]int{}
	tree := map[int]bool{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile(procRoot + "/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// "pid (comm) S ppid ...": comm may hold spaces/parens, so cut at the last ')'.
		i := bytes.LastIndexByte(stat, ')')
		if i < 0 {
			continue
		}
		if f := strings.Fields(string(stat[i+1:])); len(f) > 1 {
			ppid, _ := strconv.Atoi(f[1])
			parent[pid] = ppid
		}
		if cmd, err := os.ReadFile(procRoot + "/" + e.Name() + "/cmdline"); err == nil && cmdNamesDir(cmd, marker) {
			tree[pid] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for pid, ppid := range parent {
			if !tree[pid] && tree[ppid] {
				tree[pid], changed = true, true
			}
		}
	}
	for pid := range tree {
		p := procRoot + "/" + strconv.Itoa(pid) + "/oom_score_adj"
		if cur, err := os.ReadFile(p); err == nil && strings.TrimSpace(string(cur)) != "1000" {
			_ = os.WriteFile(p, []byte("1000"), 0)
		}
	}
}

// chromeProcs lists the pids under procRoot whose command line names marker.
func chromeProcs(procRoot, marker string) []int {
	entries, _ := os.ReadDir(procRoot)
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if cmd, err := os.ReadFile(procRoot + "/" + e.Name() + "/cmdline"); err == nil && cmdNamesDir(cmd, marker) {
			pids = append(pids, pid)
		}
	}
	return pids
}

// waitChromeGone waits up to limit for the browser processes of one run to
// exit, killing any that are still there; a no-op without /proc.
func waitChromeGone(procRoot, marker string, limit time.Duration) {
	deadline := time.Now().Add(limit)
	for {
		pids := chromeProcs(procRoot, marker)
		if len(pids) == 0 || time.Now().After(deadline) {
			return
		}
		for _, pid := range pids {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// sweepStaleChromeDirs removes leftover per-run profile dirs older than cutoff.
func sweepStaleChromeDirs(tmp string, cutoff time.Time) {
	dirs, _ := filepath.Glob(filepath.Join(tmp, chromeDirPrefix+"*"))
	for _, d := range dirs {
		if st, err := os.Stat(d); err == nil && st.IsDir() && st.ModTime().Before(cutoff) {
			_ = os.RemoveAll(d)
		}
	}
}

// cmdNamesDir reports whether the NUL-separated command line cmd has dir as a
// whole path: followed by a NUL, a '/' or the end, so "...-123" never matches
// "...-1234".
func cmdNamesDir(cmd []byte, dir string) bool {
	d := []byte(dir)
	for off := 0; ; {
		i := bytes.Index(cmd[off:], d)
		if i < 0 {
			return false
		}
		end := off + i + len(d)
		if end == len(cmd) || cmd[end] == 0 || cmd[end] == '/' {
			return true
		}
		off += i + 1
	}
}
