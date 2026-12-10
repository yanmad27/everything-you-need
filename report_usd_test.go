package main

import (
	"math"
	"regexp"
	"strings"
	"sync"
	"testing"

	pricetracker "everything-you-need/m/services/price-tracker"
)

func TestFormatUSD(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{0.00001234, "$0.00001234"}, {0.4321, "$0.4321"}, {598, "$598.00"}, {598.5, "$598.50"},
		{999.995, "$1,000"}, {1000, "$1,000"}, {1845, "$1,845"}, {60809, "$60,809"},
		{1234567, "$1,234,567"}, {1e9, "$1,000,000,000"}, {0.99996, "$1.00"}, {1, "$1.00"},
		{0, "–"}, {-5, "–"}, {math.NaN(), "–"}, {math.Inf(1), "–"}, {math.Inf(-1), "–"},
	}
	for _, c := range cases {
		if got := formatUSD(c.in); got != c.want {
			t.Errorf("formatUSD(%v)=%q want %q", c.in, got, c.want)
		}
	}
	thousandsDot := regexp.MustCompile(`\d\.\d{3}(\D|$)`)
	for _, v := range []float64{1000, 1845, 60809, 1234567, 1e9, 12345.6} {
		if s := formatUSD(v); thousandsDot.MatchString(s) {
			t.Errorf("%q uses '.' as thousands separator", s)
		}
	}
}

func TestConcurrentRendersIdentical(t *testing.T) {
	d := sampleReportData(26500, imgFG(20, "Extreme Fear"))
	want, err := renderReportPNG(d)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	out := make([][]byte, 8)
	for i := range out {
		wg.Add(1)
		go func() {
			defer wg.Done()
			dd := d
			if i%2 == 1 {
				dd = sampleAlertData()
			}
			out[i], _ = renderReportPNG(dd)
		}()
	}
	wg.Wait()
	alert, _ := renderReportPNG(sampleAlertData())
	for i, b := range out {
		w := want
		if i%2 == 1 {
			w = alert
		}
		if string(b) != string(w) {
			t.Fatalf("render %d differs under concurrency", i)
		}
	}
}

func TestCryptoLabelSameShape(t *testing.T) {
	p, _ := productionFixture()
	want := map[string][2]string{"Bitcoin": {"BTC", "Bitcoin"}, "Ethereum": {"ETH", "Ethereum"}, "BNB": {"BNB", ""}}
	for _, pr := range p["CoinGecko"] {
		tk, name := cryptoLabel(pr)
		if w := want[pr.Type]; tk != w[0] || name != w[1] {
			t.Errorf("%s: got (%q,%q) want %v", pr.Type, tk, name, w)
		}
	}
	tk, name := cryptoLabel(pricetracker.Price{Type: "Pepe BNB", Unit: "PEPE"})
	if tk != "PEPE" || name != "Pepe BNB" {
		t.Errorf("got %q %q", tk, name)
	}
}

func TestLongNameShownInFull(t *testing.T) {
	if err := loadFonts(); err != nil {
		t.Fatal(err)
	}
	raw := "VÀNG MIẾNG SJC 999.9 LOẠI ĐẶC BIỆT PHÁT LỘC TÀI LỘC (HÀNG ĐẶT TRƯỚC)"
	name := imgDisplayName(raw)
	renderMu.Lock()
	lines := wrapName(name, face(wRegular, 14), 140, maxNameLines)
	renderMu.Unlock()
	if got := strings.Join(lines, " "); got != name || strings.Contains(got, "…") || len(lines) > 4 {
		t.Fatalf("name not shown in full: %q (lines=%d) want %q", got, len(lines), name)
	}
}

func TestCryptoChangeMissingIsDash(t *testing.T) {
	var nan = math.NaN()
	for _, p := range []pricetracker.Price{{}, {Change24h: &nan}} {
		if s, _ := cryptoChange(p); s != "–" {
			t.Errorf("got %q", s)
		}
	}
	zero := 0.0
	if s, _ := cryptoChange(pricetracker.Price{Change24h: &zero}); s != "0.0%" {
		t.Errorf("zero should be 0.0%%, got %q", s)
	}
	up, down := 2.1, -1.3
	if s, c := cryptoChange(pricetracker.Price{Change24h: &up}); s != "+2.1%" || c != colUp {
		t.Error("up")
	}
	if s, c := cryptoChange(pricetracker.Price{Change24h: &down}); s != "-1.3%" || c != colDown {
		t.Error("down")
	}
}

func TestTextFallbackIgnoresChange24h(t *testing.T) {
	p, c := productionFixture()
	a := stripTime(generatePriceNotificationVND(p, c, nil, "", 26500))
	withChange24h(p)
	b := stripTime(generatePriceNotificationVND(p, c, nil, "", 26500))
	if a != b {
		t.Fatal("text report changed when Change24h is set")
	}
}
