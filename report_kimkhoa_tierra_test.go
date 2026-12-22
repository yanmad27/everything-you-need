package main

import (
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
		row("VÀNG 18K (VÀNG 750)", 9071.004, 10051.004),
	}
}

func TestKimKhoaTierraRowsAndUpdateTime(t *testing.T) {
	ts := time.Date(2026, 12, 22, 13, 55, 0, 0, time.FixedZone("ICT", 7*3600))
	prices := map[string][]pricetracker.Price{pricetracker.KimKhoaSourceName: tierraRows(ts)}

	msg := generatePriceNotification(prices, nil, nil)
	t.Log("\n" + msg)
	for _, want := range []string{"Kim Khoa · nghìn/chỉ", "13.030", "13.430", "13.440", "Cập nhật lúc 13:55 22/12/2026"} {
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
