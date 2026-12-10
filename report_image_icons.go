package main

import (
	"image/color"
	"unicode"
)

const (
	sectionIconS   = 18.0 // section-header icon size (logical pt)
	sectionIconOff = sectionIconS + 7
	coinIconS      = 14.0 // crypto-row coin mark size
	coinIconOff    = coinIconS + 6
	headerIconS    = 28.0
	headerIconOff  = headerIconS + 10
)

var (
	colBTC       = color.RGBA{0xF7, 0x93, 0x1A, 0xFF}
	colETH       = color.RGBA{0x62, 0x7E, 0xEA, 0xFF}
	colBNB       = color.RGBA{0xF3, 0xBA, 0x2F, 0xFF}
	colCoinGrey  = color.RGBA{0x3A, 0x42, 0x55, 0xFF}
	colWhite     = color.RGBA{0xFF, 0xFF, 0xFF, 0xFF}
	colBarTop    = color.RGBA{0xFF, 0xDD, 0x85, 0xFF}
	colBarFront  = color.RGBA{0xF2, 0xB7, 0x3C, 0xFF}
	colBarShadow = color.RGBA{0xC8, 0x8A, 0x1E, 0xFF}
	colCryptoSec = color.RGBA{0x7C, 0x8C, 0xF0, 0xFF}
)

type iconKind int

const (
	iconNone iconKind = iota
	iconGold
	iconCrypto
)

// iconRect is the square an icon of size s occupies when its centre is (cx, cy).
func iconRect(cx, cy, s float64) rectF { return rectF{cx - s/2, cy - s/2, cx + s/2, cy + s/2} }

// goldBar draws a gold ingot (lit top face, front face, shaded base) centred on cx, cy.
func (c *canvas) goldBar(cx, cy, s float64) {
	hw, hh := s*0.5, s*0.3
	fy0, fy1 := cy-hh*0.1, cy+hh
	c.polygon([][2]float64{{cx - hw, fy1}, {cx + hw, fy1}, {cx + hw*0.72, fy0}, {cx - hw*0.72, fy0}}, colBarFront)
	c.polygon([][2]float64{{cx - hw*0.72, fy0}, {cx + hw*0.72, fy0}, {cx + hw*0.5, cy - hh*1.05}, {cx - hw*0.5, cy - hh*1.05}}, colBarTop)
	c.polygon([][2]float64{{cx - hw, fy1}, {cx + hw, fy1}, {cx + hw*0.94, fy1 - s*0.1}, {cx - hw*0.94, fy1 - s*0.1}}, colBarShadow)
}

// cryptoGlyph is the section icon: a coin with an inner ring and a centre mark.
func (c *canvas) cryptoGlyph(cx, cy, s float64) {
	c.roundRect(cx-s/2, cy-s/2, s, s, s/2, colCryptoSec)
	c.roundRect(cx-s*0.36, cy-s*0.36, s*0.72, s*0.72, s*0.36, colCard)
	c.roundRect(cx-s*0.30, cy-s*0.30, s*0.60, s*0.60, s*0.30, colCryptoSec)
	c.polygon([][2]float64{{cx, cy - s*0.2}, {cx + s*0.15, cy}, {cx, cy + s*0.2}, {cx - s*0.15, cy}}, colCard)
}

func (c *canvas) sectionIcon(k iconKind, cx, cy, s float64) {
	switch k {
	case iconGold:
		c.goldBar(cx, cy, s)
	case iconCrypto:
		c.cryptoGlyph(cx, cy, s)
	}
}

func coinLetter(ticker string) string {
	for _, r := range ticker {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return string(unicode.ToUpper(r))
		}
	}
	return "?"
}

// coinMark draws the ticker's coin mark centred on cx, cy: BTC, ETH and BNB
// get their brand-style marks, any other coin a neutral circle with its first letter.
func (c *canvas) coinMark(ticker string, cx, cy, s float64) {
	disc := func(col color.RGBA) { c.roundRect(cx-s/2, cy-s/2, s, s, s/2, col) }
	switch ticker {
	case "BTC":
		disc(colBTC)
		f := face(wBold, s*0.74)
		c.text("B", cx-textW(f, "B")/2, cy+s*0.26, f, colWhite)
		for _, dx := range []float64{-0.09, 0.09} {
			c.rect(cx+s*dx-0.4, cy-s*0.42, 0.8, s*0.13, colWhite)
			c.rect(cx+s*dx-0.4, cy+s*0.29, 0.8, s*0.13, colWhite)
		}
	case "ETH":
		disc(colETH)
		w, h := s*0.2, s*0.3
		c.polygon([][2]float64{{cx, cy - h*1.4}, {cx + w, cy - h*0.1}, {cx, cy + h*0.2}, {cx - w, cy - h*0.1}}, colWhite)
		c.polygon([][2]float64{{cx - w, cy + h*0.3}, {cx, cy + h*0.6}, {cx + w, cy + h*0.3}, {cx, cy + h*1.4}}, mix(colWhite, colETH, 0.25))
	case "BNB":
		disc(colBNB)
		d := s * 0.2
		dark := color.RGBA{0x2B, 0x23, 0x0A, 0xFF}
		c.polygon([][2]float64{{cx, cy - d*1.1}, {cx + d*1.1, cy}, {cx, cy + d*1.1}, {cx - d*1.1, cy}}, dark)
		c.polygon([][2]float64{{cx, cy - d*2.0}, {cx + d*0.5, cy - d*1.5}, {cx, cy - d*1.0}, {cx - d*0.5, cy - d*1.5}}, dark)
		c.polygon([][2]float64{{cx, cy + d*2.0}, {cx + d*0.5, cy + d*1.5}, {cx, cy + d*1.0}, {cx - d*0.5, cy + d*1.5}}, dark)
		c.polygon([][2]float64{{cx - d*2.0, cy}, {cx - d*1.5, cy - d*0.5}, {cx - d*1.0, cy}, {cx - d*1.5, cy + d*0.5}}, dark)
		c.polygon([][2]float64{{cx + d*2.0, cy}, {cx + d*1.5, cy - d*0.5}, {cx + d*1.0, cy}, {cx + d*1.5, cy + d*0.5}}, dark)
	default:
		disc(colCoinGrey)
		l := coinLetter(ticker)
		f := face(wBold, s*0.66)
		c.text(l, cx-textW(f, l)/2, cy+s*0.23, f, colText)
	}
}

func isKnownCoin(ticker string) bool {
	switch ticker {
	case "BTC", "ETH", "BNB":
		return true
	}
	return false
}
