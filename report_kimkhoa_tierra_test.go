package main

import (
	"bytes"
	"image"
	_ "image/png"
	"os"
	"strings"
	"testing"
	"time"

	pricetracker "everything-you-need/m/services/price-tracker"
)

func tierraRows(ts time.Time) []pricetracker.Price {
	row := func(name string, buy, sell float64) pricetracker.Price {
		return pricetracker.Price{Type: name, BuyPrice: buy, SellPrice: sell, Unit: "nghìn/chỉ", Currency: "VND", Source: pricetracker.KimKhoaSourceName, Timestamp: ts}
	}
	return []pricetracker.Price{
		row("VÀNG NHẪN 9999 1 CHỈ, 2 CHỈ, 5 CHỈ", 13030, 13430),
		row("VÀNG NHẪN 9999 0.5 CHỈ, 0.3 CHỈ", 13030, 13440),
		row("VÀNG NỮ TRANG 9999", 12980, 13380),
		row("VÀNG NỮ TRANG 99", 12547.525, 13247.525),
		row("VÀNG 18K (VÀNG 750)", 9071.004, 10051.004),
		row("VÀNG 14K (VÀNG 585)", 6836.32, 7816.32),
		row("VÀNG 10K (VÀNG 416)", 4615.018, 5595.018),
	}
}

func TestKimKhoaTierraRowsAndUpdateTime(t *testing.T) {
	ts := time.Date(2026, 12, 22, 13, 55, 0, 0, time.FixedZone("ICT", 7*3600))
	prices := map[string][]pricetracker.Price{pricetracker.KimKhoaSourceName: tierraRows(ts)}

	msg := generatePriceNotification(prices, nil, nil)
	t.Log("\n" + msg)
	for _, want := range []string{"Kim Khoa · nghìn/chỉ", "Nhẫn 1-5", "Nhẫn 0.3-0.5", "NT 9999", "NT 99", "18K", "14K", "10K", "13.030", "13.430", "13.440", "12.980", "12.547,525"[:0] + "12.548", "9.071", "4.615", "Cập nhật lúc 13:55 22/12/2026"} {
		if !strings.Contains(msg, want) {
			t.Errorf("text missing %q\n%s", want, msg)
		}
	}

	// zero timestamp (legend fallback in older data / tests): no time line
	prices[pricetracker.KimKhoaSourceName] = tierraRows(time.Time{})
	if m := generatePriceNotification(prices, nil, nil); strings.Contains(m, "Cập nhật") {
		t.Errorf("time line without a timestamp\n%s", m)
	}

	// the other sections never get a time line
	other := map[string][]pricetracker.Price{"Doji": {{Type: "VÀNG MIẾNG SJC", BuyPrice: 1, SellPrice: 2, Currency: "VND", Timestamp: ts}}}
	if m := generatePriceNotification(other, nil, nil); strings.Contains(m, "Cập nhật") {
		t.Errorf("time line outside Kim Khoa\n%s", m)
	}

	// image renders with the time in the Kim Khoa card
	prices[pricetracker.KimKhoaSourceName] = tierraRows(ts)
	png, err := renderReportPNG(newReportImageData(prices, nil, nil, 0, ts))
	if err != nil || len(png) == 0 {
		t.Fatalf("image: %v", err)
	}
}

// kimKhoaLegendRows are fallback rows: legend payload names, no update time.
func kimKhoaLegendRows() []pricetracker.Price { return kimKhoaFixture() }

// TestKimKhoaReportPNG renders the full report with the tierra rows and with
// the legend fallback, checks Telegram's sendPhoto limits (width+height <=
// 10000, aspect <= 20) and, with KK_PNG_DIR set, writes both PNGs there.
func TestKimKhoaReportPNG(t *testing.T) {
	ts := time.Date(2026, 12, 22, 13, 55, 0, 0, time.FixedZone("ICT", 7*3600))
	for name, rows := range map[string][]pricetracker.Price{"tierra": tierraRows(ts), "legend": kimKhoaLegendRows()} {
		d := sampleReportData(26500, nil)
		d.Gold[pricetracker.KimKhoaSourceName] = rows
		png, err := renderReportPNG(d)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		cfg, err := pngConfig(png)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Width+cfg.Height > 10000 || cfg.Height > 20*cfg.Width {
			t.Errorf("%s: %dx%d breaks sendPhoto limits", name, cfg.Width, cfg.Height)
		}
		t.Logf("%s: %dx%d, %d bytes", name, cfg.Width, cfg.Height, len(png))
		if dir := os.Getenv("KK_PNG_DIR"); dir != "" {
			if err := os.WriteFile(dir+"/kk-report-"+name+".png", png, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func pngConfig(b []byte) (image.Config, error) {
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	return c, err
}
