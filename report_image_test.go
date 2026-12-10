package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	pricetracker "everything-you-need/m/services/price-tracker"
)

var imgTestNow = time.Date(2026, 11, 27, 7, 0, 0, 0, time.FixedZone("UTC+7", 7*3600))

func imgFG(v int, class string) *pricetracker.FearGreed {
	f := fgAt(v, class)
	return &f
}

func sampleReportData(vnd float64, fg *pricetracker.FearGreed) imageData {
	p, c := productionFixture()
	withChange24h(p)
	return newReportImageData(p, c, fg, vnd, imgTestNow)
}

// withChange24h gives BTC and ETH a 24h change and leaves BNB without one.
func withChange24h(p map[string][]pricetracker.Price) {
	v := map[string]float64{"Bitcoin": 2.1, "Ethereum": -1.3}
	for i := range p["CoinGecko"] {
		if x, ok := v[p["CoinGecko"][i].Type]; ok {
			x := x
			p["CoinGecko"][i].Change24h = &x
		}
	}
}

func sampleCryptoWorstData() imageData {
	p, c := productionFixture()
	withChange24h(p)
	x := -7.25
	p["CoinGecko"] = append(p["CoinGecko"], pricetracker.Price{Type: "Wrapped Staked Ethereum Liquid Restaking Token BNB Edition", BuyPrice: 0.000000001234, SellPrice: 0.000000001234, Unit: "WSTETH", Currency: "USD", Change24h: &x})
	delete(p, "Doji")
	delete(p, "Mi Hồng")
	delete(p, pricetracker.KimKhoaSourceName)
	return newReportImageData(p, c, imgFG(81, "Extreme Greed"), 26500, imgTestNow)
}

func sampleLongData() imageData {
	p, c := productionFixture()
	withChange24h(p)
	long := "VÀNG MIẾNG SJC 999.9 LOẠI ĐẶC BIỆT PHÁT LỘC TÀI LỘC (HÀNG ĐẶT TRƯỚC)"
	p["Doji"] = append(p["Doji"], pricetracker.Price{Type: long, BuyPrice: 13010, SellPrice: 13510, Unit: "nghìn/chỉ", Currency: "VND"})
	meme := 12.5
	p["CoinGecko"] = append(p["CoinGecko"], pricetracker.Price{Type: "Pepe BNB", BuyPrice: 0.00001234, SellPrice: 0.00001234, Unit: "PEPE", Currency: "USD", Change24h: &meme})
	return newReportImageData(p, c, imgFG(26, "Fear"), 26500, imgTestNow)
}

func sampleAlertData() imageData {
	p, c := productionFixture()
	for _, s := range []string{"Doji", "Mi Hồng"} {
		for i := range c[s] {
			c[s][i].BuyChange *= 4
			c[s][i].SellChange *= 4
		}
	}
	for src := range c {
		for i := range c[src] {
			for _, pr := range p[src] {
				if pr.Type == c[src][i].Price.Type {
					c[src][i].Price = pr
				}
			}
		}
	}
	kept := goldWatchKept(c)
	return newGoldWatchImageData(kept, c, imgTestNow)
}

func TestWriteSamples(t *testing.T) {
	dir := os.Getenv("SAMPLE_OUT")
	if dir == "" {
		t.Skip("set SAMPLE_OUT to write sample PNGs")
	}
	for name, d := range map[string]imageData{
		"report-vnd.png":          sampleReportData(26500, imgFG(20, "Extreme Fear")),
		"report-no-vnd.png":       sampleReportData(0, imgFG(55, "Greed")),
		"report-greed.png":        sampleReportData(26500, imgFG(82, "Extreme Greed")),
		"gold-watch-alert.png":    sampleAlertData(),
		"report-long-name.png":    sampleLongData(),
		"report-crypto-worst.png": sampleCryptoWorstData(),
	} {
		b, err := renderReportPNG(d)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func decodePNG(t *testing.T, b []byte) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func countNear(img image.Image, want color.RGBA, tol int) int {
	n := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			d := func(a uint32, w uint8) int {
				v := int(a>>8) - int(w)
				if v < 0 {
					v = -v
				}
				return v
			}
			if d(r, want.R) <= tol && d(g, want.G) <= tol && d(bl, want.B) <= tol {
				n++
			}
		}
	}
	return n
}

// Golden hashes pin the exact bytes at 2×. Regenerate deliberately when the
// design changes: go test -run TestImageGolden -v prints the new values.
var goldenHashes = map[string]string{
	"report-vnd":          "7db7f83d4dcea54e6d7747c1273440f0baa98fbe19ad9dfb33f9f28130d0e655",
	"report-no-vnd":       "92a2a220bf3f8637c39b6f71e1d8140898aff8d1723910d43ce1571fb60aa6a3",
	"report-greed":        "ea0864e71aadfc934b253f4882abbdf0d8e00194278011724b96b684d01ab727",
	"report-na-fg":        "dff8cec5c021a7b7cd8209aa49d9e22617ccd4e2093e231fbb0ab14ce5a7f3cb",
	"report-crypto-worst": "fd23da697f52f4e2d86bca529065e689a101d50ad8d7b703a12773e241820256",
	"report-long":         "a02376f1f913f9c900b0c9f7021a1663a049f0e5814d215555fdc9a4335181f9",
	"alert":               "835ef35623a20f88a819ec03e7c5768b7284a74e0e0e3606fb900b6aa27646d8",
}

func goldenCases() map[string]imageData {
	noFG := sampleReportData(26500, nil)
	return map[string]imageData{
		"report-vnd":          sampleReportData(26500, imgFG(20, "Extreme Fear")),
		"report-no-vnd":       sampleReportData(0, imgFG(55, "Greed")),
		"report-greed":        sampleReportData(26500, imgFG(82, "Extreme Greed")),
		"report-na-fg":        noFG,
		"alert":               sampleAlertData(),
		"report-long":         sampleLongData(),
		"report-crypto-worst": sampleCryptoWorstData(),
	}
}

func TestImageGolden(t *testing.T) {
	for name, d := range goldenCases() {
		t.Run(name, func(t *testing.T) {
			b, err := renderReportPNG(d)
			if err != nil {
				t.Fatal(err)
			}
			b2, _ := renderReportPNG(d)
			if !bytes.Equal(b, b2) {
				t.Fatal("render not deterministic")
			}
			img := decodePNG(t, b)
			if bd := img.Bounds(); name == "alert" {
				if bd.Dx() != imgW*imgScale || bd.Dy() != 856 {
					t.Fatalf("alert must stay %dx856, got %v", imgW*imgScale, bd.Size())
				}
			} else if bd.Dx() < 800 || bd.Dy() < 800 {
				t.Fatalf("bad size %v", bd)
			}
			if got := color.RGBAModel.Convert(img.At(0, 0)); got != colBG {
				t.Fatalf("corner %v != bg %v", got, colBG)
			}
			if countNear(img, colUp, 12) < 50 || countNear(img, colDown, 12) < 50 {
				t.Fatalf("expected green and red pixels (up=%d down=%d)", countNear(img, colUp, 12), countNear(img, colDown, 12))
			}
			sum := sha256.Sum256(b)
			got := hex.EncodeToString(sum[:])
			t.Logf("%s sha256=%s size=%v bytes=%d", name, got, img.Bounds().Size(), len(b))
			if want := goldenHashes[name]; got != want {
				t.Fatalf("golden hash mismatch: got %s want %s", got, want)
			}
		})
	}
}

func TestImageExtremeBadge(t *testing.T) {
	count := func(fg *pricetracker.FearGreed, col color.RGBA) int {
		b, err := renderReportPNG(sampleReportData(26500, fg))
		if err != nil {
			t.Fatal(err)
		}
		return countNear(decodePNG(t, b), col, 6)
	}
	midF, midG := count(imgFG(55, "Greed"), colFear), count(imgFG(55, "Greed"), colGreed)
	for _, fg := range []*pricetracker.FearGreed{imgFG(20, "Extreme Fear"), imgFG(25, "Extreme Fear")} {
		if c := count(fg, colFear); c < midF+2000 {
			t.Errorf("F&G %d: fear pixels %d vs neutral %d", fg.Value, c, midF)
		}
	}
	for _, fg := range []*pricetracker.FearGreed{imgFG(75, "Extreme Greed"), imgFG(82, "Extreme Greed")} {
		if c := count(fg, colGreed); c < midG+2000 {
			t.Errorf("F&G %d: greed pixels %d vs neutral %d", fg.Value, c, midG)
		}
	}
	if c := count(imgFG(26, "Fear"), colFear); c > midF+500 {
		t.Errorf("F&G 26 must not be highlighted: %d vs %d", c, midF)
	}
}

func TestImageNoVNDDropsColumn(t *testing.T) {
	with, _ := renderReportPNG(sampleReportData(26500, nil))
	without, _ := renderReportPNG(sampleReportData(0, nil))
	if bytes.Equal(with, without) {
		t.Fatal("VND column should change the image")
	}
	if decodePNG(t, with).Bounds().Dy() <= decodePNG(t, without).Bounds().Dy() {
		t.Fatal("VND note row should make the VND image taller")
	}
}

func TestImageNoData(t *testing.T) {
	if _, err := renderReportPNG(newReportImageData(nil, nil, nil, 0, imgTestNow)); err == nil {
		t.Fatal("expected error for empty data")
	}
}

func BenchmarkRenderReport(b *testing.B) {
	d := sampleReportData(26500, imgFG(20, "Extreme Fear"))
	for i := 0; i < b.N; i++ {
		if _, err := renderReportPNG(d); err != nil {
			b.Fatal(err)
		}
	}
}
