package main

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	pricetracker "everything-you-need/m/services/price-tracker"

	_ "embed"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

// Be Vietnam Pro, SIL OFL 1.1 (assets/fonts/OFL.txt): full Vietnamese coverage.
var (
	//go:embed assets/fonts/BeVietnamPro-Regular.ttf
	fontRegularTTF []byte
	//go:embed assets/fonts/BeVietnamPro-Medium.ttf
	fontMediumTTF []byte
	//go:embed assets/fonts/BeVietnamPro-Bold.ttf
	fontBoldTTF []byte
)

// Logical canvas: 480 pt wide, drawn at 2× = 960 px. Telegram scales the photo
// to the ~375 pt bubble (×0.78), so 14 pt body text reads at ≈10.9 pt.
const (
	imgW      = 480
	imgMargin = 16
	cardPad   = 14
	cardGap   = 12
	cardR     = 14
	rowPadY   = 8
	lineH     = 19.0
)

type weight int

const (
	wRegular weight = iota
	wMedium
	wBold
)

var (
	fontOnce sync.Once
	fontSfn  [3]*opentype.Font
	fontErr  error
	faceMu   sync.Mutex
	faces    = map[[2]int]font.Face{}
)

func loadFonts() error {
	fontOnce.Do(func() {
		for i, b := range [][]byte{fontRegularTTF, fontMediumTTF, fontBoldTTF} {
			if fontSfn[i], fontErr = opentype.Parse(b); fontErr != nil {
				return
			}
		}
	})
	return fontErr
}

func face(w weight, pt float64) font.Face {
	faceMu.Lock()
	defer faceMu.Unlock()
	k := [2]int{int(w), int(pt * 10)}
	if f, ok := faces[k]; ok {
		return f
	}
	f, err := opentype.NewFace(fontSfn[w], &opentype.FaceOptions{Size: pt * imgScale, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		panic(err)
	}
	faces[k] = f
	return f
}

type block struct {
	h    float64
	draw func(c *canvas, x, y, w float64)
}

// imageData is the structured report: same rows, filter, order and N/A
// handling as the text renderer.
type imageData struct {
	Title, Subtitle, Footer     string
	Now                         time.Time
	Gold, Crypto                map[string][]pricetracker.Price
	Changes                     map[string][]pricetracker.PriceChange
	VNDRate                     float64
	FG                          *pricetracker.FearGreed
	GoldHeader, GoldOnlyChanged bool
}

// renderMu serialises renders: cached font faces are not concurrency-safe.
var renderMu sync.Mutex

var errNoImageData = errors.New("no price data for image")

func newReportImageData(allPrices map[string][]pricetracker.Price, changes map[string][]pricetracker.PriceChange, fg *pricetracker.FearGreed, vndRate float64, now time.Time) imageData {
	d := imageData{Title: "Price Update", Subtitle: "Giá vàng & crypto", Footer: "Automated update", Now: now,
		Gold: map[string][]pricetracker.Price{}, Crypto: map[string][]pricetracker.Price{}, Changes: changes, VNDRate: vndRate}
	for src, ps := range allPrices {
		if src == "CoinGecko" {
			d.Crypto[src] = ps
		} else {
			d.Gold[src] = ps
		}
	}
	if len(d.Crypto) > 0 {
		d.FG = fg
	}
	return d
}

func newGoldWatchImageData(kept map[string][]pricetracker.Price, changes map[string][]pricetracker.PriceChange, now time.Time) imageData {
	return imageData{Title: "Gold Price Change", Subtitle: "Biến động > 1% · gold watch 5 phút", Footer: "Gold watch (5m)", GoldHeader: true, Now: now,
		Gold: kept, Crypto: map[string][]pricetracker.Price{}, Changes: changes, GoldOnlyChanged: true}
}

func renderReportPNG(d imageData) (out []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("render panic: %v", r)
		}
	}()
	if len(d.Gold)+len(d.Crypto) == 0 {
		return nil, errNoImageData
	}
	renderMu.Lock()
	defer renderMu.Unlock()
	if err := loadFonts(); err != nil {
		return nil, err
	}
	blocks := []block{headerBlock(d)}
	for _, src := range sortedKeys(d.Gold) {
		blocks = append(blocks, goldBlocks(d, src, d.Gold[src])...)
	}
	for _, src := range sortedKeys(d.Crypto) {
		blocks = append(blocks, cryptoBlock(d, src, d.Crypto[src]))
	}
	if d.FG != nil {
		blocks = append(blocks, fearGreedBlock(*d.FG))
	}
	blocks = append(blocks, footerBlock(d))

	total := float64(imgMargin)
	for _, b := range blocks {
		total += b.h
	}
	total += imgMargin
	img := image.NewRGBA(image.Rect(0, 0, imgW*imgScale, int(math.Ceil(total*imgScale))))
	cv := &canvas{img: img}
	cv.rect(0, 0, imgW, total, colBG)
	y := float64(imgMargin)
	for _, b := range blocks {
		b.draw(cv, imgMargin, y, imgW-2*imgMargin)
		y += b.h
	}
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.DefaultCompression}).Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func headerBlock(d imageData) block {
	return block{h: 62, draw: func(c *canvas, x, y, w float64) {
		c.roundRect(x+2, y+8, 5, 30, 2.5, colAccent)
		tx := x + 18
		if d.GoldHeader {
			c.goldBar(tx+headerIconS/2, y+22, headerIconS)
			tx += headerIconOff
		}
		c.text(d.Title, tx, y+25, face(wBold, 24), colText)
		c.text(d.Subtitle, tx, y+44, face(wRegular, 12.5), colMuted)
		c.textRight(d.Now.Format("15:04"), x+w-2, y+25, face(wBold, 20), colText)
		c.textRight(d.Now.Format("02/01/2006"), x+w-2, y+44, face(wRegular, 12.5), colMuted)
	}}
}

func footerBlock(d imageData) block {
	return block{h: 26, draw: func(c *canvas, x, y, w float64) {
		f := face(wRegular, 12)
		c.text(d.Footer, x+(w-textW(f, d.Footer))/2, y+17, f, colMuted)
	}}
}

// cardBlock wraps content rows in a rounded card.
func cardBlock(contentH float64, content func(c *canvas, x, y, w float64)) block {
	h := contentH + cardPad + 8
	return block{h: h + cardGap, draw: func(c *canvas, x, y, w float64) {
		c.roundRect(x, y, w, h, cardR, colLine)
		c.roundRect(x+0.5, y+0.5, w-1, h-1, cardR-0.5, colCard)
		content(c, x+cardPad, y+cardPad, w-2*cardPad)
	}}
}

func titleRow(c *canvas, x, y, w float64, title, aside string, icon iconKind) {
	right := x + w
	if icon != iconNone {
		c.sectionIcon(icon, x+sectionIconS/2, y+21-5.5, sectionIconS)
		x += sectionIconOff
	}
	c.text(title, x, y+21, face(wBold, 17), colText)
	if aside != "" {
		c.textRight(aside, right, y+21, face(wRegular, 12.5), colMuted)
	}
}

const titleH = 32.0
const headH = 22.0

func colHeads(c *canvas, y float64, heads []string, rights []float64) {
	for i, h := range heads {
		lines := strings.Split(h, "\n")
		for li, l := range lines {
			c.textRight(l, rights[i], y+15+float64(li)*13, face(wMedium, 11.5), colMuted)
		}
	}
}

func changeText(v float64, known bool) (string, color.RGBA) {
	if !known || math.IsNaN(v) {
		return "–", colMuted
	}
	s := signedPercent(v)
	switch {
	case s == "0.0%":
		return s, colMuted
	case v > 0:
		return s, colUp
	}
	return s, colDown
}

// imgDisplayName is the full product name: upper-case upstream names become
// Title Case (acronyms and digit tokens kept), mixed-case names are kept.
func imgDisplayName(raw string) string {
	s := cleanName(raw)
	if s != strings.ToUpper(s) {
		return s
	}
	words := strings.Fields(s)
	for i, w := range words {
		if reportAcronyms[w] || strings.ContainsAny(w, "0123456789") {
			continue
		}
		r := []rune(strings.ToLower(w))
		r[0] = unicode.ToUpper(r[0])
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}

// wrapName wraps s to width w at spaces; a word wider than w is split between
// characters. Nothing is ever dropped or truncated.
func wrapName(s string, f font.Face, w float64) []string {
	var lines []string
	cur := ""
	flush := func() {
		if cur != "" {
			lines = append(lines, cur)
			cur = ""
		}
	}
	for _, word := range strings.Fields(s) {
		next := word
		if cur != "" {
			next = cur + " " + word
		}
		if textW(f, next) <= w {
			cur = next
			continue
		}
		flush()
		if textW(f, word) <= w {
			cur = word
			continue
		}
		for _, r := range word {
			if cur != "" && textW(f, cur+string(r)) > w {
				flush()
			}
			cur += string(r)
		}
	}
	flush()
	return lines
}

func uniqueDisplay(raws []string) []string {
	out, seen := make([]string, len(raws)), map[string]int{}
	for i, r := range raws {
		n := imgDisplayName(r)
		if n == "" {
			n = "-"
		}
		seen[n]++
		if k := seen[n]; k > 1 {
			n += " (" + strconv.Itoa(k) + ")"
		}
		out[i] = n
	}
	return out
}

type goldGroup struct {
	unit  string
	rows  []pricetracker.Price
	names []string
}

const goldColW, goldGap = 60.0, 10.0

// goldCols are the right edges of the Bán %, Mua %, Bán, Mua columns and the
// name column width, relative to the card content's left edge.
func goldCols() (eDS, eDB, eS, eB, nameW float64) {
	eDS = float64(imgW - 2*imgMargin - 2*cardPad)
	eDB = eDS - goldColW - goldGap
	eS = eDB - goldColW - goldGap
	eB = eS - goldColW - goldGap
	nameW = eB - goldColW - 2*goldGap
	return
}

func goldGroups(source string, prices []pricetracker.Price) []goldGroup {
	var groups []goldGroup
	prev := ""
	for _, p := range prices {
		if !showGold(source, p) {
			continue
		}
		u := goldUnit(source, p)
		if u == "" {
			u = p.Currency
		}
		if len(groups) == 0 || u != prev {
			groups = append(groups, goldGroup{unit: u})
			prev = u
		}
		g := &groups[len(groups)-1]
		g.rows = append(g.rows, p)
	}
	for i := range groups {
		raws := make([]string, len(groups[i].rows))
		for j, p := range groups[i].rows {
			raws[j] = p.Type
		}
		groups[i].names = uniqueDisplay(raws)
	}
	return groups
}

func naBlock(source string, icon iconKind) block {
	h := 44.0
	return block{h: h + cardGap, draw: func(c *canvas, x, y, w float64) {
		c.roundRect(x, y, w, h, cardR, colLine)
		c.roundRect(x+0.5, y+0.5, w-1, h-1, cardR-0.5, colCard)
		tx := x + cardPad
		if icon != iconNone {
			c.sectionIcon(icon, tx+sectionIconS/2, y+28-5, sectionIconS)
			tx += sectionIconOff
		}
		c.text(cleanName(source), tx, y+28, face(wBold, 16), colText)
		c.textRight("N/A", x+w-cardPad, y+28, face(wMedium, 14), colMuted)
	}}
}

func zebra(c *canvas, x, y, w, h float64, i int) {
	if i%2 == 1 {
		c.rect(x-cardPad+1, y, w+2*cardPad-2, h, colZebra)
	}
}

func goldBlocks(d imageData, source string, prices []pricetracker.Price) []block {
	groups := goldGroups(source, prices)
	if len(groups) == 0 {
		return []block{naBlock(source, iconGold)}
	}
	idx := changeIndex(d.Changes, source)
	var out []block
	num, nameF := face(wMedium, 14), face(wRegular, 14)
	for _, g := range groups {
		g := g
		type row struct {
			lines []string
			h     float64
		}
		const colW, gap = goldColW, goldGap
		eDS, eDB, eS, eB, nameW := goldCols()
		rows := make([]row, len(g.rows))
		contentH := titleH + headH + 4
		for i := range g.rows {
			lines := wrapName(g.names[i], nameF, nameW)
			rows[i] = row{lines, 2*rowPadY + float64(len(lines))*lineH}
			contentH += rows[i].h
		}
		title := cleanName(source)
		if a, ok := tableSourceAlias[source]; ok {
			title = a
		}
		out = append(out, cardBlock(contentH, func(c *canvas, x, y, w float64) {
			aside := g.unit
			if u := kimKhoaUpdated(source, prices); u != "" {
				aside += " · " + strings.TrimPrefix(u, "Cập nhật lúc ")
			}
			titleRow(c, x, y, w, title, aside, iconGold)
			y += titleH
			colHeads(c, y, []string{"Mua", "Bán", "% Mua", "% Bán"}, []float64{x + eB, x + eS, x + eDB, x + eDS})
			y += headH
			c.rect(x, y+1, w, 1, colLine)
			y += 4
			for i, p := range g.rows {
				r := rows[i]
				zebra(c, x, y, w, r.h, i)
				base := y + rowPadY + 14
				for li, l := range r.lines {
					c.text(l, x, base+float64(li)*lineH, nameF, colText)
				}
				ny := y + r.h/2 + 5
				c.numRight(formatPrice(p.BuyPrice), x+eB, ny, num, colText)
				c.numRight(formatPrice(p.SellPrice), x+eS, ny, num, colText)
				ch := idx[p.Type]
				_, known := idx[p.Type]
				s, col := changeText(ch.BuyChange, known)
				c.numRight(s, x+eDB, ny, face(wMedium, 13), col)
				s, col = changeText(ch.SellChange, known)
				c.numRight(s, x+eDS, ny, face(wMedium, 13), col)
				y += r.h
			}
		}))
	}
	return out
}

// cryptoLabel is the primary ticker and the muted full name ("" when it equals the ticker).
func cryptoLabel(p pricetracker.Price) (ticker, name string) {
	ticker, name = cryptoTicker(p), imgDisplayName(p.Type)
	if strings.EqualFold(ticker, name) {
		name = ""
	}
	return strings.ToUpper(ticker), name
}

const (
	nameLine1 = 16.0 // second-line name baseline offset below the ticker baseline
	nameLineH = 15.0
)

const cryptoGap, cryptoChgW, cryptoVNDW = 20.0, 52.0, 108.0

type rectF struct{ x0, y0, x1, y1 float64 }

func (a rectF) intersects(b rectF) bool {
	return a.x0 < b.x1 && b.x0 < a.x1 && a.y0 < b.y1 && b.y0 < a.y1
}

// cryptoRow is one crypto row's geometry relative to the row's top-left; the
// price's right edge is eU.
type cryptoRow struct {
	ticker    string
	name      []string
	inline    bool // full name on the ticker's line, else wrapped beneath it
	h, base   float64
	off       float64 // x shift of ticker/name for the coin mark (0 when dropped)
	iconBox   rectF
	tickerBox rectF
	nameBoxes []rectF
	priceBox  rectF
}

func layoutCryptoRow(p pricetracker.Price, eU float64) cryptoRow {
	tk, name := cryptoLabel(p)
	bf, nf, num := face(wBold, 14), face(wRegular, 12), face(wMedium, 14)
	r := cryptoRow{ticker: tk, base: rowPadY + 14, h: 2*rowPadY + lineH}
	pw := numW(num, formatUSD(p.BuyPrice))
	r.off = coinIconOff
	if coinIconOff+textW(bf, tk)+6 > eU-pw {
		r.off = 0 // pathological price width: the mark would crowd the ticker
	} else {
		r.iconBox = iconRect(coinIconS/2, r.base-4.5, coinIconS)
	}
	r.tickerBox = rectF{r.off, r.base - 13, r.off + textW(bf, tk), r.base + 4}
	r.priceBox = rectF{eU - pw, r.base - 13, eU, r.base + 4}
	if name == "" {
		return r
	}
	tw := r.off + textW(bf, tk) + 8
	if nw := textW(nf, name); tw+nw <= eU-pw-10 {
		r.inline, r.name = true, []string{name}
		r.nameBoxes = []rectF{{tw, r.base - 11, tw + nw, r.base + 3}}
		return r
	}
	r.name = wrapName(name, nf, eU-20-r.off)
	for k, l := range r.name {
		b := r.base + nameLine1 + float64(k)*nameLineH
		r.nameBoxes = append(r.nameBoxes, rectF{r.off, b - 11, r.off + textW(nf, l), b + 3})
	}
	r.h += float64(len(r.name))*nameLineH + 2
	return r
}

// cryptoPriceEdge is the price column's right edge (card-content coordinates).
func cryptoPriceEdge(showVND bool) float64 {
	e := float64(imgW - 2*imgMargin - 2*cardPad)
	if showVND {
		e -= cryptoVNDW + cryptoGap
	}
	return e - cryptoChgW - cryptoGap
}

const changeColHead = "24h"

func cryptoChange(p pricetracker.Price) (string, color.RGBA) {
	if p.Change24h == nil || math.IsNaN(*p.Change24h) || math.IsInf(*p.Change24h, 0) {
		return "–", colMuted
	}
	return changeText(*p.Change24h, true)
}

func cryptoBlock(d imageData, source string, prices []pricetracker.Price) block {
	var rows []pricetracker.Price
	for _, p := range prices {
		if showCrypto(p) {
			rows = append(rows, p)
		}
	}
	if len(rows) == 0 {
		return naBlock(source, iconCrypto)
	}
	vndText := func(p pricetracker.Price) string {
		x := p.BuyPrice * d.VNDRate
		if d.VNDRate <= 0 || p.Currency != "USD" || x < 1 || math.IsInf(x, 0) || math.IsNaN(x) {
			return ""
		}
		return formatPrice(math.Round(x))
	}
	showVND := false
	for _, p := range rows {
		showVND = showVND || vndText(p) != ""
	}
	contentW := float64(imgW - 2*imgMargin - 2*cardPad)
	const gap, chgW, vndW = cryptoGap, cryptoChgW, cryptoVNDW
	heads := []string{"Giá USD", changeColHead}
	var eV, eC float64
	if showVND {
		eV = contentW
		eC = eV - vndW - gap
		heads = append(heads, "VND")
	} else {
		eC = contentW
	}
	eU := eC - chgW - gap
	layouts := make([]cryptoRow, len(rows))
	contentH := titleH + headH + 4
	for i, p := range rows {
		layouts[i] = layoutCryptoRow(p, eU)
		contentH += layouts[i].h
	}
	if showVND {
		contentH += 26
	}
	num := face(wMedium, 14)
	return cardBlock(contentH, func(c *canvas, x, y, w float64) {
		titleRow(c, x, y, w, cleanName(source), "", iconCrypto)
		y += titleH
		rights := []float64{x + eU, x + eC}
		if showVND {
			rights = append(rights, x+eV)
		}
		colHeads(c, y, heads, rights)
		y += headH
		c.rect(x, y+1, w, 1, colLine)
		y += 4
		for i, p := range rows {
			L := layouts[i]
			zebra(c, x, y, w, L.h, i)
			base := y + L.base
			if L.off > 0 {
				c.coinMark(L.ticker, x+L.iconBox.x0+coinIconS/2, y+(L.iconBox.y0+L.iconBox.y1)/2, coinIconS)
			}
			c.text(L.ticker, x+L.off, base, face(wBold, 14), colText)
			nf := face(wRegular, 12)
			for k, line := range L.name {
				if L.inline {
					c.text(line, x+L.nameBoxes[k].x0, base, nf, colMuted)
				} else {
					c.text(line, x+L.off, base+nameLine1+float64(k)*nameLineH, nf, colMuted)
				}
			}
			c.numRight(formatUSD(p.BuyPrice), x+eU, base, num, colText)
			s, col := cryptoChange(p)
			c.numRight(s, x+eC, base, face(wMedium, 13), col)
			if showVND {
				if v := vndText(p); v != "" {
					c.numRight(v, x+eV, base, num, colText)
				} else {
					c.numRight("–", x+eV, base, num, colMuted)
				}
			}
			y += L.h
		}
		if showVND {
			c.text("₫ theo "+pricetracker.VNDLabel, x, y+19, face(wRegular, 11.5), colMuted)
		}
	})
}

func fearGreedBlock(f pricetracker.FearGreed) block {
	extreme := f.Extreme()
	contentH := 52.0 + 22 + 8 + 24
	return cardBlock(contentH, func(c *canvas, x, y, w float64) {
		ac := colFear
		if f.Value >= 75 {
			ac = colGreed
		}
		badge, badgeTxt := colLine, colText
		if extreme {
			badge, badgeTxt = ac, colOnAcent
		}
		c.roundRect(x, y, 52, 52, 26, badge)
		vf := face(wBold, 22)
		vs := strconv.Itoa(f.Value)
		c.text(vs, x+(52-textW(vf, vs))/2, y+34, vf, badgeTxt)
		tx := x + 66
		c.text("Fear & Greed Index", tx, y+14, face(wMedium, 12), colMuted)
		vn, en := pricetracker.UnknownLabel, ""
		if f.Classification != "" && f.ClassificationVN() != "" {
			vn, en = f.ClassificationVN(), f.Classification
		}
		lc := colText
		if extreme {
			lc = ac
		}
		c.text(vn, tx, y+33, face(wBold, 17), lc)
		if en != "" {
			c.text(en, tx+textW(face(wBold, 17), vn)+8, y+33, face(wRegular, 12), colMuted)
		}
		if f.HasPrev {
			dy := y + 52
			sf := face(wRegular, 12)
			switch {
			case f.Change > 0:
				c.triangle(tx+4, dy-4, 8, 1, colUp)
				c.text(fmt.Sprintf("+%d so với hôm qua", f.Change), tx+14, dy, sf, colUp)
			case f.Change < 0:
				c.triangle(tx+4, dy-4, 8, -1, colDown)
				c.text(fmt.Sprintf("-%d so với hôm qua", -f.Change), tx+14, dy, sf, colDown)
			default:
				c.text("không đổi so với hôm qua", tx, dy, sf, colMuted)
			}
		}
		if extreme {
			cf := face(wBold, 11)
			label := "CỰC ĐOAN"
			cw := textW(cf, label) + 34
			cx := x + w - cw
			c.roundRect(cx, y+2, cw, 22, 11, mix(colCard, ac, 0.22))
			c.warnShape(cx+12, y+13, 11, ac, mix(colCard, ac, 0.22))
			c.text(label, cx+22, y+17.5, cf, ac)
		}
		gy := y + 52 + 22
		zone := func(from, to float64, col color.RGBA, left, right bool) {
			r := 4.0
			x0, x1 := x+w*from/100, x+w*to/100
			c.roundRect(x0, gy, x1-x0, 8, r, col)
			if !left {
				c.rect(x0, gy, r, 8, col)
			}
			if !right {
				c.rect(x1-r, gy, r, 8, col)
			}
		}
		zone(0, 25, mix(colCard, colFear, 0.5), true, false)
		zone(25, 75, colLine, false, false)
		zone(75, 100, mix(colCard, colGreed, 0.5), false, true)
		mx := x + w*float64(clampInt(f.Value, 0, 100))/100
		mc := colText
		if extreme {
			mc = ac
		}
		c.roundRect(mx-9, gy-5, 18, 18, 9, colCard)
		c.roundRect(mx-7, gy-3, 14, 14, 7, mc)
		lf := face(wRegular, 11)
		c.text("Sợ hãi", x, gy+32, lf, colMuted)
		c.textRight("Tham lam", x+w, gy+32, lf, colMuted)
	})
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
