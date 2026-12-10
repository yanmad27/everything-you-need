package main

import (
	"image"
	"image/color"
	"math"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

// imgScale renders every logical point as imgScale device pixels (retina).
const imgScale = 2

var (
	colBG      = color.RGBA{0x0E, 0x11, 0x17, 0xFF}
	colCard    = color.RGBA{0x16, 0x1A, 0x23, 0xFF}
	colZebra   = color.RGBA{0x1B, 0x20, 0x2A, 0xFF}
	colLine    = color.RGBA{0x26, 0x2C, 0x39, 0xFF}
	colText    = color.RGBA{0xEC, 0xEF, 0xF6, 0xFF}
	colMuted   = color.RGBA{0xA9, 0xB2, 0xC6, 0xFF}
	colAccent  = color.RGBA{0xF2, 0xB7, 0x3C, 0xFF}
	colUp      = color.RGBA{0x34, 0xD3, 0x99, 0xFF}
	colDown    = color.RGBA{0xFF, 0x5F, 0x6D, 0xFF}
	colFear    = color.RGBA{0xFF, 0x7A, 0x45, 0xFF}
	colGreed   = color.RGBA{0x2D, 0xD4, 0xBF, 0xFF}
	colOnAcent = color.RGBA{0x14, 0x10, 0x05, 0xFF}
)

func mix(a, b color.RGBA, t float64) color.RGBA {
	f := func(x, y uint8) uint8 { return uint8(math.Round(float64(x) + (float64(y)-float64(x))*t)) }
	return color.RGBA{f(a.R, b.R), f(a.G, b.G), f(a.B, b.B), 0xFF}
}

// canvas draws in logical points onto an opaque RGBA image.
type canvas struct {
	img   *image.RGBA
	trace *[]tbox // when set, every drawn text span is recorded (tests)
	quiet bool
}

// tbox is a drawn text span's ink box in logical points.
type tbox struct {
	s string
	r rectF
	f font.Face
}

// record stores the span's real ink box (glyph bounds, so stacked Vietnamese
// accents and descenders count). For tabular numbers the horizontal extent is
// the drawn cell span [x, right].
func (c *canvas) record(s string, x, right, y float64, f font.Face, cells bool) {
	if c.trace == nil || c.quiet {
		return
	}
	b, _ := font.BoundString(f, s)
	fl := func(v fixed.Int26_6) float64 { return float64(v) / 64 / imgScale }
	r := rectF{x + fl(b.Min.X), y + fl(b.Min.Y), x + fl(b.Max.X), y + fl(b.Max.Y)}
	if cells {
		r.x0, r.x1 = x, right
	}
	*c.trace = append(*c.trace, tbox{s, r, f})
}

func dev(v float64) float64 { return v * imgScale }

func (c *canvas) blend(x, y int, col color.RGBA, a float64) {
	if a <= 0 || !(image.Pt(x, y).In(c.img.Bounds())) {
		return
	}
	if a > 1 {
		a = 1
	}
	i := c.img.PixOffset(x, y)
	p := c.img.Pix
	p[i] = uint8(math.Round(float64(p[i]) + (float64(col.R)-float64(p[i]))*a))
	p[i+1] = uint8(math.Round(float64(p[i+1]) + (float64(col.G)-float64(p[i+1]))*a))
	p[i+2] = uint8(math.Round(float64(p[i+2]) + (float64(col.B)-float64(p[i+2]))*a))
	p[i+3] = 0xFF
}

// roundRect fills an anti-aliased rounded rectangle (signed-distance coverage).
func (c *canvas) roundRect(x, y, w, h, r float64, col color.RGBA) {
	x, y, w, h, r = dev(x), dev(y), dev(w), dev(h), dev(r)
	if r > w/2 {
		r = w / 2
	}
	if r > h/2 {
		r = h / 2
	}
	cx, cy, hx, hy := x+w/2, y+h/2, w/2-r, h/2-r
	for py := int(math.Floor(y)); py < int(math.Ceil(y+h)); py++ {
		for px := int(math.Floor(x)); px < int(math.Ceil(x+w)); px++ {
			qx := math.Abs(float64(px)+0.5-cx) - hx
			qy := math.Abs(float64(py)+0.5-cy) - hy
			ox, oy := math.Max(qx, 0), math.Max(qy, 0)
			d := math.Sqrt(float64(ox*ox)+float64(oy*oy)) + math.Min(math.Max(qx, qy), 0) - r
			c.blend(px, py, col, 0.5-d)
		}
	}
}

func (c *canvas) rect(x, y, w, h float64, col color.RGBA) { c.roundRect(x, y, w, h, 0, col) }

// polygon fills a convex polygon (logical points) with 4×4 supersampling.
func (c *canvas) polygon(fpts [][2]float64, col color.RGBA) {
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, p := range fpts {
		minX, maxX = math.Min(minX, dev(p[0])), math.Max(maxX, dev(p[0]))
		minY, maxY = math.Min(minY, dev(p[1])), math.Max(maxY, dev(p[1]))
	}
	inside := func(sx, sy float64) bool {
		sign := 0.0
		for i := range fpts {
			a, b := fpts[i], fpts[(i+1)%len(fpts)]
			cr := (dev(b[0])-dev(a[0]))*(sy-dev(a[1])) - (dev(b[1])-dev(a[1]))*(sx-dev(a[0]))
			if cr == 0 {
				continue
			}
			if sign == 0 {
				sign = cr
			} else if (sign > 0) != (cr > 0) {
				return false
			}
		}
		return true
	}
	for py := int(math.Floor(minY)); py <= int(math.Ceil(maxY)); py++ {
		for px := int(math.Floor(minX)); px <= int(math.Ceil(maxX)); px++ {
			n := 0
			for j := 0; j < 4; j++ {
				for i := 0; i < 4; i++ {
					if inside(float64(px)+(float64(i)+0.5)/4, float64(py)+(float64(j)+0.5)/4) {
						n++
					}
				}
			}
			c.blend(px, py, col, float64(n)/16)
		}
	}
}

// triangle draws an up (dir>0) or down (dir<0) triangle of width w centred at cx, cy.
func (c *canvas) triangle(cx, cy, w float64, dir int, col color.RGBA) {
	h := w * 0.85
	if dir > 0 {
		c.polygon([][2]float64{{cx - w/2, cy + h/2}, {cx + w/2, cy + h/2}, {cx, cy - h/2}}, col)
	} else {
		c.polygon([][2]float64{{cx - w/2, cy - h/2}, {cx + w/2, cy - h/2}, {cx, cy + h/2}}, col)
	}
}

// warnShape is a warning triangle with an exclamation mark cut out.
func (c *canvas) warnShape(cx, cy, w float64, col, hole color.RGBA) {
	c.triangle(cx, cy, w, 1, col)
	c.rect(cx-0.7, cy-w*0.22, 1.4, w*0.34, hole)
	c.roundRect(cx-0.8, cy+w*0.18, 1.6, 1.6, 0.8, hole)
}

// text draws s with its left edge at x and baseline at y (logical points).
func (c *canvas) text(s string, x, y float64, f font.Face, col color.RGBA) {
	c.record(s, x, 0, y, f, false)
	d := font.Drawer{
		Dst: c.img, Src: image.NewUniform(col), Face: f,
		Dot: fixed.Point26_6{X: fixed.I(int(math.Round(dev(x)))), Y: fixed.I(int(math.Round(dev(y))))},
	}
	d.DrawString(s)
}

func textW(f font.Face, s string) float64 {
	return float64(font.MeasureString(f, s)) / 64 / imgScale
}

func (c *canvas) textRight(s string, right, y float64, f font.Face, col color.RGBA) {
	c.text(s, right-textW(f, s), y, f, col)
}

// digitCell is the widest digit advance, so every digit gets the same cell:
// tabular figures from a font whose digits are proportional.
func digitCell(f font.Face) float64 {
	m := 0.0
	for _, r := range "0123456789" {
		if a, ok := f.GlyphAdvance(r); ok {
			m = math.Max(m, float64(a)/64/imgScale)
		}
	}
	return m
}

func numW(f font.Face, s string) float64 {
	cell, w := digitCell(f), 0.0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			w += cell
		} else {
			w += textW(f, string(r))
		}
	}
	return w
}

// numRight right-aligns s with tabular digits.
func (c *canvas) numRight(s string, right, y float64, f font.Face, col color.RGBA) {
	cell := digitCell(f)
	x := right - numW(f, s)
	c.record(s, x, right, y, f, true)
	c.quiet = true
	defer func() { c.quiet = false }()
	for _, r := range s {
		g := string(r)
		if r >= '0' && r <= '9' {
			c.text(g, x+(cell-textW(f, g))/2, y, f, col)
			x += cell
		} else {
			c.text(g, x, y, f, col)
			x += textW(f, g)
		}
	}
}

// bandClipped fills the band (x,y,w,h) but only inside the rounded card
// (card edge inset 0.5, radius r), anti-aliased, so a zebra stripe follows the
// card's corners instead of poking out of them.
func (c *canvas) bandClipped(x, y, w, h float64, card rectF, r float64, col color.RGBA) {
	cx0, cy0, cx1, cy1 := card.x0+0.5, card.y0+0.5, card.x1-0.5, card.y1-0.5
	r = r - 0.5
	if y >= cy0+r && y+h <= cy1-r {
		c.rect(x, y, w, h, col)
		return
	}
	ccx, ccy := (cx0+cx1)/2, (cy0+cy1)/2
	hw, hh := (cx1-cx0)/2, (cy1-cy0)/2
	px0, px1 := int(math.Floor(dev(x))), int(math.Ceil(dev(x+w)))
	py0, py1 := int(math.Floor(dev(y))), int(math.Ceil(dev(y+h)))
	for py := py0; py < py1; py++ {
		for px := px0; px < px1; px++ {
			lx, ly := (float64(px)+0.5)/imgScale, (float64(py)+0.5)/imgScale
			covX := math.Min(float64(px+1), dev(x+w)) - math.Max(float64(px), dev(x))
			covY := math.Min(float64(py+1), dev(y+h)) - math.Max(float64(py), dev(y))
			if covX <= 0 || covY <= 0 {
				continue
			}
			qx, qy := math.Abs(lx-ccx)-(hw-r), math.Abs(ly-ccy)-(hh-r)
			sd := math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - r
			a := math.Max(0, math.Min(1, 0.5-sd*imgScale))
			c.blend(px, py, col, a*covX*covY)
		}
	}
}
