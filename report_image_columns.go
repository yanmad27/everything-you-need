package main

import (
	"errors"
	"math"
)

// metrics are the chrome sizes shared by every card of one layout (logical pt).
type metrics struct {
	margin, pad, padBottom, gap       float64
	rowPadY, titleH, headH, naH       float64
	goldColW, goldGap, nameGap        float64
	fitCols                           bool // gold and crypto columns sized to the measured text
	cryptoGap, cryptoChgW, cryptoVNDW float64
}

// alertMetrics is the original single-column design; the gold-watch alert is
// pinned to it (480 pt wide, golden hash).
var alertMetrics = metrics{margin: 16, pad: 14, padBottom: 8, gap: 12, rowPadY: 8, titleH: 32, headH: 22, naH: 44,
	goldColW: 60, goldGap: 10, cryptoGap: 20, cryptoChgW: 52, cryptoVNDW: 108}

// squareMetrics is the tighter chrome of the near-square report. Fonts are
// unchanged; only padding and spacing shrink. Column widths come from the
// measured text: 16 px between gold numbers, 24 px between crypto columns.
var squareMetrics = metrics{margin: 12, pad: 10, padBottom: 6, gap: 8, rowPadY: 5, titleH: 28, headH: 20, naH: 38,
	goldGap: 8, nameGap: 10, fitCols: true, cryptoGap: 12}

const (
	headerH = 62.0
	footerH = 26.0

	// Aspect rule: a candidate is "near-square" when W/H <= maxLandscape and
	// H/W <= maxPortrait.
	maxLandscape = 1.15
	maxPortrait  = 1.05

	minCardW, maxCardW, stepCardW = 300.0, 460.0, 10.0
	maxCols                       = 3
	fallbackMaxW                  = 3200.0

	// Telegram sendPhoto limits: width + height ≤ 10000 px, ratio ≤ 20.
	maxSumPx, maxRatio = 10000, 20.0

	fgSource = "Fear & Greed"
)

var errLayoutInvalid = errors.New("no valid image layout")

// item is one source's stack of cards: it is never split across columns.
type item struct {
	source string
	blocks []block
}

func (it item) h() float64 {
	t := 0.0
	for _, b := range it.blocks {
		t += b.h
	}
	return t
}

func (it item) bad() bool {
	for _, b := range it.blocks {
		if b.bad {
			return true
		}
	}
	return false
}

// plan is a chosen layout: items placed per column in reading order.
type plan struct {
	m          metrics
	cols       int
	cw         float64
	W, H       float64
	header     block
	footer     block
	columns    [][]item
	tail       *item // Fear & Greed card across the full width (k ≥ 2), last in reading order
	colHeights []float64
	aspectOK   bool
	bad        bool // some card or header/footer text collides at this width
}

func (p plan) colX(i int) float64 { return p.m.margin + float64(i)*(p.cw+p.m.gap) }

func (p plan) draw(c *canvas) {
	m := p.m
	p.header.draw(c, m.margin, m.margin, p.W-2*m.margin)
	top := m.margin + p.header.h
	for i, col := range p.columns {
		y := top
		for _, it := range col {
			for _, b := range it.blocks {
				b.draw(c, p.colX(i), y, p.cw)
				y += b.h
			}
		}
	}
	if p.tail != nil {
		p.tail.blocks[0].draw(c, m.margin, top+maxF(p.colHeights), p.W-2*m.margin)
	}
	p.footer.draw(c, m.margin, p.footerTop(), p.W-2*m.margin)
}

// footerTop is the y of the footer: below every column and the tail card.
func (p plan) footerTop() float64 {
	t := p.m.margin + p.header.h + maxF(p.colHeights)
	if p.tail != nil {
		t += p.tail.h()
	}
	return t
}

// pxSize is the PNG size in device pixels, margins included.
func (p plan) pxSize() (w, h int) {
	return int(math.Round(p.W * imgScale)), int(math.Ceil(p.H * imgScale))
}

// withinSendPhotoLimits reports whether Telegram's photo limits hold.
func (p plan) withinSendPhotoLimits() bool {
	w, h := p.pxSize()
	return w+h <= maxSumPx && math.Max(float64(w)/float64(h), float64(h)/float64(w)) <= maxRatio
}

func maxF(v []float64) float64 {
	m := 0.0
	for _, x := range v {
		m = math.Max(m, x)
	}
	return m
}

// buildItems lays every source out at card width cw in the original section
// order of the tall report: gold sources (sorted by name, BTMC first), then
// crypto sources, then Fear & Greed.
func buildItems(m metrics, cw float64, d imageData) []item {
	var items []item
	for _, src := range sortedKeys(d.Gold) {
		items = append(items, item{src, goldBlocks(m, cw, d, src, d.Gold[src])})
	}
	for _, src := range sortedKeys(d.Crypto) {
		items = append(items, item{src, []block{cryptoBlock(m, cw, d, src, d.Crypto[src])}})
	}
	if d.FG != nil {
		items = append(items, item{fgSource, []block{fearGreedBlock(m, cw, *d.FG)}})
	}
	return items
}

// splitContiguous cuts hs into k consecutive runs (column-major reading
// order): it returns the k-1 break indexes (run i is hs[b[i-1]:b[i]]) that
// minimise the tallest run, then the sum of squared run heights; ties keep the
// first (leftmost-break) split. Cost is O(n^(k-1)) for k ≤ 3.
func splitContiguous(hs []float64, k int) []int {
	n := len(hs)
	if k > n {
		k = n
	}
	pre := make([]float64, n+1)
	for i, h := range hs {
		pre[i+1] = pre[i] + h
	}
	score := func(br []int) (mx, sq float64) {
		prev := 0
		for _, b := range append(append([]int{}, br...), n) {
			h := pre[b] - pre[prev]
			mx, sq, prev = math.Max(mx, h), sq+h*h, b
		}
		return
	}
	var best []int
	bm, bs := math.Inf(1), math.Inf(1)
	try := func(br []int) {
		mx, sq := score(br)
		if mx < bm-1e-9 || (math.Abs(mx-bm) <= 1e-9 && sq < bs-1e-9) {
			bm, bs, best = mx, sq, append([]int{}, br...)
		}
	}
	switch k {
	case 1:
		return nil
	case 2:
		for a := 1; a < n; a++ {
			try([]int{a})
		}
	default:
		for a := 1; a < n-1; a++ {
			for b := a + 1; b < n; b++ {
				try([]int{a, b})
			}
		}
	}
	return best
}

func makePlan(d imageData, m metrics, items []item, cols int, cw float64) plan {
	// With two or more columns the Fear & Greed card is a full-width tail under
	// them; the split covers only the gold and crypto sources.
	body, tail := items, false
	if n := len(items); d.FG != nil && n > 0 && items[n-1].source == fgSource && cols >= 2 && n-1 >= 2 {
		body, tail = items[:n-1], true
	}
	k := cols
	if k > len(body) {
		k = len(body)
	}
	hs := make([]float64, len(body))
	bad := false
	for i, it := range body {
		hs[i] = it.h()
		bad = bad || it.bad()
	}
	br := append(splitContiguous(hs, k), len(body))
	p := plan{m: m, cols: k, cw: cw, header: headerBlock(d), footer: footerBlock(d)}
	prev := 0
	for _, b := range br {
		col := body[prev:b]
		p.columns = append(p.columns, col)
		h := 0.0
		for _, it := range col {
			h += it.h()
		}
		p.colHeights = append(p.colHeights, h)
		prev = b
	}
	p.W = 2*m.margin + float64(k)*cw + float64(k-1)*m.gap
	tailH := 0.0
	if tail {
		fg := item{fgSource, []block{fearGreedBlock(m, p.W-2*m.margin, *d.FG)}}
		p.tail, tailH = &fg, fg.h()
		bad = bad || fg.bad()
	}
	p.H = m.margin + p.header.h + maxF(p.colHeights) + tailH + p.footer.h + m.margin
	cwTotal := p.W - 2*m.margin
	p.bad = bad || !headerFits(d, cwTotal) || !footerFits(d, cwTotal) || !p.withinSendPhotoLimits()
	p.aspectOK = p.W/p.H <= maxLandscape && p.H/p.W <= maxPortrait
	return p
}

func (p plan) side() float64 { return math.Max(p.W, p.H) }

// better ranks candidates: valid first, then near-square, then the smaller
// canvas side (Desktop scale is 430/side, iPhone 300/W).
func better(a, b plan) bool {
	if a.bad != b.bad {
		return !a.bad
	}
	if a.aspectOK != b.aspectOK {
		return a.aspectOK
	}
	return a.side() < b.side()-1e-9
}

// planLayout picks the layout. The gold-watch alert keeps its single 480 pt
// column and is not checked against these rules. The report keeps the original section order and tries 1..maxCols
// consecutive-run columns at every card width in [minCardW, maxCardW]; the
// break points minimise the tallest column. Widths where any card (a gold name
// column under minNameW, a dropped coin mark, crowded crypto columns, titles
// meeting their aside, F&G text meeting its badge) or the header/footer text
// collides are never chosen. Among valid candidates it takes the near-square
// one with the smallest side max(W,H); if none is near-square it degrades to
// the smallest side. If every candidate collides it widens a single column
// until the content fits (up to fallbackMaxW) and otherwise returns
// errLayoutInvalid, so the report never renders flagged geometry or a photo
// Telegram would reject (width+height > 10000 px, ratio > 20); the gold-watch
// alert path is exempt: it is pinned to its fixed 480 pt layout.
func planLayout(d imageData) (plan, error) {
	if d.GoldHeader {
		cw := imgW - 2*alertMetrics.margin
		return makePlan(d, alertMetrics, buildItems(alertMetrics, cw, d), 1, cw), nil
	}
	var best plan
	have := false
	for cw := minCardW; cw <= maxCardW; cw += stepCardW {
		items := buildItems(squareMetrics, cw, d)
		for cols := 1; cols <= maxCols; cols++ {
			if p := makePlan(d, squareMetrics, items, cols, cw); !have || better(p, best) {
				best, have = p, true
			}
		}
	}
	if !best.bad {
		return best, nil
	}
	for cw := maxCardW; cw <= fallbackMaxW; cw = math.Ceil(cw * 1.12) {
		if p := makePlan(d, squareMetrics, buildItems(squareMetrics, cw, d), 1, cw); !p.bad {
			return p, nil
		}
	}
	return plan{}, errLayoutInvalid
}
