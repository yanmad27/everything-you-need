package main

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	pricetracker "everything-you-need/m/services/price-tracker"
)

const (
	captionMaxRunes = 1000 // Telegram's hard limit is 1024
	photoParseMode  = "Markdown"
)

func nowVN() time.Time {
	loc, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil {
		loc = time.FixedZone("UTC+7", 7*60*60)
	}
	return time.Now().In(loc)
}

// capText makes upstream text safe inside legacy Markdown: cleanName already
// drops the markers (* _ ` [ ] \) and control characters.
func capText(s string) string { return cleanName(s) }

func clipCaption(lines []string) string {
	out := strings.Join(lines, "\n")
	for utf8.RuneCountInString(out) > captionMaxRunes && len(lines) > 2 {
		lines = append(lines[:len(lines)-2], lines[len(lines)-1])
		out = strings.Join(lines, "\n")
	}
	return out
}

// reportCaption is the short push-notification text for the report photo.
func reportCaption(d imageData) string {
	lines := []string{fmt.Sprintf("📊 *Price Update* — %s", d.Now.Format("15:04 02/01/2006"))}
	for _, src := range sortedKeys(d.Gold) {
		if src != "Doji" {
			continue
		}
		for _, p := range d.Gold[src] {
			if goldRowWanted(p.Type) && strings.Contains(strings.ToLower(p.Type), "sjc") {
				u := goldUnit(src, p)
				if u == "" {
					u = p.Currency
				}
				lines = append(lines, fmt.Sprintf("🥇 %s SJC: mua %s · bán %s (%s)", capText(src), formatPrice(p.BuyPrice), formatPrice(p.SellPrice), capText(u)))
				break
			}
		}
	}
	for _, src := range sortedKeys(d.Crypto) {
		for _, p := range d.Crypto[src] {
			if strings.EqualFold(p.Type, "Bitcoin") {
				l := fmt.Sprintf("₿ BTC %s", formatUSD(p.BuyPrice))
				if v := pricetracker.FormatVNDCompact(p.BuyPrice, d.VNDRate); v != "" && d.VNDRate > 0 {
					l += " " + v
				}
				if t, _ := cryptoChange(p); t != "–" {
					l += " · 24h " + t
				}
				lines = append(lines, l)
			}
		}
	}
	if f := d.FG; f != nil {
		l := fmt.Sprintf("F&G: %d", f.Value)
		if f.Classification != "" && f.ClassificationVN() != "" {
			l += " — " + f.Classification
		}
		if f.Extreme() {
			l = pricetracker.WarnEmoji + " " + l
		}
		lines = append(lines, l)
	}
	lines = append(lines, "🤖 _"+d.Footer+"_")
	return clipCaption(lines)
}

// goldWatchCaption lists each changed product with its buy-price %.
func goldWatchCaption(d imageData) string {
	head := fmt.Sprintf("🟡 *Gold Price Change* — %s", d.Now.Format("15:04 02/01/2006"))
	lines := []string{head}
	const maxItems = 12
	n, extra := 0, 0
	for _, src := range sortedKeys(d.Gold) {
		idx := changeIndex(d.Changes, src)
		for _, p := range d.Gold[src] {
			if n >= maxItems {
				extra++
				continue
			}
			s, _ := changeText(idx[p.Type].BuyChange, true)
			lines = append(lines, fmt.Sprintf("• %s · %s: %s", capText(src), imgDisplayName(p.Type), s))
			n++
		}
	}
	if extra > 0 {
		lines = append(lines, fmt.Sprintf("… và %d sản phẩm khác", extra))
	}
	lines = append(lines, "🤖 _"+d.Footer+"_")
	return clipCaption(lines)
}

type photoSender interface {
	SendPhoto(chatID string, png []byte, caption, parseMode string) error
	SendToChannelWithMarkdown(channelID, message string) error
}

// sendWithPhoto sends the PNG with its caption; on a render or photo failure
// it logs (errors carry no token) and sends the unchanged text message once.
func sendWithPhoto(s photoSender, chatID, what string, render func() ([]byte, error), caption, text string) error {
	png, err := render()
	if err == nil {
		if err = s.SendPhoto(chatID, png, caption, photoParseMode); err == nil {
			return nil
		}
		log.Printf("%s: sendPhoto failed, falling back to text: %v", what, err)
	} else {
		log.Printf("%s: image render failed, falling back to text: %v", what, err)
	}
	return s.SendToChannelWithMarkdown(chatID, text)
}

// fetchFearGreed is the shared Fear & Greed lookup for the text line and the image.
func fetchFearGreed(src fearGreedGetter) (pricetracker.FearGreed, bool) {
	if src == nil {
		return pricetracker.FearGreed{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	f, err := src.Get(ctx)
	if err != nil {
		log.Printf("fear&greed unavailable for price update: %v", err)
		return pricetracker.FearGreed{}, false
	}
	return f, true
}
