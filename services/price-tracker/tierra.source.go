package pricetracker

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// TierraKimKhoaURL is the one page the Kim Khoa Cam Ranh section is read from.
const TierraKimKhoaURL = "https://www.tierra.vn/tin-tuc/gia-vang-cam-ranh-hom-nay"

// tierraHeading anchors the Kim Khoa table: the page also carries other shops'
// tables and ~33 "Kim Khoa" mentions, so the first table is not usable.
const tierraHeading = "<strong>Tham khảo bảng giá vàng Kim Khoa Cam Ranh hôm nay"

// Failure reasons, as they appear in the `kimkhoa ... reason=` log line.
const (
	reasonOK         = "ok"
	reasonWAFBlocked = "waf_blocked"
	reasonTimeout    = "timeout"
	reasonParseError = "parse_error"
	reasonFetchError = "fetch_error"
)

// PageResult is one rendered page as returned by a PageFetcher.
type PageResult struct {
	Status        int    // HTTP status of the main document (0 when unknown)
	HTML          string // DOM after page scripts ran
	ChromeVersion string
	WebDriver     bool   // navigator.webdriver seen inside the launch
	UserAgent     string // navigator.userAgent seen inside the launch
}

// PageFetcher renders a URL in a browser; tests substitute a fake.
type PageFetcher interface {
	Fetch(ctx context.Context, url string) (PageResult, error)
}

// kimKhoaReasonError carries a stable failure reason for logging.
type kimKhoaReasonError struct {
	Reason string
	Err    error
}

func (e *kimKhoaReasonError) Error() string { return e.Reason + ": " + e.Err.Error() }
func (e *kimKhoaReasonError) Unwrap() error { return e.Err }

func reasonErr(reason, format string, a ...any) error {
	return &kimKhoaReasonError{Reason: reason, Err: fmt.Errorf(format, a...)}
}

// errReason is the log reason of err (reasonFetchError when it carries none).
func errReason(err error) string {
	var re *kimKhoaReasonError
	if errors.As(err, &re) {
		return re.Reason
	}
	return reasonFetchError
}

var (
	tierraFigureRe = regexp.MustCompile(`(?s)<figure[^>]*wp-block-table[^>]*>.*?</figure>`)
	tierraRowRe    = regexp.MustCompile(`(?s)<tr[^>]*>(.*?)</tr>`)
	tierraNameRe   = regexp.MustCompile(`(?s)<td[^>]*>(.*?)</td>`)
	tierraBuyRe    = regexp.MustCompile(`(?s)<span[^>]*gold-price-buy[^>]*>(.*?)</span>`)
	tierraSellRe   = regexp.MustCompile(`(?s)<span[^>]*gold-price-sell[^>]*>(.*?)</span>`)
	tierraNoteRe   = regexp.MustCompile(`(?s)<p[^>]*gold-source-note[^>]*>(.*?)</p>`)
	tierraTimeRe   = regexp.MustCompile(`Cập nhật lúc (\d{2}):(\d{2}) (\d{2})/(\d{2})/(\d{4})`)
	tierraAmountRe = regexp.MustCompile(`^\d{1,3}(,\d{3})+$`)
)

var tierraTitleRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

// Cloudflare block / challenge markers.
var tierraWAFMarkers = []string{"attention required", "you have been blocked", "just a moment", "cf-chl", "cf-error-details", "cf-browser-verification", "challenge-platform"}

// looksWAFBlocked reports a Cloudflare block or challenge page: a 403, or
// (only when the Kim Khoa heading is absent, so article text is never
// searched) a marker in the <title> or anywhere in the small DOM, or a 503
// that mentions Cloudflare.
func looksWAFBlocked(res PageResult) bool {
	if res.Status == 403 {
		return true
	}
	if strings.Contains(res.HTML, tierraHeading) {
		return false
	}
	low := strings.ToLower(res.HTML)
	if m := tierraTitleRe.FindStringSubmatch(low); m != nil {
		for _, k := range tierraWAFMarkers {
			if strings.Contains(m[1], k) {
				return true
			}
		}
	}
	for _, k := range tierraWAFMarkers {
		if strings.Contains(low, k) {
			return true
		}
	}
	return res.Status == 503 && strings.Contains(low, "cloudflare")
}

// tierraLocation is Vietnam time; a fixed +7 zone when tzdata is missing.
func tierraLocation() *time.Location {
	if loc, err := time.LoadLocation("Asia/Ho_Chi_Minh"); err == nil {
		return loc
	}
	return time.FixedZone("ICT", 7*3600)
}

// parseTierraAmount turns "12,547,525" (VNĐ/chỉ) into 12547.525 nghìn/chỉ
// without float noise: an exact integer divided once by 1000 is the correctly
// rounded double, identical to the literal 12547.525. 0 on anything else.
func parseTierraAmount(s string) float64 {
	s = cleanKimKhoaText(s)
	if !tierraAmountRe.MatchString(s) {
		return 0
	}
	n, err := strconv.ParseInt(strings.ReplaceAll(s, ",", ""), 10, 64)
	if err != nil {
		return 0
	}
	return float64(n) / 1000
}

// parseTierraPage extracts the Kim Khoa table (the first table after the Kim
// Khoa heading) and its "Cập nhật lúc" time (zero when absent or malformed).
// Errors carry a reason: waf_blocked for a block page, parse_error otherwise.
func parseTierraPage(res PageResult) ([]Price, time.Time, error) {
	if looksWAFBlocked(res) {
		return nil, time.Time{}, reasonErr(reasonWAFBlocked, "Cloudflare block page (status %d)", res.Status)
	}
	at := strings.Index(res.HTML, tierraHeading)
	if at < 0 {
		return nil, time.Time{}, reasonErr(reasonParseError, "Kim Khoa heading not found (status %d, body: %q)", res.Status, kimKhoaSnippet([]byte(res.HTML)))
	}
	fig := tierraFigureRe.FindString(res.HTML[at:])
	if fig == "" {
		return nil, time.Time{}, reasonErr(reasonParseError, "Kim Khoa table not found after heading")
	}

	var prices []Price
	for i, row := range tierraRowRe.FindAllStringSubmatch(fig, -1) {
		if i == 0 {
			continue // header row
		}
		name := ""
		if m := tierraNameRe.FindStringSubmatch(row[1]); m != nil {
			name = strings.ToUpper(sanitizeKimKhoaName(cleanKimKhoaText(m[1])))
		}
		bm, sm := tierraBuyRe.FindStringSubmatch(row[1]), tierraSellRe.FindStringSubmatch(row[1])
		if name == "" || bm == nil || sm == nil {
			continue // malformed row: rejected
		}
		buy, sell := parseTierraAmount(bm[1]), parseTierraAmount(sm[1])
		if buy < kimKhoaMinAmount || buy > kimKhoaMaxAmount || sell < kimKhoaMinAmount || sell > kimKhoaMaxAmount || buy > sell {
			log.Printf("kimkhoa: tierra row %q rejected (buy=%q sell=%q)", name, bm[1], sm[1])
			continue
		}
		prices = append(prices, Price{Type: name, BuyPrice: buy, SellPrice: sell, Unit: "nghìn/chỉ", Currency: "VND"})
	}
	if len(prices) == 0 {
		return nil, time.Time{}, reasonErr(reasonParseError, "Kim Khoa table has no valid price rows")
	}

	var updated time.Time
	if note := tierraNoteRe.FindStringSubmatch(fig); note != nil {
		if m := tierraTimeRe.FindStringSubmatch(cleanKimKhoaText(note[1])); m != nil {
			n := func(i int) int { v, _ := strconv.Atoi(m[i]); return v }
			updated = time.Date(n(5), time.Month(n(4)), n(3), n(1), n(2), 0, 0, tierraLocation())
			if updated.Day() != n(3) || int(updated.Month()) != n(4) || updated.Hour() != n(1) || updated.Minute() != n(2) { // rolled over: impossible date
				updated = time.Time{}
			}
		}
	}
	return prices, updated, nil
}

// TierraSource reads the Kim Khoa Cam Ranh table from tierra.vn through a browser.
type TierraSource struct {
	url     string
	fetcher PageFetcher
}

func NewTierraSource(fetcher PageFetcher) *TierraSource {
	return &TierraSource{url: TierraKimKhoaURL, fetcher: fetcher}
}

// fetch returns the rows and the Chromium version seen (for the log line).
func (t *TierraSource) fetch() ([]Price, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), chromeOverallTimeout)
	defer cancel()
	res, err := t.fetcher.Fetch(ctx, t.url)
	version := res.ChromeVersion
	if version == "" {
		version = "unknown"
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, version, reasonErr(reasonTimeout, "tierra fetch timed out: %v", err)
		}
		if res.HTML != "" && looksWAFBlocked(res) {
			return nil, version, reasonErr(reasonWAFBlocked, "Cloudflare block page (status %d)", res.Status)
		}
		return nil, version, reasonErr(reasonFetchError, "tierra fetch failed: %v", err)
	}
	prices, updated, err := parseTierraPage(res)
	if err != nil {
		return nil, version, err
	}
	if updated.IsZero() {
		// Leave the timestamp unset: the report prints no update time rather
		// than the fetch time passed off as the shop's.
		logKimKhoa("tierra update time not found; rows carry no timestamp")
	}
	for i := range prices {
		prices[i].Source = KimKhoaSourceName
		prices[i].Timestamp = updated
	}
	return prices, version, nil
}
