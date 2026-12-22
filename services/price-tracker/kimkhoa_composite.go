package pricetracker

import (
	"fmt"
	"log"
	"time"
)

func logKimKhoa(msg string) { log.Printf("kimkhoa: %s", msg) }

// KimKhoaCompositeSource is the one "Kim Khoa Cam Ranh" source: tierra.vn
// first, then the kimkhoalegend.vn source, then an error (the report shows N/A).
type KimKhoaCompositeSource struct {
	tierra func() ([]Price, string, error)
	legend PriceSource
}

func NewKimKhoaCompositeSource(tierra *TierraSource, legend PriceSource) *KimKhoaCompositeSource {
	return &KimKhoaCompositeSource{tierra: tierra.fetch, legend: legend}
}

func (c *KimKhoaCompositeSource) GetSourceName() string { return KimKhoaSourceName }

// GetPrices logs one greppable line per fetch:
// kimkhoa source=tierra|legend|none reason=<ok|waf_blocked|timeout|parse_error|fetch_error> chromium=<version>
// For source=legend|none the reason is why tierra failed.
func (c *KimKhoaCompositeSource) GetPrices() ([]Price, error) {
	prices, version, terr := c.tierra()
	if terr == nil {
		log.Printf("kimkhoa source=tierra reason=%s chromium=%s", reasonOK, version)
		return prices, nil
	}
	reason := errReason(terr)
	log.Printf("kimkhoa tierra failed: %v", terr)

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
