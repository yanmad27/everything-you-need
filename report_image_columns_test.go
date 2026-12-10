package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"reflect"
	"sort"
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
	pl, err := planLayout(d)
	if err != nil {
		t.Fatal(err)
	}
	return pl
}

func rgbaOf(c color.Color) color.RGBA { return color.RGBAModel.Convert(c).(color.RGBA) }

func manyGold(n int) []pricetracker.Price {
	var out []pricetracker.Price
	for i := 0; i < n; i++ {
		out = append(out, pricetracker.Price{Type: fmt.Sprintf("VÀNG MIẾNG SJC LOẠI %d", i), BuyPrice: float64(10000 + i), SellPrice: float64(10500 + i), Unit: "nghìn/chỉ", Currency: "VND"})
	}
	return out
}

func variantCases() map[string]imageData {
	cryptoOnly := sampleReportData(26500, imgFG(55, "Greed"))
	cryptoOnly.Gold = map[string][]pricetracker.Price{}
	goldOnly := sampleReportData(26500, nil)
	goldOnly.Crypto, goldOnly.FG = map[string][]pricetracker.Price{}, nil
	oneNA := sampleReportData(26500, imgFG(30, "Fear"))
	oneNA.Gold["Doji"] = nil
	uneven := sampleReportData(26500, imgFG(30, "Fear"))
	uneven.Gold["Doji"] = append(uneven.Gold["Doji"], manyGold(24)...)
	single := sampleReportData(0, nil)
	single.Crypto, single.FG = map[string][]pricetracker.Price{}, nil
	single.Gold = map[string][]pricetracker.Price{"Doji": manyGold(60)}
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
		"uneven":      uneven,
		"worst":       sampleCryptoWorstData(),
		"greed":       sampleReportData(26500, imgFG(82, "Extreme Greed")),
		"huge-single": single,
	}
}

type cardRect struct {
	r      rectF
	source string
	n      int // block index inside its item
}

func planCards(pl plan) []cardRect {
	var out []cardRect
	top := pl.m.margin + pl.header.h
	for ci, col := range pl.columns {
		y := top
		for _, it := range col {
			for bi, b := range it.blocks {
				out = append(out, cardRect{rectF{pl.colX(ci), y, pl.colX(ci) + pl.cw, y + b.h - pl.m.gap}, it.source, bi})
				y += b.h
			}
		}
	}
	if pl.tail != nil {
		y := top + maxF(pl.colHeights)
		out = append(out, cardRect{rectF{pl.m.margin, y, pl.W - pl.m.margin, y + pl.tail.blocks[0].h - pl.m.gap}, pl.tail.source, 0})
	}
	return out
}

// readingOrder lists the sources in reading order: each column top to bottom,
// then the full-width tail.
func readingOrder(pl plan) []string {
	var out []string
	for _, col := range pl.columns {
		for _, it := range col {
			out = append(out, it.source)
		}
	}
	if pl.tail != nil {
		out = append(out, pl.tail.source)
	}
	return out
}

func (a rectF) inside(b rectF) bool {
	const e = 1e-6
	return a.x0 >= b.x0-e && a.x1 <= b.x1+e && a.y0 >= b.y0-e && a.y1 <= b.y1+e
}

// drawTraced renders the plan and returns the image and every drawn text box.
func drawTraced(pl plan) (*image.RGBA, []tbox) {
	img := image.NewRGBA(image.Rect(0, 0, int(math.Round(pl.W*imgScale)), int(math.Ceil(pl.H*imgScale))))
	var tb []tbox
	cv := &canvas{img: img, trace: &tb}
	cv.rect(0, 0, pl.W, pl.H, colBG)
	pl.draw(cv)
	return img, tb
}

// checkPlan asserts the plan is valid and every drawn text box sits inside its
// card (or the header/footer band) without touching another text box.
func checkPlan(t *testing.T, d imageData, pl plan) []tbox {
	t.Helper()
	renderMu.Lock()
	defer renderMu.Unlock()
	if pl.bad {
		t.Fatalf("plan at card %v is flagged bad", pl.cw)
	}
	cards := planCards(pl)
	top := pl.m.margin + pl.header.h
	footTop := pl.footerTop()
	_, tb := drawTraced(pl)
	if !headerFits(d, pl.W-2*pl.m.margin) || !footerFits(d, pl.W-2*pl.m.margin) {
		t.Errorf("header/footer text does not fit width %v", pl.W)
	}
	for i, a := range cards {
		if !a.r.inside(rectF{pl.m.margin, top, pl.W - pl.m.margin, footTop}) {
			t.Errorf("card %s outside canvas: %+v", a.source, a.r)
		}
		for _, b := range cards[i+1:] {
			if a.r.intersects(b.r) {
				t.Errorf("cards %s and %s overlap: %+v %+v", a.source, b.source, a.r, b.r)
			}
		}
	}
	for i, a := range tb {
		ok := a.r.inside(rectF{pl.m.margin, pl.m.margin, pl.W - pl.m.margin, top}) || a.r.inside(rectF{pl.m.margin, footTop, pl.W - pl.m.margin, pl.H})
		for _, c := range cards {
			ok = ok || a.r.inside(c.r)
		}
		if !ok {
			t.Errorf("text %q %+v is not inside a card, the header or the footer", a.s, a.r)
		}
		for _, b := range tb[i+1:] {
			if a.r.intersects(b.r) {
				t.Errorf("text %q %+v overlaps %q %+v", a.s, a.r, b.s, b.r)
			}
		}
	}
	return tb
}

func expectedTitles(pl plan, d imageData) map[string][]string {
	out := map[string][]string{}
	for _, src := range sortedKeys(d.Gold) {
		groups := goldGroups(src, d.Gold[src])
		if len(groups) == 0 {
			out[src] = []string{cleanName(src)}
			continue
		}
		title := cleanName(src)
		if a, ok := tableSourceAlias[src]; ok {
			title = a
		}
		for range groups {
			out[src] = append(out[src], title)
		}
	}
	for _, src := range sortedKeys(d.Crypto) {
		out[src] = []string{cleanName(src)}
	}
	return out
}

func TestColumnLayoutVariants(t *testing.T) {
	for name, d := range variantCases() {
		t.Run(name, func(t *testing.T) {
			pl := planFor(t, d)
			tb := checkPlan(t, d, pl)
			renderMu.Lock()
			defer renderMu.Unlock()
			cards := planCards(pl)
			inCard := func(c cardRect, b tbox) bool { return b.r.inside(c.r) }
			m, cwc := pl.m, pl.cw-2*pl.m.pad
			titles := expectedTitles(pl, d)
			gotTitles := map[string][]string{}
			for _, c := range cards {
				for _, b := range tb {
					if inCard(c, b) && (b.f == face(wBold, 17) || b.f == face(wBold, 16)) {
						gotTitles[c.source] = append(gotTitles[c.source], b.s)
					}
				}
			}
			for src, want := range titles {
				if !reflect.DeepEqual(gotTitles[src], want) {
					t.Errorf("titles of %s: got %v want %v", src, gotTitles[src], want)
				}
			}
			if d.FG != nil {
				n := 0
				for _, b := range tb {
					if b.s == "Fear & Greed Index" {
						n++
					}
				}
				if n != 1 {
					t.Errorf("Fear & Greed label drawn %d times", n)
				}
			}
			for _, src := range sortedKeys(d.Gold) {
				idx := changeIndex(d.Changes, src)
				var want []rowTuple
				for _, g := range goldGroups(src, d.Gold[src]) {
					wp, wc := goldColWidths(g, idx)
					_, _, _, _, nameW := goldCols(m, cwc, wp, wc)
					for i, p := range g.rows {
						ch, known := idx[p.Type]
						bc, _ := changeText(ch.BuyChange, known)
						sc, _ := changeText(ch.SellChange, known)
						want = append(want, rowTuple{src, nospace(wrapName(g.names[i], face(wRegular, 14), nameW)), []string{formatPrice(p.BuyPrice), formatPrice(p.SellPrice), bc, sc}})
					}
				}
				var got []rowTuple
				for _, c := range cards {
					if c.source == src {
						got = append(got, goldTuples(src, tb, c)...)
					}
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%s: rows drawn\n%v\nwant\n%v", src, got, want)
				}
			}
			for _, src := range sortedKeys(d.Crypto) {
				var rows []pricetracker.Price
				for _, p := range d.Crypto[src] {
					if showCrypto(p) {
						rows = append(rows, p)
					}
				}
				showVND := false
				for _, p := range rows {
					showVND = showVND || cryptoVND(d, p) != ""
				}
				var want []rowTuple
				for _, p := range rows {
					tk, name := cryptoLabel(p)
					chg, _ := cryptoChange(p)
					vals := []string{formatUSD(p.BuyPrice), chg}
					if showVND {
						v := cryptoVND(d, p)
						if v == "" {
							v = "–"
						}
						vals = append(vals, v)
					}
					want = append(want, rowTuple{src + "/" + tk, nospace([]string{name}), vals})
				}
				var got []rowTuple
				for _, c := range cards {
					if c.source == src {
						got = append(got, cryptoTuples(src, tb, c)...)
					}
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%s: rows drawn\n%v\nwant\n%v", src, got, want)
				}
			}

			img, _ := drawTraced(pl)
			bd, frame := img.Bounds(), 6
			for y := bd.Min.Y; y < bd.Max.Y; y++ {
				for x := bd.Min.X; x < bd.Max.X; x++ {
					if x >= frame && x < bd.Max.X-frame && y >= frame && y < bd.Max.Y-frame {
						x = bd.Max.X - frame - 1 // jump over the interior: only border pixels are scanned
						continue
					}
					if rgbaOf(img.At(x, y)) != colBG {
						t.Fatalf("content in the %d px edge frame at %d,%d: %v", frame, x, y, rgbaOf(img.At(x, y)))
					}
				}
			}
			if !pl.withinSendPhotoLimits() {
				t.Errorf("plan violates the sendPhoto limits: %dx%d", bd.Dx(), bd.Dy())
			}
			t.Logf("%s: %dx%d px, %d cols, card %.0f, heights %.0f, tail=%v, aspectOK=%v", name, bd.Dx(), bd.Dy(), pl.cols, pl.cw, pl.colHeights, pl.tail != nil, pl.aspectOK)
		})
	}
}

func TestRenderMatchesPlan(t *testing.T) {
	for name, d := range variantCases() {
		pl := planFor(t, d)
		b, err := renderReportPNG(d)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := decodePNG(t, b).Bounds().Size(); got.X != int(math.Round(pl.W*imgScale)) || got.Y != int(math.Ceil(pl.H*imgScale)) {
			t.Errorf("%s: image %v vs plan %vx%v", name, got, pl.W, pl.H)
		}
	}
}

func TestOriginalSectionOrder(t *testing.T) {
	want := []string{"Bảo Tín Minh Châu", "Doji", pricetracker.KimKhoaSourceName, "Mi Hồng", "CoinGecko", "Fear & Greed"}
	pl := planFor(t, variantCases()["production"])
	got := readingOrder(pl)
	if pl.tail == nil || pl.tail.source != fgSource {
		t.Fatal("with 2+ columns Fear & Greed must be the full-width tail")
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reading order %v, want %v", got, want)
	}
	// every column is a consecutive run: the order never interleaves
	for _, d := range variantCases() {
		pl := planFor(t, d)
		all := readingOrder(pl)
		var ref []string
		for _, s := range sortedKeys(d.Gold) {
			ref = append(ref, s)
		}
		for _, s := range sortedKeys(d.Crypto) {
			ref = append(ref, s)
		}
		if d.FG != nil {
			ref = append(ref, "Fear & Greed")
		}
		if !reflect.DeepEqual(all, ref) {
			t.Fatalf("order %v, want %v", all, ref)
		}
	}
}

func TestSplitContiguous(t *testing.T) {
	cases := []struct {
		hs   []float64
		k    int
		want []int
	}{
		{[]float64{100, 100, 100, 100}, 2, []int{2}},
		{[]float64{500, 50, 50, 50, 50}, 2, []int{1}},
		{[]float64{10, 10, 10, 10, 10, 10}, 3, []int{2, 4}},
		{[]float64{10, 20, 30}, 1, nil},
		{[]float64{5, 5}, 3, []int{1}},
	}
	for _, c := range cases {
		got := splitContiguous(c.hs, c.k)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("splitContiguous(%v,%d)=%v want %v", c.hs, c.k, got, c.want)
		}
	}
}

func TestNameColumnFitsCommonNames(t *testing.T) {
	pl := planFor(t, variantCases()["production"])
	tb := checkPlan(t, variantCases()["production"], pl)
	seen := map[string]bool{}
	for _, b := range tb {
		seen[b.s] = true
	}
	for _, n := range []string{"Vàng Miếng 9999", "Vàng Miếng SJC", "Kim Khoa 999.9"} {
		if !seen[n] {
			t.Errorf("%q is not on one line", n)
		}
	}
}

func TestCryptoColumnSpacing(t *testing.T) {
	for _, name := range []string{"production", "long-names", "worst"} {
		d := variantCases()[name]
		pl := planFor(t, d)
		tb := checkPlan(t, d, pl)
		renderMu.Lock()
		var crypto rectF
		for _, c := range planCards(pl) {
			if c.source == "CoinGecko" {
				crypto = c.r
			}
		}
		byRow := map[int][]tbox{}
		for _, b := range tb {
			if b.r.inside(crypto) {
				byRow[int(math.Round(b.r.y1))] = append(byRow[int(math.Round(b.r.y1))], b)
			}
		}
		for _, row := range byRow {
			sort.Slice(row, func(i, j int) bool { return row[i].r.x0 < row[j].r.x0 })
			isCol := func(b tbox) bool { return b.f == face(wMedium, 14) || b.f == face(wMedium, 13) }
			for i := 1; i < len(row); i++ {
				need := minNameGap // name or ticker to price: >= 14 px
				if isCol(row[i]) && isCol(row[i-1]) {
					need = 12 // price, 24h and VND columns: >= 24 px
				}
				if row[i-1].f == face(wBold, 14) && row[i].f == face(wRegular, 12) {
					continue // ticker and its own full name
				}
				if gap := row[i].r.x0 - row[i-1].r.x1; gap < need-1e-6 {
					t.Errorf("%s: %q to %q is %.1f pt (%.0f px), want >= %.0f px", name, row[i-1].s, row[i].s, gap, gap*imgScale, need*imgScale)
				}
			}
		}
		renderMu.Unlock()
	}
}

func TestFearGreedBadgeAndPadding(t *testing.T) {
	if err := loadFonts(); err != nil {
		t.Fatal(err)
	}
	renderMu.Lock()
	for _, f := range []pricetracker.FearGreed{fgAt(20, "Extreme Fear"), fgAt(82, "Extreme Greed"), fgAt(25, "Extreme Fear"), fgAt(50, "Neutral")} {
		f.HasPrev, f.Change = true, -12
		for cw := minCardW; cw <= maxCardW; cw += stepCardW {
			cwc := cw - 2*squareMetrics.pad
			g := fgGeom(f, cwc)
			if !g.hasPill {
				continue
			}
			clear := g.pill.inflate(fgBadgeGap)
			for _, r := range []rectF{g.label, g.vn, g.en, g.delta} {
				if r.intersects(clear) && !g.collides(cwc) {
					t.Errorf("cw %v %d: text %+v within %v pt of badge %+v but not flagged", cw, f.Value, r, fgBadgeGap, g.pill)
				}
			}
		}
	}
	renderMu.Unlock()
	// placed: the English label is at least 12 px from the badge and the card's
	// bottom padding equals its top padding
	d := variantCases()["production"]
	pl := planFor(t, d)
	tb := checkPlan(t, d, pl)
	var card rectF
	for _, c := range planCards(pl) {
		if c.source == "Fear & Greed" {
			card = c.r
		}
	}
	var en, pill rectF
	maxB := 0.0
	for _, b := range tb {
		if !b.r.inside(card) {
			continue
		}
		maxB = math.Max(maxB, b.r.y1)
		if b.s == "Extreme Fear" {
			en = b.r
		}
		if b.s == "CỰC ĐOAN" {
			pill = b.r
		}
	}
	if en.y0 < pill.y1 && en.x1 > pill.x0 {
		if gap := en.y0 - pill.y1; gap < 6 {
			t.Errorf("English label %.1f pt under the badge text", gap)
		}
	}
	g := fgGeom(*d.FG, pl.cw-2*pl.m.pad)
	if gap := g.en.y0 - g.pill.y1; gap < 6 {
		t.Errorf("English label %.1f pt below the badge box, want >= 6", gap)
	}
	if bottom := card.y1 - maxB; math.Abs(bottom-pl.m.pad) > 3 {
		t.Errorf("F&G bottom padding %.1f vs top padding %.1f", bottom, pl.m.pad)
	}
}

func TestZebraClippedToCardCorners(t *testing.T) {
	d := variantCases()["production"]
	pl := planFor(t, d)
	renderMu.Lock()
	defer renderMu.Unlock()
	img, _ := drawTraced(pl)
	for _, c := range planCards(pl) {
		if c.source != "Doji" { // two rows: the last row is a striped one
			continue
		}
		px, py := int(c.r.x0*imgScale)+1, int(c.r.y1*imgScale)-2
		if got := rgbaOf(img.At(px, py)); got == colZebra {
			t.Errorf("zebra band pokes out of the card's bottom-left corner at %d,%d", px, py)
		}
		mid := rgbaOf(img.At(int((c.r.x0+c.r.x1)/2*imgScale), int((c.r.y1-pl.m.padBottom-3)*imgScale)))
		if mid != colZebra {
			t.Errorf("last row of Doji is not striped: %v", mid)
		}
		return
	}
	t.Fatal("Doji card not found")
}

func TestAbsurdContentFallsBackValidly(t *testing.T) {
	d := sampleReportData(26500, imgFG(20, "Extreme Fear"))
	long := "Một Nguồn Vàng Có Cái Tên Dài Một Cách Vô Lý " + strings.Repeat("Siêu ", 30)
	d.Gold[long] = []pricetracker.Price{{Type: "VÀNG MIẾNG SJC", BuyPrice: 9.9e15, SellPrice: 9.9e15, Unit: "nghìn/chỉ", Currency: "VND"}}
	pl := planFor(t, d)
	if pl.cols != 1 || pl.cw <= maxCardW {
		t.Fatalf("expected a widened single column, got %d cols at %v", pl.cols, pl.cw)
	}
	checkPlan(t, d, pl)
	b, err := renderReportPNG(d)
	if err != nil {
		t.Fatal(err)
	}
	if decodePNG(t, b).Bounds().Dx() <= 1000 {
		t.Fatal("fallback image not widened")
	}
	// content nothing can hold: error, never an image with flagged geometry
	d.Gold[strings.Repeat("Vô Cùng Dài ", 400)] = d.Gold[long]
	if out, err := renderReportPNG(d); err == nil || out != nil {
		t.Fatalf("want errLayoutInvalid, got %d bytes, %v", len(out), err)
	}
}

func TestHeaderFooterFit(t *testing.T) {
	if err := loadFonts(); err != nil {
		t.Fatal(err)
	}
	renderMu.Lock()
	defer renderMu.Unlock()
	d := sampleReportData(26500, nil)
	if !headerFits(d, 700) || !footerFits(d, 700) {
		t.Fatal("normal header/footer should fit 700 pt")
	}
	if headerFits(d, 120) || footerFits(d, 60) {
		t.Fatal("header/footer must not fit a tiny width")
	}
	d.Title = strings.Repeat("Tiêu đề rất dài ", 10)
	if headerFits(d, 700) {
		t.Fatal("a very long title must be flagged")
	}
}

func TestAspectRuleDegradesGracefully(t *testing.T) {
	d := variantCases()["huge-single"]
	pl := planFor(t, d)
	if pl.aspectOK || pl.cols != 1 {
		t.Fatalf("one huge source should degrade to a tall single column: %+v", pl.colHeights)
	}
	renderMu.Lock()
	defer renderMu.Unlock()
	for cw := minCardW; cw <= maxCardW; cw += stepCardW {
		items := buildItems(squareMetrics, cw, d)
		for cols := 1; cols <= maxCols; cols++ {
			if o := makePlan(d, squareMetrics, items, cols, cw); !o.bad && o.side() < pl.side()-1e-9 {
				t.Fatalf("plan side %.0f but %d cols @%.0f has %.0f", pl.side(), cols, cw, o.side())
			}
		}
	}
}

func TestProductionCompact(t *testing.T) {
	pl := planFor(t, variantCases()["production"])
	if pl.cols != 2 || pl.side() > 800 {
		t.Fatalf("production canvas %vx%v with %d columns", pl.W, pl.H, pl.cols)
	}
	if r := pl.W / pl.H; r > 1.25 || r < 0.9 {
		t.Fatalf("production aspect %.2f", r)
	}
}

// rowTuple is one rendered row in drawn order: its source (and ticker for
// crypto), the full name without spaces, and the values left to right.
type rowTuple struct {
	key  string
	name string
	vals []string
}

func nospace(lines []string) string { return strings.ReplaceAll(strings.Join(lines, ""), " ", "") }

func cryptoVND(d imageData, p pricetracker.Price) string {
	x := p.BuyPrice * d.VNDRate
	if d.VNDRate <= 0 || p.Currency != "USD" || x < 1 || math.IsInf(x, 0) || math.IsNaN(x) {
		return ""
	}
	return formatPrice(math.Round(x))
}

// goldTuples parses a gold card's drawn texts (in drawing order) into rows: name
// lines (regular 14), then Mua, Bán, % Mua, % Bán (medium 14 / 13).
func goldTuples(src string, tb []tbox, c cardRect) []rowTuple {
	var out []rowTuple
	var lines, vals []string
	flush := func() {
		if len(lines)+len(vals) > 0 {
			out = append(out, rowTuple{src, nospace(lines), vals})
		}
		lines, vals = nil, nil
	}
	for _, b := range tb {
		if !b.r.inside(c.r) {
			continue
		}
		switch {
		case b.f == face(wRegular, 14):
			if len(vals) > 0 {
				flush()
			}
			lines = append(lines, b.s)
		case (b.f == face(wMedium, 14) && b.s != "N/A") || b.f == face(wMedium, 13):
			vals = append(vals, b.s)
		}
	}
	flush()
	return out
}

// cryptoTuples parses a crypto card: ticker (bold 14) starts a row, then the
// full name lines (regular 12), USD, 24h and VND.
func cryptoTuples(src string, tb []tbox, c cardRect) []rowTuple {
	var out []rowTuple
	var cur *rowTuple
	var lines []string
	flush := func() {
		if cur != nil {
			cur.name = nospace(lines)
			out = append(out, *cur)
		}
		cur, lines = nil, nil
	}
	for _, b := range tb {
		if !b.r.inside(c.r) {
			continue
		}
		switch {
		case b.f == face(wBold, 14):
			flush()
			cur = &rowTuple{key: src + "/" + b.s}
		case cur != nil && b.f == face(wRegular, 12):
			lines = append(lines, b.s)
		case cur != nil && (b.f == face(wMedium, 14) || b.f == face(wMedium, 13)):
			cur.vals = append(cur.vals, b.s)
		}
	}
	flush()
	return out
}

func TestSendPhotoLimits(t *testing.T) {
	cases := []struct {
		w, h float64 // logical pt; px are twice that
		ok   bool
	}{
		{772, 664, true},
		{2000, 3000, true},  // 4000+6000 px
		{2000, 3100, false}, // 4000+6200 px: sum > 10000
		{200, 2100, true},   // 400x4200 px: ratio 10.5
		{100, 2200, false},  // 200x4400 px: ratio 22
		{5000, 240, false},  // 10000x480 px: sum and ratio
		{2400, 100, false},  // 4800x200 px: ratio 24
	}
	for _, c := range cases {
		if got := (plan{W: c.w, H: c.h}).withinSendPhotoLimits(); got != c.ok {
			t.Errorf("%vx%v pt: limits ok=%v, want %v", c.w, c.h, got, c.ok)
		}
	}
	for name, d := range variantCases() {
		if pl := planFor(t, d); !pl.withinSendPhotoLimits() {
			w, h := pl.pxSize()
			t.Errorf("%s: returned plan is %dx%d px, over the limits", name, w, h)
		}
	}
}

func TestGiantAtomicSourceIsRejected(t *testing.T) {
	d := sampleReportData(0, nil)
	d.Crypto, d.FG = map[string][]pricetracker.Price{}, nil
	d.Gold = map[string][]pricetracker.Price{"Doji": manyGold(700)}
	if err := loadFonts(); err != nil {
		t.Fatal(err)
	}
	renderMu.Lock()
	_, err := planLayout(d)
	renderMu.Unlock()
	if err != errLayoutInvalid {
		t.Fatalf("planLayout err = %v, want errLayoutInvalid", err)
	}
	if out, err := renderReportPNG(d); err == nil || out != nil {
		t.Fatalf("renderReportPNG must fail so delivery falls back to text, got %d bytes, %v", len(out), err)
	}
}

func TestFearGreedFullWidthTail(t *testing.T) {
	d := variantCases()["production"]
	pl := planFor(t, d)
	tb := checkPlan(t, d, pl)
	if pl.cols < 2 || pl.tail == nil {
		t.Fatalf("expected 2+ columns with an F&G tail, got %d cols tail=%v", pl.cols, pl.tail != nil)
	}
	for _, it := range pl.columns {
		for _, x := range it {
			if x.source == fgSource {
				t.Fatal("F&G must not sit inside a column when there is a tail")
			}
		}
	}
	var card cardRect
	for _, c := range planCards(pl) {
		if c.source == fgSource {
			card = c
		}
	}
	if math.Abs((card.r.x1-card.r.x0)-(pl.W-2*pl.m.margin)) > 1e-6 {
		t.Errorf("tail card is %.1f wide, canvas content is %.1f", card.r.x1-card.r.x0, pl.W-2*pl.m.margin)
	}
	if card.r.y0 < pl.m.margin+pl.header.h+maxF(pl.colHeights)-1e-6 {
		t.Error("tail overlaps the columns")
	}
	renderMu.Lock()
	g := fgGeom(*d.FG, pl.W-2*pl.m.margin-2*pl.m.pad)
	renderMu.Unlock()
	if !g.wide || g.gw > 380 || g.gx0 < g.en.x1+12 {
		t.Errorf("tail gauge not placed beside the text: %+v", g)
	}
	lo, hi := math.Min(pl.colHeights[0], pl.colHeights[1]), math.Max(pl.colHeights[0], pl.colHeights[1])
	if lo/hi < 0.9 {
		t.Errorf("columns still unbalanced after moving F&G to the tail: %v", pl.colHeights)
	}
	seen := 0
	for _, b := range tb {
		if b.s == "Tham lam" || b.s == "Sợ hãi" {
			seen++
		}
	}
	if seen != 2 {
		t.Errorf("gauge end labels drawn %d times", seen)
	}
	// k = 1 keeps F&G in the column
	if cr := planFor(t, variantCases()["crypto"]); cr.cols != 1 || cr.tail != nil {
		t.Errorf("single-column plans keep F&G in the column: cols=%d tail=%v", cr.cols, cr.tail != nil)
	}
}

func TestLongCryptoNameWrapsInsteadOfWidening(t *testing.T) {
	d := variantCases()["worst"]
	pl := planFor(t, d)
	w, _ := pl.pxSize()
	if w > 1544 || pl.cw > maxCardW {
		t.Fatalf("pathological crypto row widened the canvas to %d px (card %v)", w, pl.cw)
	}
	tb := checkPlan(t, d, pl)
	lines := 0
	for _, b := range tb {
		if b.f == face(wRegular, 12) && strings.Contains("Wrapped Staked Ethereum Liquid Restaking Token BNB Edition", b.s) && len(b.s) > 4 {
			lines++
		}
	}
	if lines < 2 {
		t.Errorf("long name should wrap under its ticker, drawn on %d line(s)", lines)
	}
}
