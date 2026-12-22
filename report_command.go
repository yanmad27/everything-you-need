package main

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	pricetracker "everything-you-need/m/services/price-tracker"
)

// reportCooldown is the minimum gap between two /report runs in one chat.
const reportCooldown = 60 * time.Second

type priceFetcher interface {
	GetAllPrices() (map[string][]pricetracker.Price, error)
}

type historyStore interface {
	GetLastPriceHistory() (*pricetracker.PriceHistory, error)
	ComparePrices(cur, prev map[string][]pricetracker.Price) map[string][]pricetracker.PriceChange
	SavePriceHistory(map[string][]pricetracker.Price) error
}

// sendPriceReport builds the price report and sends it to chatID. It is the
// body of the scheduled price-notification job. saveHistory is false for the
// on-demand command so it does not move the baseline the daily report diffs against.
func sendPriceReport(prices priceFetcher, history historyStore, s photoSender, chatID string, fearGreed *pricetracker.FearGreedSource, retryDelay time.Duration, saveHistory bool) error {
	var allPrices map[string][]pricetracker.Price
	var lastFetchErr error
	maxFetchRetries := 3

	for attempt := 1; attempt <= maxFetchRetries; attempt++ {
		allPrices, lastFetchErr = prices.GetAllPrices()
		if lastFetchErr == nil {
			break
		}

		log.Printf("Attempt %d failed to fetch prices: %v", attempt, lastFetchErr)

		if attempt < maxFetchRetries {
			log.Printf("Retrying price fetch in %v...", retryDelay)
			time.Sleep(retryDelay)
			retryDelay *= 2
		}
	}

	if lastFetchErr != nil {
		log.Printf("Some sources failed after %d attempts: %v", maxFetchRetries, lastFetchErr)
	}

	lastHistory, err := history.GetLastPriceHistory()
	if err != nil {
		log.Printf("Warning: failed to get price history: %v", err)
	}
	var changes map[string][]pricetracker.PriceChange
	if lastHistory != nil {
		changes = history.ComparePrices(allPrices, lastHistory.Prices)
	}

	var fgSrc fearGreedGetter // avoid a typed-nil interface
	if fearGreed != nil {
		fgSrc = fearGreed
	}
	fg, fgOK := fetchFearGreed(fgSrc)
	fgLine := ""
	var fgPtr *pricetracker.FearGreed
	if fgOK {
		fgLine, fgPtr = compactFearGreed(fg), &fg
	}
	vndRate := usdVNDRate(allPrices, sharedP2PRate())
	message := generatePriceNotificationVND(allPrices, changes, lastFetchErr, fgLine, vndRate)

	imgData := newReportImageData(allPrices, changes, fgPtr, vndRate, nowVN())
	err = sendWithPhoto(s, chatID, "price-notification",
		func() ([]byte, error) { return renderReportPNG(imgData) }, message)
	if err != nil {
		return fmt.Errorf("failed to send notification: %w", err)
	}

	if saveHistory {
		if err := history.SavePriceHistory(allPrices); err != nil {
			log.Printf("Warning: failed to save price history: %v", err)
		}
	}
	return nil
}

// reportCommand reports whether text is a bare /report or /report@<this bot>.
func reportCommand(text, botUsername string) bool {
	f := strings.Fields(strings.ToLower(text))
	if len(f) == 0 {
		return false
	}
	c, who, hasAt := strings.Cut(f[0], "@")
	if c != "/report" {
		return false
	}
	return !hasAt || (botUsername != "" && who == strings.ToLower(strings.TrimPrefix(botUsername, "@")))
}

// reportAuthorized: only the chat equal to the numeric telegram.channel_id
// (the scheduled report's recipient). An @name or empty id turns the command off.
func reportAuthorized(chatID int64, channelID string) bool {
	id, err := strconv.ParseInt(strings.TrimSpace(channelID), 10, 64)
	return err == nil && id == chatID
}

// reportLimiter is a per-chat cooldown.
type reportLimiter struct {
	mu   sync.Mutex
	last map[int64]time.Time
	now  func() time.Time
}

func newReportLimiter() *reportLimiter {
	return &reportLimiter{last: map[int64]time.Time{}, now: time.Now}
}

func (l *reportLimiter) allow(chatID int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.now()
	if p, ok := l.last[chatID]; ok && t.Sub(p) < reportCooldown {
		return false
	}
	l.last[chatID] = t
	return true
}

// handleReportCommand returns true when text was a /report command (handled or
// ignored); the caller then stops routing. run sends the report to the chat.
func handleReportCommand(text, botUsername, channelID string, chatID int64, lim *reportLimiter, run func() error) bool {
	if !reportCommand(text, botUsername) {
		return false
	}
	if !reportAuthorized(chatID, channelID) || !lim.allow(chatID) {
		return true // silent ignore
	}
	if err := run(); err != nil {
		log.Printf("report command: %v", err)
	}
	return true
}
