package main

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	pricetracker "everything-you-need/m/services/price-tracker"
)

type fakeSender struct {
	photoErr       error
	photos, texts  int
	chat, textChat string
	caption, mode  string
	text           string
	png            []byte
}

func (f *fakeSender) SendPhoto(chatID string, png []byte, caption, mode string) error {
	f.photos++
	f.chat, f.png, f.caption, f.mode = chatID, png, caption, mode
	return f.photoErr
}

func (f *fakeSender) SendToChannelWithMarkdown(chatID, text string) error {
	f.texts++
	f.textChat, f.text = chatID, text
	return nil
}

func okRender() ([]byte, error)  { return []byte("PNG"), nil }
func badRender() ([]byte, error) { return nil, errors.New("boom") }

func TestFallback(t *testing.T) {
	cases := []struct {
		name       string
		render     func() ([]byte, error)
		photoErr   error
		wantPhotos int
		wantTexts  int
	}{
		{"success sends no text", okRender, nil, 1, 0},
		{"render error sends text", badRender, nil, 0, 1},
		{"HTTP 400 sends text once", okRender, errors.New("sendPhoto: HTTP 400: Bad Request"), 1, 1},
		{"ok:false sends text once", okRender, errors.New("sendPhoto: HTTP 200: ok false"), 1, 1},
		{"network error sends text once", okRender, errors.New("sendPhoto: request failed: EOF"), 1, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeSender{photoErr: c.photoErr}
			if err := sendWithPhoto(f, "-100123", "t", c.render, "cap", "TEXT"); err != nil {
				t.Fatal(err)
			}
			if f.photos != c.wantPhotos || f.texts != c.wantTexts {
				t.Fatalf("photos=%d texts=%d", f.photos, f.texts)
			}
			if f.texts == 1 && (f.text != "TEXT" || f.textChat != "-100123") {
				t.Fatalf("fallback text/chat wrong: %q %q", f.text, f.textChat)
			}
			if f.photos == 1 && (f.chat != "-100123" || f.caption != "cap" || f.mode != "Markdown") {
				t.Fatalf("photo args wrong: %q %q %q", f.chat, f.caption, f.mode)
			}
		})
	}
}

func TestFallbackNoData(t *testing.T) {
	f := &fakeSender{}
	err := sendWithPhoto(f, "1", "t", func() ([]byte, error) {
		return renderReportPNG(newReportImageData(nil, nil, nil, 0, imgTestNow))
	}, "c", "T")
	if err != nil || f.texts != 1 || f.photos != 0 {
		t.Fatalf("err=%v photos=%d texts=%d", err, f.photos, f.texts)
	}
}

func balancedMarkdown(s string) bool {
	return strings.Count(s, "*")%2 == 0 && strings.Count(s, "_")%2 == 0 && strings.Count(s, "`") == 0 && !strings.ContainsAny(s, "[]\\")
}

func TestReportCaption(t *testing.T) {
	d := sampleReportData(26500, imgFG(20, "Extreme Fear"))
	c := reportCaption(d)
	t.Logf("report caption:\n%s", c)
	for _, want := range []string{"Price Update", "07:00 27/11/2026", "Doji SJC: mua 12.950 · bán 13.450", "BTC $60,809", "tỷ ₫ · 24h +2.1%", "⚠️ F&G: 20 — Extreme Fear", "Automated update"} {
		if !strings.Contains(c, want) {
			t.Errorf("missing %q", want)
		}
	}
	if utf8.RuneCountInString(c) >= 1024 || !balancedMarkdown(c) {
		t.Errorf("bad caption (len=%d)", utf8.RuneCountInString(c))
	}
	t.Logf("no-VND/neutral caption:\n%s", reportCaption(sampleReportData(0, imgFG(55, "Greed"))))
	nv := reportCaption(sampleReportData(0, imgFG(55, "Greed")))
	if strings.Contains(nv, "₫") || strings.Contains(nv, "⚠️") {
		t.Errorf("no-VND neutral caption wrong: %s", nv)
	}
	t.Logf("extreme greed caption:\n%s", reportCaption(sampleReportData(26500, imgFG(82, "Extreme Greed"))))
}

func TestAlertCaption(t *testing.T) {
	c := goldWatchCaption(sampleAlertData())
	t.Logf("alert caption:\n%s", c)
	for _, want := range []string{"Gold Price Change", "Doji · Vàng Miếng SJC: +1.6%", "Doji · Nhẫn Tròn 9999 Hưng Thịnh Vượng: -3.2%", "Mi Hồng · Vàng Miếng 9999: -2.0%"} {
		if !strings.Contains(c, want) {
			t.Errorf("missing %q", want)
		}
	}
	if utf8.RuneCountInString(c) >= 1024 || !balancedMarkdown(c) {
		t.Errorf("bad caption")
	}
}

func TestCaptionHostileUpstreamAndLength(t *testing.T) {
	var ps []pricetracker.Price
	var ch []pricetracker.PriceChange
	for i := 0; i < 80; i++ {
		n := "VÀNG SJC *_`[x](y)* " + strings.Repeat("Z", 40) + string(rune('A'+i%26))
		ps = append(ps, pricetracker.Price{Type: n, BuyPrice: 1, SellPrice: 1, Currency: "VND"})
		ch = append(ch, pricetracker.PriceChange{Price: ps[i], BuyChange: 2})
	}
	d := newGoldWatchImageData(map[string][]pricetracker.Price{"Src_*": ps}, map[string][]pricetracker.PriceChange{"Src_*": ch}, imgTestNow)
	c := goldWatchCaption(d)
	if utf8.RuneCountInString(c) >= 1024 || !balancedMarkdown(strings.ReplaceAll(strings.ReplaceAll(c, "🤖 _Gold watch (5m)_", ""), "*Gold Price Change*", "")) {
		t.Errorf("hostile caption invalid (len=%d)\n%s", utf8.RuneCountInString(c), c)
	}
}
