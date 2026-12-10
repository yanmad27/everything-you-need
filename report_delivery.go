package main

import (
	"context"
	"log"
	"time"

	pricetracker "everything-you-need/m/services/price-tracker"
)

func nowVN() time.Time {
	loc, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil {
		loc = time.FixedZone("UTC+7", 7*60*60)
	}
	return time.Now().In(loc)
}

type photoSender interface {
	SendPhoto(chatID string, png []byte) error
	SendToChannelWithMarkdown(channelID, message string) error
}

// sendWithPhoto sends the PNG alone (no caption); on a render or photo failure
// it logs (errors carry no token) and sends the unchanged text message once.
func sendWithPhoto(s photoSender, chatID, what string, render func() ([]byte, error), text string) error {
	png, err := render()
	if err == nil {
		if err = s.SendPhoto(chatID, png); err == nil {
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
