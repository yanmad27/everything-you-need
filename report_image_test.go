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
	return newReportImageData(p, c, fg, vnd, imgTestNow)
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
		"report-vnd.png":       sampleReportData(26500, imgFG(20, "Extreme Fear")),
		"report-no-vnd.png":    sampleReportData(0, imgFG(55, "Greed")),
		"report-greed.png":     sampleReportData(26500, imgFG(82, "Extreme Greed")),
		"gold-watch-alert.png": sampleAlertData(),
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
	"report-vnd":    "48bd1d26415d25361958ffa56a1290cbd6af0a45631f4d447a51a8f11c365728",
	"report-no-vnd": "6854a61f4779c6dd8e697ff11f060665a34773756d4086875413b91bc74205a1",
	"report-greed":  "def0191f0ddd10cdfdc50fdeb4f66cf6287d2bc25ff593b012580e4f6ac8e638",
	"report-na-fg":  "c9e231cf2dd41f5fa7dade8461756e22a410c42a1a5bd92ea0c563e216aa89dc",
	"alert":         "aceb3820141979de0a6a87027605e884fe95c0be82de7525f489dd7c17f11b25",
}

func goldenCases() map[string]imageData {
	noFG := sampleReportData(26500, nil)
	return map[string]imageData{
		"report-vnd":    sampleReportData(26500, imgFG(20, "Extreme Fear")),
		"report-no-vnd": sampleReportData(0, imgFG(55, "Greed")),
		"report-greed":  sampleReportData(26500, imgFG(82, "Extreme Greed")),
		"report-na-fg":  noFG,
		"alert":         sampleAlertData(),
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
			if img.Bounds().Dx() != imgW*imgScale || img.Bounds().Dy() < 600 {
				t.Fatalf("bad size %v", img.Bounds())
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
	count := func(fg *pricetracker.FearGreed) int {
		b, err := renderReportPNG(sampleReportData(26500, fg))
		if err != nil {
			t.Fatal(err)
		}
		return countNear(decodePNG(t, b), colAccent, 6)
	}
	mid := count(imgFG(55, "Greed"))
	for _, fg := range []*pricetracker.FearGreed{imgFG(20, "Extreme Fear"), imgFG(25, "Extreme Fear"), imgFG(75, "Extreme Greed"), imgFG(82, "Extreme Greed")} {
		if c := count(fg); c < mid+2000 {
			t.Errorf("F&G %d: accent pixels %d not clearly above neutral %d", fg.Value, c, mid)
		}
	}
	if c := count(imgFG(26, "Fear")); c > mid+500 {
		t.Errorf("F&G 26 should not be highlighted: %d vs %d", c, mid)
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
