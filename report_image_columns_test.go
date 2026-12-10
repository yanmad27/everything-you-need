package main

import (
	"fmt"
	"image/color"
	"math"
	"strings"
	"testing"

	pricetracker "everything-you-need/m/services/price-tracker"
)

func planFor(t *testing.T, d imageData) plan {
	t.Helper()
	if err := loadFonts(); err != nil {
		t.Fatal(err)
	}
	renderMu.Lock()
	defer renderMu.Unlock()
	return planLayout(d)
}

func variantCases() map[string]imageData {
	cryptoOnly := sampleReportData(26500, imgFG(55, "Greed"))
	cryptoOnly.Gold = map[string][]pricetracker.Price{}
	goldOnly := sampleReportData(26500, nil)
	goldOnly.Crypto, goldOnly.FG = map[string][]pricetracker.Price{}, nil
	oneNA := sampleReportData(26500, imgFG(30, "Fear"))
	oneNA.Gold["Doji"] = nil
	huge := sampleReportData(26500, imgFG(30, "Fear"))
	for i := 0; i < 24; i++ {
		huge.Gold["Doji"] = append(huge.Gold["Doji"], pricetracker.Price{Type: fmt.Sprintf("VÀNG MIẾNG SJC LOẠI %d", i), BuyPrice: float64(10000 + i), SellPrice: float64(10500 + i), Unit: "nghìn/chỉ", Currency: "VND"})
	}
	single := sampleReportData(0, nil)
	single.Crypto, single.FG = map[string][]pricetracker.Price{}, nil
	single.Gold = map[string][]pricetracker.Price{"Doji": nil}
	for i := 0; i < 60; i++ {
		single.Gold["Doji"] = append(single.Gold["Doji"], pricetracker.Price{Type: fmt.Sprintf("VÀNG MIẾNG SJC LOẠI %d", i), BuyPrice: float64(10000 + i), SellPrice: float64(10500 + i), Unit: "nghìn/chỉ", Currency: "VND"})
	}
	noFG := sampleReportData(26500, nil)
	noFG.FG = nil
	return map[string]imageData{
		"production":  sampleReportData(26500, imgFG(20, "Extreme Fear")),
		"long-names":  sampleLongData(),
		"no-vnd":      sampleReportData(0, imgFG(55, "Greed")),
		"no-fg":       noFG,
		"crypto":      cryptoOnly,
		"gold":        goldOnly,
		"one-na":      oneNA,
		"uneven":      huge,
		"huge-single": single,
		"worst":       sampleCryptoWorstData(),
		"greed":       sampleReportData(26500, imgFG(82, "Extreme Greed")),
	}
}

func expectedRows(d imageData) (rows int, sources []string) {
	for _, src := range sortedKeys(d.Gold) {
		sources = append(sources, src)
		for _, g := range goldGroups(src, d.Gold[src]) {
			rows += len(g.rows)
		}
	}
	for _, src := range sortedKeys(d.Crypto) {
		sources = append(sources, src)
		for _, p := range d.Crypto[src] {
			if showCrypto(p) {
				rows++
			}
		}
	}
	if d.FG != nil {
		sources = append(sources, "Fear & Greed")
	}
	return
}

func TestColumnLayoutVariants(t *testing.T) {
	for name, d := range variantCases() {
		t.Run(name, func(t *testing.T) {
			pl := planFor(t, d)
			wantRows, wantSrc := expectedRows(d)
			gotRows, gotSrc := 0, []string{}
			type box struct {
				r    rectF
				what string
			}
			var boxes []box
			top := pl.m.margin + pl.header.h
			for ci, col := range pl.columns {
				y := top
				for _, it := range col {
					gotSrc = append(gotSrc, it.source)
					for _, b := range it.blocks {
						gotRows += b.rows
						boxes = append(boxes, box{rectF{pl.colX(ci), y, pl.colX(ci) + pl.cw, y + b.h - pl.m.gap}, it.source})
						y += b.h
					}
				}
				if math.Abs(y-top-pl.colHeights[ci]) > 1e-6 {
					t.Fatalf("column %d height %v != %v", ci, y-top, pl.colHeights[ci])
				}
			}
			if gotRows != wantRows {
				t.Fatalf("rows shown %d, want %d", gotRows, wantRows)
			}
			if strings.Join(sortedStrings(gotSrc), "|") != strings.Join(sortedStrings(wantSrc), "|") {
				t.Fatalf("sources %v, want %v", gotSrc, wantSrc)
			}
			footerTop := top + maxF(pl.colHeights)
			for i, a := range boxes {
				if a.r.x0 < pl.m.margin-1e-9 || a.r.x1 > pl.W-pl.m.margin+1e-9 || a.r.y0 < top || a.r.y1 > footerTop || a.r.y1 > pl.H-pl.m.margin-pl.footer.h {
					t.Errorf("%s box %+v outside canvas %vx%v", a.what, a.r, pl.W, pl.H)
				}
				for _, b := range boxes[i+1:] {
					if a.r.intersects(b.r) {
						t.Errorf("%s overlaps %s: %+v %+v", a.what, b.what, a.r, b.r)
					}
				}
			}
			if pl.W-2*pl.m.margin < pl.header.h {
				t.Errorf("header does not fit")
			}

			b, err := renderReportPNG(d)
			if err != nil {
				t.Fatal(err)
			}
			img := decodePNG(t, b)
			if img.Bounds().Dx() != int(math.Round(pl.W*imgScale)) || img.Bounds().Dy() != int(math.Ceil(pl.H*imgScale)) {
				t.Fatalf("image %v vs plan %vx%v", img.Bounds().Size(), pl.W, pl.H)
			}
			frame := 6
			bd := img.Bounds()
			for x := bd.Min.X; x < bd.Max.X; x++ {
				for _, y := range []int{0, frame - 1, bd.Max.Y - 1, bd.Max.Y - frame} {
					if got := rgbaOf(img.At(x, y)); got != colBG {
						t.Fatalf("clipped content at %d,%d: %v", x, y, got)
					}
				}
			}
			for y := bd.Min.Y; y < bd.Max.Y; y++ {
				for _, x := range []int{0, frame - 1, bd.Max.X - 1, bd.Max.X - frame} {
					if got := rgbaOf(img.At(x, y)); got != colBG {
						t.Fatalf("clipped content at %d,%d: %v", x, y, got)
					}
				}
			}
			if name != "huge-single" && name != "worst" && !pl.aspectOK {
				t.Errorf("not near-square: %vx%v (%d cols, card %v)", pl.W, pl.H, pl.cols, pl.cw)
			}
			t.Logf("%s: %dx%d px, %d cols, card %.0f, heights %v, aspectOK=%v", name, bd.Dx(), bd.Dy(), pl.cols, pl.cw, pl.colHeights, pl.aspectOK)
		})
	}
}

func sortedStrings(s []string) []string {
	o := append([]string{}, s...)
	for i := range o {
		for j := i + 1; j < len(o); j++ {
			if o[j] < o[i] {
				o[i], o[j] = o[j], o[i]
			}
		}
	}
	return o
}

func TestAspectRuleDegradesGracefully(t *testing.T) {
	d := variantCases()["huge-single"]
	pl := planFor(t, d)
	if pl.aspectOK || pl.cols != 1 {
		t.Fatalf("one huge source should degrade to a tall single column: %+v", pl.colHeights)
	}
	renderMu.Lock()
	defer renderMu.Unlock()
	for cols := 1; cols <= maxCols; cols++ {
		for cw := minCardW; cw <= maxCardW; cw += stepCardW {
			if o := makePlan(d, squareMetrics, cols, cw); o.side() < pl.side()-1e-9 {
				t.Fatalf("plan side %.0f but %d cols @%.0f has %.0f", pl.side(), cols, cw, o.side())
			}
		}
	}
}

func TestProductionColumnsBalanced(t *testing.T) {
	pl := planFor(t, variantCases()["production"])
	if pl.cols != 2 {
		t.Fatalf("production report should use 2 columns, got %d", pl.cols)
	}
	lo, hi := math.Min(pl.colHeights[0], pl.colHeights[1]), math.Max(pl.colHeights[0], pl.colHeights[1])
	if lo/hi < 0.9 {
		t.Fatalf("columns unbalanced: %v", pl.colHeights)
	}
	if !pl.aspectOK || pl.W > 760 {
		t.Fatalf("production canvas %vx%v not compact near-square", pl.W, pl.H)
	}
	if pl.body() < 7 {
		t.Fatalf("body px at Desktop %.2f too small", pl.body())
	}
}

func (p plan) body() float64 { return 28 * 430 / (p.side() * imgScale) }

func TestPartition(t *testing.T) {
	cases := []struct {
		hs   []float64
		k    int
		want []int
	}{
		{[]float64{100, 100, 100, 100}, 2, []int{0, 0, 1, 1}},
		{[]float64{500, 50, 50, 50, 50}, 2, []int{0, 1, 1, 1, 1}},
		{[]float64{80, 300, 120, 100}, 2, []int{0, 1, 0, 0}},
		{[]float64{10, 10, 10}, 1, []int{0, 0, 0}},
	}
	for _, c := range cases {
		got := partition(c.hs, c.k)
		if fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("partition(%v,%d)=%v want %v", c.hs, c.k, got, c.want)
		}
		if fmt.Sprint(partition(c.hs, c.k)) != fmt.Sprint(got) {
			t.Error("not deterministic")
		}
	}
	many := make([]float64, 15)
	for i := range many {
		many[i] = float64(10 + i)
	}
	sums := make([]float64, 3)
	for i, c := range partition(many, 3) {
		sums[c] += many[i]
	}
	if maxF(sums)-math.Min(sums[0], math.Min(sums[1], sums[2])) > 30 {
		t.Errorf("greedy fallback unbalanced: %v", sums)
	}
}

func TestChosenWidthGeometry(t *testing.T) {
	for name, d := range variantCases() {
		t.Run(name, func(t *testing.T) {
			pl := planFor(t, d)
			if pl.bad {
				t.Fatalf("plan at card %v has colliding geometry", pl.cw)
			}
			renderMu.Lock()
			defer renderMu.Unlock()
			m, cwc := pl.m, pl.cw-2*pl.m.pad
			for src, ps := range d.Gold {
				idx := changeIndex(d.Changes, src)
				for _, g := range goldGroups(src, ps) {
					wp, wc := goldColWidths(g, idx)
					eDS, eDB, eS, eB, nameW := goldCols(m, cwc, wp, wc)
					if nameW < minNameW || eB-wp < nameW || eS-wp < eB+m.goldGap-1e-9 || eDB-wc < eS+m.goldGap-1e-9 || eDS-wc < eDB+m.goldGap-1e-9 {
						t.Errorf("%s: gold columns collide: %v %v %v %v name %v", src, eDS, eDB, eS, eB, nameW)
					}
					for i, n := range g.names {
						lines := wrapName(n, face(wRegular, 14), nameW)
						if strings.ReplaceAll(strings.Join(lines, ""), " ", "") != strings.ReplaceAll(n, " ", "") {
							t.Errorf("%s: name %d truncated: %q", src, i, lines)
						}
						for _, l := range lines {
							if textW(face(wRegular, 14), l) > nameW+0.01 {
								t.Errorf("%s: line %q wider than %v", src, l, nameW)
							}
						}
					}
				}
			}
			for _, ps := range d.Crypto {
				showVND := false
				for _, p := range ps {
					showVND = showVND || (d.VNDRate > 0 && p.Currency == "USD" && p.BuyPrice*d.VNDRate >= 1)
				}
				eU := cryptoPriceEdge(m, cwc, showVND)
				for _, p := range ps {
					if !showCrypto(p) {
						continue
					}
					L := layoutCryptoRow(m, p, eU)
					if L.off == 0 || L.tickerBox.x1 >= L.priceBox.x0 || L.iconBox.intersects(L.tickerBox) || L.iconBox.intersects(L.priceBox) {
						t.Errorf("%s: ticker/icon crowds price", p.Type)
					}
					for _, nb := range L.nameBoxes {
						if nb.intersects(L.priceBox) || nb.x1 > eU {
							t.Errorf("%s: name %+v hits price %+v", p.Type, nb, L.priceBox)
						}
					}
					if want := imgDisplayName(p.Type); !strings.EqualFold(L.ticker, want) && strings.ReplaceAll(strings.Join(L.name, ""), " ", "") != strings.ReplaceAll(want, " ", "") {
						t.Errorf("%s: crypto name truncated: %q", p.Type, L.name)
					}
				}
			}
			if d.FG != nil && fgGeom(*d.FG, cwc).collides(cwc) {
				t.Error("F&G text collides")
			}
		})
	}
}

func TestSquareMetricsAreCompatibleWithMinimums(t *testing.T) {
	if squareMetrics.cryptoVNDW < 100 {
		t.Fatal("VND column narrower than its widest value")
	}
}

func rgbaOf(c color.Color) color.RGBA { return color.RGBAModel.Convert(c).(color.RGBA) }
