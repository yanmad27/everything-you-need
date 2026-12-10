package main

import "math"

// metrics are the chrome sizes shared by every card of one layout (logical pt).
type metrics struct {
	margin, pad, padBottom, gap       float64
	rowPadY, titleH, headH, naH       float64
	goldColW, goldGap                 float64
	fitCols                           bool // gold columns sized to the measured text
	cryptoGap, cryptoChgW, cryptoVNDW float64
}

// alertMetrics is the original single-column design; the gold-watch alert is
// pinned to it (480 pt wide, golden hash).
var alertMetrics = metrics{margin: 16, pad: 14, padBottom: 8, gap: 12, rowPadY: 8, titleH: 32, headH: 22, naH: 44,
	goldColW: 60, goldGap: 10, cryptoGap: 20, cryptoChgW: 52, cryptoVNDW: 108}

// squareMetrics is the tighter chrome of the near-square report. Fonts are
// unchanged; only padding and spacing shrink.
var squareMetrics = metrics{margin: 12, pad: 10, padBottom: 6, gap: 8, rowPadY: 5, titleH: 28, headH: 20, naH: 38,
	goldColW: 54, goldGap: 8, fitCols: true, cryptoGap: 12, cryptoChgW: 48, cryptoVNDW: 108}

const (
	headerH = 62.0
	footerH = 26.0

	// Aspect rule: a candidate is "near-square" when W/H <= maxLandscape and
	// H/W <= maxPortrait.
	maxLandscape = 1.15
	maxPortrait  = 1.05

	minCardW, maxCardW, stepCardW = 300.0, 460.0, 10.0
	maxCols                       = 3
	exactPartitionMax             = 11
)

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

// plan is a chosen layout: items placed per column in reading order.
type plan struct {
	m          metrics
	cols       int
	cw         float64
	W, H       float64
	header     block
	footer     block
	columns    [][]item
	colHeights []float64
	aspectOK   bool
	bad        bool // some card reports colliding geometry at this width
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
	p.footer.draw(c, m.margin, top+maxF(p.colHeights), p.W-2*m.margin)
}

func maxF(v []float64) float64 {
	m := 0.0
	for _, x := range v {
		m = math.Max(m, x)
	}
	return m
}

// buildItems lays every source out at card width cw in reading order: gold
// sources (sorted), crypto sources (sorted), then Fear & Greed.
func buildItems(m metrics, cw float64, d imageData) []item {
	var items []item
	for _, src := range sortedKeys(d.Gold) {
		items = append(items, item{src, goldBlocks(m, cw, d, src, d.Gold[src])})
	}
	for _, src := range sortedKeys(d.Crypto) {
		items = append(items, item{src, []block{cryptoBlock(m, cw, d, src, d.Crypto[src])}})
	}
	if d.FG != nil {
		items = append(items, item{"Fear & Greed", []block{fearGreedBlock(m, cw, *d.FG)}})
	}
	return items
}

// partition assigns items to k columns, minimising the tallest column, then
// the sum of squared heights (balance). Items keep their reading order inside a
// column; item 0 always sits in column 0 and ties go to the first assignment in
// base-k order, so the result is deterministic. Above exactPartitionMax items
// it falls back to placing each item in the currently shortest column.
func partition(hs []float64, k int) []int {
	n := len(hs)
	assign := make([]int, n)
	if k <= 1 || n <= 1 {
		return assign
	}
	if n > exactPartitionMax {
		sums := make([]float64, k)
		for i, h := range hs {
			best := 0
			for c := 1; c < k; c++ {
				if sums[c] < sums[best] {
					best = c
				}
			}
			assign[i] = best
			sums[best] += h
		}
		return assign
	}
	cur := make([]int, n)
	bestMax, bestSq := math.Inf(1), math.Inf(1)
	for {
		sums := make([]float64, k)
		for i, c := range cur {
			sums[c] += hs[i]
		}
		mx, sq := 0.0, 0.0
		for _, s := range sums {
			mx = math.Max(mx, s)
			sq += s * s
		}
		if mx < bestMax-1e-9 || (math.Abs(mx-bestMax) <= 1e-9 && sq < bestSq-1e-9) {
			bestMax, bestSq = mx, sq
			copy(assign, cur)
		}
		i := n - 1
		for ; i >= 1; i-- {
			if cur[i]++; cur[i] < k {
				break
			}
			cur[i] = 0
		}
		if i < 1 {
			return assign
		}
	}
}

func makePlan(d imageData, m metrics, cols int, cw float64) plan {
	items := buildItems(m, cw, d)
	k := cols
	if k > len(items) {
		k = len(items)
	}
	hs := make([]float64, len(items))
	for i, it := range items {
		hs[i] = it.h()
	}
	assign := partition(hs, k)
	p := plan{m: m, cols: k, cw: cw, header: headerBlock(d), footer: footerBlock(d)}
	p.columns = make([][]item, k)
	p.colHeights = make([]float64, k)
	for i, it := range items {
		for _, b := range it.blocks {
			p.bad = p.bad || b.bad
		}
		p.columns[assign[i]] = append(p.columns[assign[i]], it)
		p.colHeights[assign[i]] += hs[i]
	}
	p.W = 2*m.margin + float64(k)*cw + float64(k-1)*m.gap
	p.H = m.margin + p.header.h + maxF(p.colHeights) + p.footer.h + m.margin
	p.aspectOK = p.W/p.H <= maxLandscape && p.H/p.W <= maxPortrait
	return p
}

func (p plan) side() float64 { return math.Max(p.W, p.H) }

// planLayout picks the layout. The gold-watch alert keeps its single 480 pt
// column. The report tries 1..maxCols columns at every card width in
// [minCardW, maxCardW], skips widths where a card reports colliding geometry
// (a name column under minNameW, a dropped coin mark, F&G text meeting its
// badge) and takes the smallest canvas side max(W,H) (Desktop
// scale is 430/side, iPhone 300/W) among near-square candidates; when none is
// near-square (extreme content) it degrades to the smallest side overall.
// Ties prefer fewer columns, then the narrower card.
func planLayout(d imageData) plan {
	if d.GoldHeader {
		return makePlan(d, alertMetrics, 1, imgW-2*alertMetrics.margin)
	}
	var best plan
	have := false
	better := func(a, b plan) bool {
		if a.bad != b.bad {
			return !a.bad
		}
		if a.aspectOK != b.aspectOK {
			return a.aspectOK
		}
		return a.side() < b.side()-1e-9
	}
	for cols := 1; cols <= maxCols; cols++ {
		for cw := minCardW; cw <= maxCardW; cw += stepCardW {
			p := makePlan(d, squareMetrics, cols, cw)
			if !have || better(p, best) {
				best, have = p, true
			}
		}
	}
	return best
}
