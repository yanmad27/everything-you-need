package pricetracker

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func tierraFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/tierra/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type fakeFetcher struct {
	res PageResult
	err error
}

func (f fakeFetcher) Fetch(context.Context, string) (PageResult, error) { return f.res, f.err }

var tierraWant = []struct {
	name      string
	buy, sell float64
}{
	{"VÀNG NHẪN 9999 1 CHỈ, 2 CHỈ, 5 CHỈ", 13030, 13430},
	{"VÀNG NHẪN 9999 0.5 CHỈ, 0.3 CHỈ", 13030, 13440},
	{"VÀNG NỮ TRANG 9999", 12980, 13380},
	{"VÀNG NỮ TRANG 99", 12547.525, 13247.525},
	{"VÀNG 18K (VÀNG 750)", 9071.004, 10051.004},
	{"VÀNG 14K (VÀNG 585)", 6836.32, 7816.32},
	{"VÀNG 10K (VÀNG 416)", 4615.018, 5595.018},
}

func TestParseTierraPage_FullDOMPicksKimKhoaTable(t *testing.T) {
	html := tierraFixture(t, "chrome-dom-trimmed.html")
	prices, updated, err := parseTierraPage(PageResult{Status: 200, HTML: html})
	if err != nil {
		t.Fatal(err)
	}
	if len(prices) != len(tierraWant) {
		t.Fatalf("rows: %d, want %d: %+v", len(prices), len(tierraWant), prices)
	}
	for i, w := range tierraWant {
		p := prices[i]
		if p.Type != w.name || p.BuyPrice != w.buy || p.SellPrice != w.sell || p.Unit != "nghìn/chỉ" || p.Currency != "VND" {
			t.Errorf("row %d: got %+v, want %+v", i, p, w)
		}
	}
	want := time.Date(2026, 12, 22, 13, 55, 0, 0, tierraLocation())
	if !updated.Equal(want) {
		t.Errorf("updated %v, want %v", updated, want)
	}
	// the page's first table belongs to another shop and must not be used
	if strings.Index(html, "<figure") > strings.Index(html, tierraHeading) {
		t.Fatal("fixture no longer has another shop's table before the Kim Khoa one")
	}
}

func TestParseTierraPage_SectionFixture(t *testing.T) {
	prices, _, err := parseTierraPage(PageResult{Status: 200, HTML: tierraFixture(t, "kimkhoa-section.html")})
	if err != nil || len(prices) != 7 {
		t.Fatalf("%d rows, err %v", len(prices), err)
	}
}

func TestParseTierraPage_WAFBlocked(t *testing.T) {
	for name, res := range map[string]PageResult{
		"403":    {Status: 403, HTML: "<html><body>Sorry, you have been blocked</body></html>"},
		"marker": {Status: 200, HTML: "<title>Attention Required! | Cloudflare</title>"},
	} {
		_, _, err := parseTierraPage(res)
		if errReason(err) != reasonWAFBlocked {
			t.Errorf("%s: reason %q (%v)", name, errReason(err), err)
		}
	}
}

func TestParseTierraPage_ChallengeAndArticleText(t *testing.T) {
	for name, res := range map[string]PageResult{
		"just a moment title": {Status: 200, HTML: "<html><head><title>Just a moment...</title></head><body></body></html>"},
		"cf-chl in body":      {Status: 200, HTML: `<html><body><div id="cf-chl-widget"></div></body></html>`},
		"503 cloudflare":      {Status: 503, HTML: "<html><body>Cloudflare is checking</body></html>"},
	} {
		if _, _, err := parseTierraPage(res); errReason(err) != reasonWAFBlocked {
			t.Errorf("%s: %v", name, err)
		}
	}
	// marker words inside the real article (heading present) are not a block
	html := strings.Replace(tierraFixture(t, "chrome-dom-trimmed.html"), "<body>", "<body><p>you have been blocked, just a moment, cf-chl</p>", 1)
	if _, _, err := parseTierraPage(PageResult{Status: 200, HTML: html}); err != nil {
		t.Errorf("article text misread as WAF: %v", err)
	}
}

// Cloudflare injects challenge-platform scripts into ordinary pages: a normal
// 200 page whose heading was renamed is a parse error, not a block.
func TestParseTierraPage_ChallengePlatformScriptIsNotABlock(t *testing.T) {
	html := `<html><head><title>Giá vàng</title><script src="/cdn-cgi/challenge-platform/scripts/jsd/main.js"></script></head><body>nothing here</body></html>`
	_, _, err := parseTierraPage(PageResult{Status: 200, HTML: html})
	if errReason(err) != reasonParseError {
		t.Errorf("reason %q (%v)", errReason(err), err)
	}
}

func TestParseTierraPage_UpdateTimeRollover(t *testing.T) {
	sec := tierraFixture(t, "kimkhoa-section.html")
	for _, bad := range []string{"13:55 05/13/2026", "13:55 31/02/2026", "25:61 22/12/2026"} {
		html := strings.Replace(sec, "Cập nhật lúc 13:55 22/12/2026", "Cập nhật lúc "+bad, 1)
		prices, updated, err := parseTierraPage(PageResult{Status: 200, HTML: html})
		if err != nil || len(prices) != 7 || !updated.IsZero() {
			t.Errorf("%s: err=%v rows=%d updated=%v", bad, err, len(prices), updated)
		}
	}
}

func TestTierraFixture_HasHeaderRow(t *testing.T) {
	sec := tierraFixture(t, "kimkhoa-section.html")
	if !strings.Contains(sec, "<tr><td><strong>Loại Vàng</strong></td><td><strong>Giá mua vào (VNĐ/chỉ)</strong></td><td><strong>Giá bán ra (VNĐ/chỉ)</strong></td></tr>") {
		t.Fatal("fixture table has no header row 0")
	}
}

func TestParseTierraPage_ParseErrors(t *testing.T) {
	full := tierraFixture(t, "chrome-dom-trimmed.html")
	noHeading := strings.ReplaceAll(full, "Tham khảo bảng giá vàng Kim Khoa Cam Ranh hôm nay", "Khác")
	at := strings.Index(full, tierraHeading)
	noTable := full[:at+len(tierraHeading)] + "</strong></p></div></body></html>"
	for name, html := range map[string]string{"no heading": noHeading, "no table": noTable, "empty": ""} {
		_, _, err := parseTierraPage(PageResult{Status: 200, HTML: html})
		if errReason(err) != reasonParseError {
			t.Errorf("%s: reason %q (%v)", name, errReason(err), err)
		}
	}
}

func TestParseTierraPage_BadRowsRejected(t *testing.T) {
	sec := tierraFixture(t, "kimkhoa-section.html")
	for name, m := range map[string][2]string{
		"buy > sell":   {">12,980,000<", ">14,000,000<"},
		"not a number": {">12,547,525<", ">abc<"},
		"too small":    {">4,615,018<", ">615<"},
		"zero":         {">9,071,004<", ">0<"},
	} {
		prices, _, err := parseTierraPage(PageResult{Status: 200, HTML: strings.Replace(sec, m[0], m[1], 1)})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(prices) != 6 {
			t.Errorf("%s: %d rows, want 6 (bad row dropped)", name, len(prices))
		}
	}
	// every row bad → at least one valid row is required
	all := strings.ReplaceAll(sec, "gold-price-buy", "gold-price-x")
	if _, _, err := parseTierraPage(PageResult{Status: 200, HTML: all}); errReason(err) != reasonParseError {
		t.Errorf("no valid rows: %v", err)
	}
}

func TestParseTierraAmount_Exact(t *testing.T) {
	if got := parseTierraAmount("12,547,525"); got != 12547.525 {
		t.Errorf("got %v", got)
	}
	for _, s := range []string{"", "12547525", "1,2", "-13,030,000", "13,030,000 đ"} {
		if got := parseTierraAmount(s); got != 0 {
			t.Errorf("%q → %v", s, got)
		}
	}
}

func TestTierraSource_Fetch(t *testing.T) {
	html := tierraFixture(t, "chrome-dom-trimmed.html")
	src := NewTierraSource(fakeFetcher{res: PageResult{Status: 200, HTML: html, ChromeVersion: "1.2.3"}})
	prices, ver, err := src.fetch()
	if err != nil || len(prices) != 7 || ver != "1.2.3" {
		t.Fatalf("%d %q %v", len(prices), ver, err)
	}
	if prices[0].Source != KimKhoaSourceName || prices[0].Timestamp.In(tierraLocation()).Hour() != 13 {
		t.Errorf("source/timestamp: %+v", prices[0])
	}

	// no update note → rows kept, timestamp unset (never the fetch time)
	src = NewTierraSource(fakeFetcher{res: PageResult{Status: 200, HTML: strings.ReplaceAll(html, "Cập nhật lúc", "Xxx")}})
	if prices, _, err = src.fetch(); err != nil || len(prices) != 7 || !prices[0].Timestamp.IsZero() {
		t.Errorf("no update note: %v %v", err, prices)
	}

	src = NewTierraSource(fakeFetcher{err: context.DeadlineExceeded})
	if _, _, err = src.fetch(); errReason(err) != reasonTimeout {
		t.Errorf("timeout: %v", err)
	}
	src = NewTierraSource(fakeFetcher{err: errors.New("boom")})
	if _, _, err = src.fetch(); errReason(err) != reasonFetchError {
		t.Errorf("fetch error: %v", err)
	}
	src = NewTierraSource(fakeFetcher{res: PageResult{Status: 403, HTML: "you have been blocked"}})
	if _, _, err = src.fetch(); errReason(err) != reasonWAFBlocked {
		t.Errorf("waf: %v", err)
	}
}

type stubSource struct {
	prices []Price
	err    error
}

func (s stubSource) GetPrices() ([]Price, error) { return s.prices, s.err }
func (stubSource) GetSourceName() string         { return "legend" }

func TestKimKhoaComposite_Order(t *testing.T) {
	tierraRows := []Price{{Type: "T"}}
	legendRows := []Price{{Type: "L"}}
	mk := func(rows []Price, err error) func() ([]Price, string, error) {
		return func() ([]Price, string, error) { return rows, "v", err }
	}
	c := &KimKhoaCompositeSource{tierra: mk(tierraRows, nil), legend: stubSource{prices: legendRows}}
	if got, err := c.GetPrices(); err != nil || got[0].Type != "T" {
		t.Errorf("tierra ok: %v %v", got, err)
	}
	c = &KimKhoaCompositeSource{tierra: mk(nil, reasonErr(reasonWAFBlocked, "x")), legend: stubSource{prices: legendRows}}
	legendRows[0].Timestamp = time.Now()
	if got, err := c.GetPrices(); err != nil || got[0].Type != "L" || !got[0].Timestamp.IsZero() {
		t.Errorf("fallback: %v %v", got, err)
	}
	c = &KimKhoaCompositeSource{tierra: mk(nil, reasonErr(reasonParseError, "x")), legend: stubSource{err: errors.New("down")}}
	if got, err := c.GetPrices(); err == nil || got != nil {
		t.Errorf("both fail: %v %v", got, err)
	}
	if c.GetSourceName() != "Kim Khoa Cam Ranh" {
		t.Errorf("name %q", c.GetSourceName())
	}
}

func TestKimKhoaComposite_CacheAndBackoff(t *testing.T) {
	clock := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	calls := 0
	var next func() ([]Price, string, error)
	c := &KimKhoaCompositeSource{
		tierra: func() ([]Price, string, error) { calls++; return next() },
		legend: stubSource{prices: []Price{{Type: "L"}}},
		now:    func() time.Time { return clock },
	}
	ok := func() ([]Price, string, error) { return []Price{{Type: "T"}}, "v", nil }
	get := func() string {
		p, err := c.GetPrices()
		if err != nil {
			return "err"
		}
		return p[0].Type
	}

	// success is reused for 30 minutes, then refetched
	next = ok
	if get() != "T" || get() != "T" || calls != 1 {
		t.Fatalf("ok cache: calls=%d", calls)
	}
	clock = clock.Add(29 * time.Minute)
	if get() != "T" || calls != 1 {
		t.Fatalf("still cached at 29m: calls=%d", calls)
	}
	clock = clock.Add(2 * time.Minute)
	next = func() ([]Price, string, error) { return nil, "v", reasonErr(reasonParseError, "x") }
	if get() != "L" || calls != 2 {
		t.Fatalf("expired → refetch (fails → legend): calls=%d", calls)
	}

	// other failure: no retry for 15 minutes
	clock = clock.Add(14 * time.Minute)
	if get() != "L" || calls != 2 {
		t.Fatalf("negative cache (15m): calls=%d", calls)
	}
	clock = clock.Add(2 * time.Minute)
	next = func() ([]Price, string, error) { return nil, "v", reasonErr(reasonWAFBlocked, "x") }
	if get() != "L" || calls != 3 {
		t.Fatalf("15m expired → refetch: calls=%d", calls)
	}

	// waf_blocked: 60 minutes
	clock = clock.Add(59 * time.Minute)
	next = ok
	if get() != "L" || calls != 3 {
		t.Fatalf("waf backoff (60m): calls=%d", calls)
	}
	clock = clock.Add(2 * time.Minute)
	if get() != "T" || calls != 4 {
		t.Fatalf("60m expired → refetch ok: calls=%d", calls)
	}

	// a cached waf result is logged as cached_waf_blocked
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	c2 := &KimKhoaCompositeSource{
		tierra: func() ([]Price, string, error) { return nil, "9.9", reasonErr(reasonWAFBlocked, "x") },
		legend: stubSource{prices: []Price{{Type: "L"}}}, now: func() time.Time { return clock },
	}
	c2.GetPrices()
	c2.GetPrices()
	out := buf.String()
	if !strings.Contains(out, "kimkhoa source=legend reason=waf_blocked chromium=9.9") || !strings.Contains(out, "kimkhoa source=legend reason=cached_waf_blocked chromium=9.9") {
		t.Errorf("log lines:\n%s", out)
	}
}

func TestKimKhoaComposite_ConcurrentCallersShareOneFetch(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	c := &KimKhoaCompositeSource{
		tierra: func() ([]Price, string, error) {
			calls.Add(1)
			<-release
			return []Price{{Type: "T"}}, "v", nil
		},
		legend: stubSource{prices: []Price{{Type: "L"}}},
	}
	var wg sync.WaitGroup
	got := make([]string, 8)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, _ := c.GetPrices()
			got[i] = p[0].Type
		}()
	}
	time.Sleep(100 * time.Millisecond) // let every caller reach the gate
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("tierra fetches: %d, want 1", calls.Load())
	}
	for i, g := range got {
		if g != "T" {
			t.Errorf("caller %d got %q", i, g)
		}
	}
}
