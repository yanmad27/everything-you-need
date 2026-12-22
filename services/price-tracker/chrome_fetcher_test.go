package pricetracker

import (
	"os"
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
