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

// Logical canvas drawn at 2×. The gold-watch alert is one 480 pt column
// (960 px); the scheduled report is a near-square multi-column canvas whose
// size comes from planLayout.
const (
	minNameW   = 122.0 // narrowest gold name column the planner accepts
	minTextGap = 12.0  // smallest measured gap between neighbouring texts
	minNameGap = 7.0   // name/ticker to price (≥ 14 px)
	imgW       = 480
	cardR      = 14
	lineH      = 19.0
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
	rows int  // data rows the card shows (0 for N/A and Fear & Greed cards)
	bad  bool // geometry constraint violated at this card width (planner skips it)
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
	pl, err := planLayout(d)
	if err != nil {
		return nil, err
	}
	img := image.NewRGBA(image.Rect(0, 0, int(math.Round(pl.W*imgScale)), int(math.Ceil(pl.H*imgScale))))
	cv := &canvas{img: img}
	cv.rect(0, 0, pl.W, pl.H, colBG)
	pl.draw(cv)
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.DefaultCompression}).Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func headerBlock(d imageData) block {
	return block{h: headerH, draw: func(c *canvas, x, y, w float64) {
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

// headerFits and footerFit measure the full-width header/footer text against
// the content width w, so no text runs into its neighbour or off the canvas.
func headerFits(d imageData, w float64) bool {
	tx := 18.0
	if d.GoldHeader {
		tx += headerIconOff
	}
	left := math.Max(tx+textW(face(wBold, 24), d.Title), tx+textW(face(wRegular, 12.5), d.Subtitle))
	right := math.Max(textW(face(wBold, 20), d.Now.Format("15:04")), textW(face(wRegular, 12.5), d.Now.Format("02/01/2006")))
	return left+minTextGap <= w-2-right
}

func footerFits(d imageData, w float64) bool { return textW(face(wRegular, 12), d.Footer) <= w }

func footerBlock(d imageData) block {
	return block{h: footerH, draw: func(c *canvas, x, y, w float64) {
		f := face(wRegular, 12)
		c.text(d.Footer, x+(w-textW(f, d.Footer))/2, y+17, f, colMuted)
	}}
}

// cardBlock wraps content rows in a rounded card.
func cardBlock(m metrics, rows int, contentH float64, content func(c *canvas, x, y, w float64)) block {
	h := contentH + m.pad + m.padBottom
	return block{h: h + m.gap, rows: rows, draw: func(c *canvas, x, y, w float64) {
		c.roundRect(x, y, w, h, cardR, colLine)
		c.roundRect(x+0.5, y+0.5, w-1, h-1, cardR-0.5, colCard)
		content(c, x+m.pad, y+m.pad, w-2*m.pad)
	}}
}

// titleFits reports whether a card title (after its optional icon) clears its
// right-aligned aside by minTextGap and the content edge w.
func titleFits(title, aside string, f, af font.Face, icon bool, w float64) bool {
	right := textW(f, title)
	if icon {
		right += sectionIconOff
	}
	if aside == "" {
		return right <= w
	}
	return right+minTextGap <= w-textW(af, aside)
}

func titleRow(m metrics, c *canvas, x, y, w float64, title, aside string, icon iconKind) {
	right := x + w
	base := y + m.titleH - 11
	if icon != iconNone {
		c.sectionIcon(icon, x+sectionIconS/2, base-5.5, sectionIconS)
		x += sectionIconOff
	}
	c.text(title, x, base, face(wBold, 17), colText)
	if aside != "" {
		c.textRight(aside, right, base, face(wRegular, 12.5), colMuted)
	}
}

func colHeads(m metrics, c *canvas, y float64, heads []string, rights []float64) {
	for i, h := range heads {
		c.textRight(h, rights[i], y+m.headH-7, face(wMedium, 11.5), colMuted)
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

// goldCols are the right edges of the Bán %, Mua %, Bán, Mua columns and the
// name column width, relative to the card content's left edge; contentW is the
// card's content width.
// wp and wc are the measured price and change column widths; they apply only
// when m.fitCols is set (the report), the alert keeps fixed goldColW columns.
func goldCols(m metrics, contentW, wp, wc float64) (eDS, eDB, eS, eB, nameW float64) {
	if !m.fitCols {
		wp, wc = m.goldColW, m.goldColW
	}
	eDS = contentW
	eDB = eDS - wc - m.goldGap
	eS = eDB - wc - m.goldGap
	eB = eS - wp - m.goldGap
	nameW = eB - wp - 2*m.goldGap
	if m.fitCols {
		nameW = eB - wp - m.nameGap
	}
	return
}

// goldColWidths measures the widest price and change text (headers included).
func goldColWidths(g goldGroup, idx map[string]pricetracker.PriceChange) (wp, wc float64) {
	num, chg := face(wMedium, 14), face(wMedium, 13)
	wp = math.Max(textW(face(wMedium, 11.5), "Mua"), textW(face(wMedium, 11.5), "Bán"))
	wc = math.Max(textW(face(wMedium, 11.5), "% Mua"), textW(face(wMedium, 11.5), "% Bán"))
	for _, p := range g.rows {
		wp = math.Max(wp, math.Max(numW(num, formatPrice(p.BuyPrice)), numW(num, formatPrice(p.SellPrice))))
		ch, known := idx[p.Type]
		for _, v := range []float64{ch.BuyChange, ch.SellChange} {
			t, _ := changeText(v, known)
			wc = math.Max(wc, numW(chg, t))
		}
	}
	return math.Ceil(wp), math.Ceil(wc)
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

func naBlock(m metrics, cw float64, source string, icon iconKind) block {
	h := m.naH
	bad := m.fitCols && !titleFits(cleanName(source), "N/A", face(wBold, 16), face(wMedium, 14), icon != iconNone, cw-2*m.pad)
	return block{h: h + m.gap, bad: bad, draw: func(c *canvas, x, y, w float64) {
		c.roundRect(x, y, w, h, cardR, colLine)
		c.roundRect(x+0.5, y+0.5, w-1, h-1, cardR-0.5, colCard)
		tx := x + m.pad
		base := y + h - 16
		if icon != iconNone {
			c.sectionIcon(icon, tx+sectionIconS/2, base-5, sectionIconS)
			tx += sectionIconOff
		}
		c.text(cleanName(source), tx, base, face(wBold, 16), colText)
		c.textRight("N/A", x+w-m.pad, base, face(wMedium, 14), colMuted)
	}}
}

// zebra paints the odd-row band across the card; in the report it is clipped
// to the card's rounded corners (card is the card's outer box).
func zebra(m metrics, c *canvas, x, y, w, h float64, i int, card rectF) {
	if i%2 == 0 {
		return
	}
	if m.fitCols {
		c.bandClipped(x-m.pad+1, y, w+2*m.pad-2, h, card, cardR, colZebra)
		return
	}
	c.rect(x-m.pad+1, y, w+2*m.pad-2, h, colZebra)
}

func cardBox(m metrics, x, y, w, contentH float64) rectF {
	return rectF{x - m.pad, y - m.pad, x + w + m.pad, y - m.pad + contentH + m.pad + m.padBottom}
}

// goldBlocks lays one source's unit groups out in a card of outer width cw.
func goldBlocks(m metrics, cw float64, d imageData, source string, prices []pricetracker.Price) []block {
	groups := goldGroups(source, prices)
	if len(groups) == 0 {
		return []block{naBlock(m, cw, source, iconGold)}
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
		wp, wc := goldColWidths(g, idx)
		eDS, eDB, eS, eB, nameW := goldCols(m, cw-2*m.pad, wp, wc)
		rows := make([]row, len(g.rows))
		contentH := m.titleH + m.headH + 4
		for i := range g.rows {
			lines := wrapName(g.names[i], nameF, nameW)
			rows[i] = row{lines, 2*m.rowPadY + float64(len(lines))*lineH}
			contentH += rows[i].h
		}
		title := cleanName(source)
		if a, ok := tableSourceAlias[source]; ok {
			title = a
		}
		blk := cardBlock(m, len(g.rows), contentH, func(c *canvas, x, y, w float64) {
			startY := y
			titleRow(m, c, x, y, w, title, g.unit, iconGold)
			y += m.titleH
			colHeads(m, c, y, []string{"Mua", "Bán", "% Mua", "% Bán"}, []float64{x + eB, x + eS, x + eDB, x + eDS})
			y += m.headH
			c.rect(x, y+1, w, 1, colLine)
			y += 4
			for i, p := range g.rows {
				r := rows[i]
				zebra(m, c, x, y, w, r.h, i, cardBox(m, x, startY, w, contentH))
				base := y + m.rowPadY + 14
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
		})
		blk.bad = m.fitCols && (nameW < minNameW || !titleFits(title, g.unit, face(wBold, 17), face(wRegular, 12.5), true, cw-2*m.pad))
		out = append(out, blk)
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

type rectF struct{ x0, y0, x1, y1 float64 }

func (a rectF) inflateX(d float64) rectF { return rectF{a.x0 - d, a.y0, a.x1 + d, a.y1} }

func (a rectF) inflate(d float64) rectF { return rectF{a.x0 - d, a.y0 - d, a.x1 + d, a.y1 + d} }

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

func layoutCryptoRow(m metrics, p pricetracker.Price, eU float64) cryptoRow {
	tk, name := cryptoLabel(p)
	bf, nf, num := face(wBold, 14), face(wRegular, 12), face(wMedium, 14)
	r := cryptoRow{ticker: tk, base: m.rowPadY + 14, h: 2*m.rowPadY + lineH}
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

const changeColHead = "24h"

func cryptoChange(p pricetracker.Price) (string, color.RGBA) {
	if p.Change24h == nil || math.IsNaN(*p.Change24h) || math.IsInf(*p.Change24h, 0) {
		return "–", colMuted
	}
	return changeText(*p.Change24h, true)
}

func cryptoBlock(m metrics, cw float64, d imageData, source string, prices []pricetracker.Price) block {
	var rows []pricetracker.Price
	for _, p := range prices {
		if showCrypto(p) {
			rows = append(rows, p)
		}
	}
	if len(rows) == 0 {
		return naBlock(m, cw, source, iconCrypto)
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
	contentW := cw - 2*m.pad
	gap, chgW, vndW := m.cryptoGap, m.cryptoChgW, m.cryptoVNDW
	if m.fitCols {
		chgW = textW(face(wMedium, 11.5), changeColHead)
		vndW = textW(face(wMedium, 11.5), "VND")
		for _, p := range rows {
			t, _ := cryptoChange(p)
			chgW = math.Max(chgW, numW(face(wMedium, 13), t))
			vndW = math.Max(vndW, numW(face(wMedium, 14), vndText(p)))
		}
		chgW, vndW = math.Ceil(chgW), math.Ceil(vndW)
	}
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
	contentH := m.titleH + m.headH + 4
	for i, p := range rows {
		layouts[i] = layoutCryptoRow(m, p, eU)
		contentH += layouts[i].h
	}
	if showVND {
		contentH += 26
	}
	num := face(wMedium, 14)
	bad := m.fitCols && !titleFits(cleanName(source), "", face(wBold, 17), nil, true, contentW)
	for _, L := range layouts {
		bad = bad || L.off == 0 || L.priceBox.x0 < 0 || L.tickerBox.x1+minNameGap > L.priceBox.x0
		for _, nb := range L.nameBoxes {
			bad = bad || nb.intersects(L.priceBox.inflateX(minNameGap)) || nb.x1 > eU
		}
	}
	blk := cardBlock(m, len(rows), contentH, func(c *canvas, x, y, w float64) {
		startY := y
		titleRow(m, c, x, y, w, cleanName(source), "", iconCrypto)
		y += m.titleH
		rights := []float64{x + eU, x + eC}
		if showVND {
			rights = append(rights, x+eV)
		}
		colHeads(m, c, y, heads, rights)
		y += m.headH
		c.rect(x, y+1, w, 1, colLine)
		y += 4
		for i, p := range rows {
			L := layouts[i]
			zebra(m, c, x, y, w, L.h, i, cardBox(m, x, startY, w, contentH))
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
	blk.bad = bad
	return blk
}

// fgBoxes is the Fear & Greed card's text geometry relative to the content
// origin; w is the content width.
type fgBoxes struct {
	label, vn, en, delta rectF
	pill                 rectF // zero when the reading is not extreme
	gauge, gaugeLbl      rectF // gauge incl. marker, and its end labels
	hasEn, hasPill       bool
	wide                 bool // full-width tail: gauge sits right of the text
	tx, pillW            float64
	gx0, gw, gy, lblDy   float64
	vnText, enText       string
}

// collides reports text running past the content edge or into the badge.
// fgBadgeGap is the measured clearance (pt, ≥ 12 px) between the badge and any text.
const fgBadgeGap = 6.0

// fgWideMin is the content width from which the full-width tail puts the gauge
// beside the text instead of beneath it.
const fgWideMin = 520.0

func (g fgBoxes) collides(w float64) bool {
	rs := []rectF{g.label, g.vn, g.delta}
	if g.hasEn {
		rs = append(rs, g.en)
	}
	for _, r := range rs {
		if r.x1 > w || (g.hasPill && r.intersects(g.pill.inflate(fgBadgeGap))) || r.intersects(g.gauge.inflate(fgBadgeGap)) || r.intersects(g.gaugeLbl.inflate(fgBadgeGap)) {
			return true
		}
	}
	return g.hasPill && g.pill.intersects(g.gauge.inflate(fgBadgeGap))
}

func fgGeom(f pricetracker.FearGreed, w float64) fgBoxes {
	g := fgBoxes{tx: 66}
	lf, vf, sf := face(wMedium, 12), face(wBold, 17), face(wRegular, 12)
	g.label = rectF{g.tx, 14 - 9, g.tx + textW(lf, "Fear & Greed Index"), 14 + 3}
	g.vnText, g.enText = pricetracker.UnknownLabel, ""
	if f.Classification != "" && f.ClassificationVN() != "" {
		g.vnText, g.enText = f.ClassificationVN(), f.Classification
	}
	vw := textW(vf, g.vnText)
	g.vn = rectF{g.tx, 33 - 13, g.tx + vw, 33 + 4}
	if g.enText != "" {
		g.hasEn = true
		g.en = rectF{g.tx + vw + 8, 33 - 9, g.tx + vw + 8 + textW(sf, g.enText), 33 + 3}
	}
	if f.HasPrev {
		dt := "không đổi so với hôm qua"
		if f.Change != 0 {
			dt = fmt.Sprintf("%+d so với hôm qua", f.Change)
		}
		g.delta = rectF{g.tx, 52 - 9, g.tx + 14 + textW(sf, dt), 52 + 3}
	}
	if f.Extreme() {
		g.hasPill = true
		g.pillW = textW(face(wBold, 11), "CỰC ĐOAN") + 34
		g.pill = rectF{w - g.pillW, -3, w, 17}
	}
	tr := math.Max(math.Max(g.vn.x1, g.en.x1), math.Max(g.delta.x1, g.label.x1))
	if w >= fgWideMin && w-tr-40 >= 260 {
		g.wide, g.gw, g.gy, g.lblDy = true, math.Min(380, w-tr-40), 34, 26
		g.gx0 = w - g.gw
	} else {
		g.gw, g.gy, g.lblDy = w, 74, 32
	}
	g.gauge = rectF{g.gx0 - 9, g.gy - 5, g.gx0 + g.gw + 9, g.gy + 13}
	g.gaugeLbl = rectF{g.gx0, g.gy + g.lblDy - 9, g.gx0 + g.gw, g.gy + g.lblDy + 3}
	return g
}

// contentH is the card's content height: the text ink ends 3 pt under the end
// labels, and the bottom padding equals the top padding.
func (g fgBoxes) contentH(m metrics) float64 { return g.gy + g.lblDy + 3 + m.pad - m.padBottom }

func fearGreedBlock(m metrics, cw float64, f pricetracker.FearGreed) block {
	extreme := f.Extreme()
	contentH := fgGeom(f, cw-2*m.pad).contentH(m)
	blk := cardBlock(m, 0, contentH, func(c *canvas, x, y, w float64) {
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
		g := fgGeom(f, w)
		tx := x + g.tx
		c.text("Fear & Greed Index", tx, y+14, face(wMedium, 12), colMuted)
		vn, en := g.vnText, g.enText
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
			cw := g.pillW
			cx := x + w - cw
			c.roundRect(cx, y-3, cw, 20, 10, mix(colCard, ac, 0.22))
			c.warnShape(cx+12, y+7, 11, ac, mix(colCard, ac, 0.22))
			c.text(label, cx+22, y+11.5, cf, ac)
		}
		gy, gx0, gw := y+g.gy, x+g.gx0, g.gw
		zone := func(from, to float64, col color.RGBA, left, right bool) {
			r := 4.0
			x0, x1 := gx0+gw*from/100, gx0+gw*to/100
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
		mx := gx0 + gw*float64(clampInt(f.Value, 0, 100))/100
		mc := colText
		if extreme {
			mc = ac
		}
		c.roundRect(mx-9, gy-5, 18, 18, 9, colCard)
		c.roundRect(mx-7, gy-3, 14, 14, 7, mc)
		lf := face(wRegular, 11)
		c.text("Sợ hãi", gx0, gy+g.lblDy, lf, colMuted)
		c.textRight("Tham lam", gx0+gw, gy+g.lblDy, lf, colMuted)
	})
	blk.bad = fgGeom(f, cw-2*m.pad).collides(cw - 2*m.pad)
	return blk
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
