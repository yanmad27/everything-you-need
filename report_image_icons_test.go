package main

import (
	"image"
	"image/color"
	"testing"

	pricetracker "everything-you-need/m/services/price-tracker"
)

func iconCanvas() *canvas {
	img := image.NewRGBA(image.Rect(0, 0, 80*imgScale, 40*imgScale))
	cv := &canvas{img: img}
	cv.rect(0, 0, 80, 40, colCard)
	return cv
}

func (c *canvas) px(x, y float64) color.RGBA { return c.img.RGBAAt(int(dev(x)), int(dev(y))) }

func TestCoinMarks(t *testing.T) {
	if err := loadFonts(); err != nil {
		t.Fatal(err)
	}
	renderMu.Lock()
	defer renderMu.Unlock()
	for tk, want := range map[string]color.RGBA{"BTC": colBTC, "ETH": colETH, "BNB": colBNB, "PEPE": colCoinGrey, "": colCoinGrey} {
		cv := iconCanvas()
		cv.coinMark(tk, 20, 20, coinIconS)
		if got := cv.px(20-coinIconS*0.45, 20); got != want {
			t.Errorf("%q: disc colour %v, want %v", tk, got, want)
		}
		if cv.px(20+coinIconS, 20) != colCard {
			t.Errorf("%q: icon bleeds outside its box", tk)
		}
	}
	if isKnownCoin("PEPE") || !isKnownCoin("BTC") || coinLetter("pepe") != "P" || coinLetter("") != "?" {
		t.Error("fallback selection wrong")
	}
}

func TestSectionIconsDrawn(t *testing.T) {
	for _, k := range []iconKind{iconGold, iconCrypto} {
		cv := iconCanvas()
		cv.sectionIcon(k, 20, 20, sectionIconS)
		n := 0
		for y := 10.0; y < 30; y += 0.5 {
			for x := 10.0; x < 30; x += 0.5 {
				if cv.px(x, y) != colCard {
					n++
				}
			}
		}
		if n < 100 {
			t.Errorf("icon %d not drawn (%d px)", k, n)
		}
	}
}

func TestIconsDoNotCollideWithText(t *testing.T) {
	if err := loadFonts(); err != nil {
		t.Fatal(err)
	}
	renderMu.Lock()
	defer renderMu.Unlock()
	eU := cryptoPriceEdge(true)
	for _, c := range []struct{ typ, unit string }{{"Bitcoin", "BTC"}, {"Ethereum", "ETH"}, {"BNB", "BNB"}, {"Pepe", "PEPE"},
		{"Wrapped Staked Ethereum Liquid Restaking Token", "WSTETH"}} {
		L := layoutCryptoRow(pricetracker.Price{Type: c.typ, Unit: c.unit, BuyPrice: 1234.5, Currency: "USD"}, eU)
		if L.off == 0 && c.unit != "WSTETH" {
			t.Errorf("%s: icon unexpectedly dropped", c.typ)
		}
		if L.iconBox.x1 > L.tickerBox.x0 || L.iconBox.intersects(L.priceBox) {
			t.Errorf("%s: icon %+v collides with ticker %+v / price %+v", c.typ, L.iconBox, L.tickerBox, L.priceBox)
		}
		for _, nb := range L.nameBoxes {
			if L.iconBox.intersects(nb) {
				t.Errorf("%s: icon overlaps name", c.typ)
			}
		}
	}
	if sectionIconOff <= sectionIconS || headerIconOff <= headerIconS || coinIconOff <= coinIconS {
		t.Error("icon offsets leave no gap")
	}
}
