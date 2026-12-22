package pricetracker

import (
	"fmt"
	"log"
	"sync"
	"time"
)

func logKimKhoa(msg string) { log.Printf("kimkhoa: %s", msg) }

// How long tierra results are reused. Gold-watch polls every 5 minutes, so
// without these Chromium would launch ~288 times a day and keep hitting
// Cloudflare from the server IP.
const (
	tierraOKTTL       = 30 * time.Minute // a successful result
	tierraWAFBackoff  = 60 * time.Minute // after waf_blocked
	tierraFailBackoff = 15 * time.Minute // after any other failure
)

// KimKhoaCompositeSource is the one "Kim Khoa Cam Ranh" source: tierra.vn
// first, then the kimkhoalegend.vn source, then an error (the report shows N/A).
// Tierra is fetched at most once at a time and its outcome is cached (see the
// constants above); callers that arrive during a fetch share its result.
type KimKhoaCompositeSource struct {
	tierra func() ([]Price, string, error)
	legend PriceSource
	now    func() time.Time // injectable clock; nil means time.Now

	mu          sync.Mutex // held across a tierra fetch: one Chromium at a time
	okPrices    []Price
	okVersion   string
	okUntil     time.Time
	failErr     error
	failVersion string
	failUntil   time.Time
}

func NewKimKhoaCompositeSource(tierra *TierraSource, legend PriceSource) *KimKhoaCompositeSource {
	return &KimKhoaCompositeSource{tierra: tierra.fetch, legend: legend}
}

func (c *KimKhoaCompositeSource) GetSourceName() string { return KimKhoaSourceName }

func (c *KimKhoaCompositeSource) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// tierraRows returns tierra's rows from cache or a (serialised) fetch. cached
// marks a result that came from a previous fetch.
func (c *KimKhoaCompositeSource) tierraRows() (prices []Price, version string, cached bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.clock()
	if now.Before(c.okUntil) {
		return append([]Price(nil), c.okPrices...), c.okVersion, true, nil
	}
	if now.Before(c.failUntil) {
		return nil, c.failVersion, true, c.failErr
	}
	prices, version, err = c.tierra()
	if err == nil {
		c.okPrices, c.okVersion, c.okUntil = append([]Price(nil), prices...), version, now.Add(tierraOKTTL)
		c.failErr, c.failUntil = nil, time.Time{}
		return prices, version, false, nil
	}
	backoff := tierraFailBackoff
	if errReason(err) == reasonWAFBlocked {
		backoff = tierraWAFBackoff
	}
	c.okPrices, c.okUntil = nil, time.Time{}
	c.failErr, c.failVersion, c.failUntil = err, version, now.Add(backoff)
	return nil, version, false, err
}

// GetPrices logs one greppable line per fetch:
// kimkhoa source=tierra|legend|none reason=<reason> chromium=<version>
// where reason is ok, or why tierra failed (waf_blocked, timeout, parse_error,
// fetch_error); a result served from the cache has "cached_" in front
// (cached_ok, cached_waf_blocked, ...). For source=legend|none the reason is
// why tierra was not used.
func (c *KimKhoaCompositeSource) GetPrices() ([]Price, error) {
	prices, version, cached, terr := c.tierraRows()
	prefix := ""
	if cached {
		prefix = "cached_"
	}
	if terr == nil {
		log.Printf("kimkhoa source=tierra reason=%s%s chromium=%s", prefix, reasonOK, version)
		return prices, nil
	}
	reason := prefix + errReason(terr)
	if !cached {
		log.Printf("kimkhoa tierra failed: %v", terr)
	}

	prices, lerr := c.legend.GetPrices()
	if lerr == nil {
		// The legend rows carry the fetch time, not the shop's update time:
		// clear it so the report prints no "Cập nhật lúc" for them.
		for i := range prices {
			prices[i].Timestamp = time.Time{}
		}
		log.Printf("kimkhoa source=legend reason=%s chromium=%s", reason, version)
		return prices, nil
	}
	log.Printf("kimkhoa source=none reason=%s chromium=%s", reason, version)
	return nil, fmt.Errorf("Kim Khoa: tierra: %v; legend: %w", terr, lerr)
}
