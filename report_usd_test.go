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
	_, _, _, _, nameW := goldCols(alertMetrics, 420, 0, 0)
	if nameW != 130 {
		t.Fatalf("production name column width = %v, want 130", nameW)
	}
	names := []string{
		"VÀNG MIẾNG SJC 999.9 LOẠI ĐẶC BIỆT PHÁT LỘC TÀI LỘC (HÀNG ĐẶT TRƯỚC)",
		"VÀNG MIẾNG SJC 999.9 LOẠI ĐẶC BIỆT PHÁT LỘC TÀI LỘC HÀNG ĐẶT TRƯỚC GIAO NGAY TẠI QUẦY HÀ NỘI VÀ TP HỒ CHÍ MINH KHÔNG QUA TRUNG GIAN " + strings.Repeat("Z", 40),
	}
	for _, raw := range names {
		name := imgDisplayName(raw)
		renderMu.Lock()
		lines := wrapName(name, face(wRegular, 14), nameW)
		for _, l := range lines {
			if w := textW(face(wRegular, 14), l); w > nameW+0.01 {
				t.Errorf("line %q is %.1f wide > %.1f", l, w, nameW)
			}
		}
		renderMu.Unlock()
		got := strings.Join(lines, "")
		if strings.ReplaceAll(got, " ", "") != strings.ReplaceAll(name, " ", "") || strings.Contains(got, "…") {
			t.Fatalf("name truncated: %q vs %q", got, name)
		}
		for _, word := range strings.Fields(name) {
			if !strings.Contains(strings.Join(lines, " "), word) && len([]rune(word)) < 12 {
				t.Errorf("word %q missing", word)
			}
		}
	}
	// the card grows to fit: more lines → taller image
	short, long := sampleReportData(26500, nil), sampleReportData(26500, nil)
	long.Gold["Doji"] = append(append([]pricetracker.Price{}, long.Gold["Doji"]...), pricetracker.Price{Type: names[1], BuyPrice: 1, SellPrice: 1, Unit: "nghìn/chỉ", Currency: "VND"})
	cardH := func(d imageData) float64 {
		renderMu.Lock()
		defer renderMu.Unlock()
		for _, it := range buildItems(squareMetrics, 340, d) {
			if it.source == "Doji" {
				return it.h()
			}
		}
		return 0
	}
	if cardH(long) < cardH(short)+50 {
		t.Fatal("long name row did not grow the card")
	}
	if _, err := renderReportPNG(long); err != nil {
		t.Fatal(err)
	}
}

func TestCryptoNameNeverOverlapsPrice(t *testing.T) {
	if err := loadFonts(); err != nil {
		t.Fatal(err)
	}
	renderMu.Lock()
	defer renderMu.Unlock()
	eU := 220.0 // alert price edge: 420 - 108 - 20 - 52 - 20
	for _, c := range []struct {
		typ, unit string
		price     float64
	}{
		{"Bitcoin", "BTC", 60809}, {"Pepe BNB", "PEPE", 0.00001234},
		{"Wrapped Staked Ethereum Liquid Restaking Token BNB Edition", "WSTETH", 0.000000001234},
		{"Ethereum", "ETH", 1234567.89}, {"BNB", "BNB", 598},
	} {
		L := layoutCryptoRow(alertMetrics, pricetracker.Price{Type: c.typ, Unit: c.unit, BuyPrice: c.price, Currency: "USD"}, eU)
		if L.ticker == "" {
			t.Errorf("%s: empty ticker", c.typ)
		}
		if L.tickerBox.x1 >= L.priceBox.x0 || L.iconBox.intersects(L.tickerBox) || L.iconBox.intersects(L.priceBox) {
			t.Errorf("%s: ticker overlaps price %+v %+v %+v", c.typ, L.iconBox, L.tickerBox, L.priceBox)
		}
		for _, nb := range L.nameBoxes {
			if nb.intersects(L.priceBox) {
				t.Errorf("%s: name box %+v overlaps price box %+v", c.typ, nb, L.priceBox)
			}
			if nb.x1 > eU {
				t.Errorf("%s: name box ends past the price column", c.typ)
			}
		}
		joined := strings.Join(L.name, " ")
		if want := imgDisplayName(c.typ); strings.ToUpper(c.unit) != strings.ToUpper(want) && strings.ReplaceAll(joined, " ", "") != strings.ReplaceAll(want, " ", "") {
			t.Errorf("%s: name truncated: %q", c.typ, joined)
		}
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
