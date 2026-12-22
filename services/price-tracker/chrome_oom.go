package pricetracker

import (
	"bytes"
	"context"
	"os"
	"strconv"
	"strings"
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
		if cmd, err := os.ReadFile(procRoot + "/" + e.Name() + "/cmdline"); err == nil && bytes.Contains(cmd, []byte(marker)) {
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
