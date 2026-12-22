package pricetracker

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestChromeFetcher_ImplementsPageFetcher(t *testing.T) {
	var _ PageFetcher = ChromeFetcher{}
	if chromeOverallTimeout != 30*time.Second {
		t.Fatal(chromeOverallTimeout)
	}
}

// TestTierraLive runs the real fetcher against the live page; opt-in only.
func TestTierraLive(t *testing.T) {
	if os.Getenv("TIERRA_LIVE") != "1" {
		t.Skip("set TIERRA_LIVE=1 (needs chromium and network)")
	}
	start := time.Now()
	res, err := NewChromeFetcher().Fetch(t.Context(), TierraKimKhoaURL)
	t.Logf("fetch: %v, status=%d chromium=%s navigator.webdriver=%v navigator.userAgent=%q dom=%dB", time.Since(start), res.Status, res.ChromeVersion, res.WebDriver, res.UserAgent, len(res.HTML))
	if err != nil {
		t.Fatal(err)
	}
	if res.WebDriver || strings.Contains(res.UserAgent, "HeadlessChrome") {
		t.Errorf("automation fingerprint visible")
	}
	prices, updated, err := parseTierraPage(res)
	if err != nil {
		t.Fatalf("%v", err)
	}
	t.Logf("update time: %v", updated)
	for _, p := range prices {
		t.Logf("row: %-40s buy=%v sell=%v", p.Type, p.BuyPrice, p.SellPrice)
	}
}

func TestRaiseChromeOOM_FakeProc(t *testing.T) {
	root := t.TempDir()
	mk := func(pid, ppid int, cmd string) string {
		d := root + "/" + strconv.Itoa(pid)
		os.MkdirAll(d, 0o755)
		os.WriteFile(d+"/stat", []byte(strconv.Itoa(pid)+" (a b) S "+strconv.Itoa(ppid)+" 0\n"), 0o644)
		os.WriteFile(d+"/cmdline", []byte(cmd), 0o644)
		os.WriteFile(d+"/oom_score_adj", []byte("300"), 0o644)
		return d + "/oom_score_adj"
	}
	browser := mk(10, 1, "chromium\x00--user-data-dir=/tmp/x\x00")
	child := mk(11, 10, "chromium\x00--type=renderer\x00")
	grand := mk(12, 11, "chromium\x00--type=gpu\x00")
	bot := mk(2, 1, "./main\x00")
	crashpad := mk(30, 1, "chrome_crashpad_handler\x00--database=/tmp/x/Crashpad\x00") // reparented to init
	prefix := mk(40, 1, "chromium\x00--user-data-dir=/tmp/x1\x00")                     // /tmp/x is a prefix of /tmp/x1
	other := mk(20, 1, "chromium\x00--user-data-dir=/tmp/y\x00")
	raiseChromeOOM(root, "/tmp/x")
	for name, p := range map[string]string{"browser": browser, "child": child, "grandchild": grand, "crashpad": crashpad} {
		if b, _ := os.ReadFile(p); string(b) != "1000" {
			t.Errorf("%s: %q", name, b)
		}
	}
	for name, p := range map[string]string{"bot": bot, "other chromium": other, "prefix-sharing dir": prefix} {
		if b, _ := os.ReadFile(p); string(b) != "300" {
			t.Errorf("%s touched: %q", name, b)
		}
	}
}

// TestTierraLiveTimeout forces a timeout (opt-in, needs chromium): the fetch
// must fail with a deadline error and leave no process and no profile dir.
func TestTierraLiveTimeout(t *testing.T) {
	if os.Getenv("TIERRA_LIVE") != "1" {
		t.Skip("set TIERRA_LIVE=1 (needs chromium and network)")
	}
	start := time.Now()
	_, err := ChromeFetcher{Timeout: 400 * time.Millisecond}.Fetch(t.Context(), TierraKimKhoaURL)
	t.Logf("forced-timeout fetch returned after %v: %v", time.Since(start), err)
	if err == nil {
		t.Fatal("expected a timeout error")
	}
	dirs, _ := filepath.Glob(filepath.Join(os.TempDir(), chromeDirPrefix+"*"))
	if len(dirs) != 0 {
		t.Errorf("profile dirs left: %v", dirs)
	}
	left := 0
	procs, _ := os.ReadDir("/proc")
	for _, e := range procs {
		if cmd, err := os.ReadFile("/proc/" + e.Name() + "/cmdline"); err == nil && strings.Contains(string(cmd), chromeDirPrefix) {
			left++
		}
	}
	if left != 0 {
		t.Errorf("chromium processes left: %d", left)
	}
	t.Logf("after forced timeout: profile dirs left=%d, chromium processes left=%d", len(dirs), left)
}

func TestSweepStaleChromeDirs(t *testing.T) {
	tmp := t.TempDir()
	old, fresh, other := tmp+"/eyn-chrome-old", tmp+"/eyn-chrome-fresh", tmp+"/keep-me"
	for _, d := range []string{old, fresh, other} {
		os.Mkdir(d, 0o755)
	}
	past := time.Now().Add(-time.Hour)
	os.Chtimes(old, past, past)
	os.Chtimes(other, past, past)
	sweepStaleChromeDirs(tmp, time.Now().Add(-10*time.Minute))
	if _, err := os.Stat(old); err == nil {
		t.Error("stale dir kept")
	}
	for _, d := range []string{fresh, other} {
		if _, err := os.Stat(d); err != nil {
			t.Errorf("%s removed", d)
		}
	}
}
