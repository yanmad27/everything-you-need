package pricetracker

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type CoinGeckoSource struct {
	apiUrl string
	client *http.Client
}

type CoinGeckoResponse map[string]CoinGeckoPrice

type CoinGeckoPrice struct {
	USD          float64  `json:"usd"`
	USD24hChange *float64 `json:"usd_24h_change"`
}

// withChange24h adds include_24hr_change=true to the request only when the key is absent (even an empty value is kept as configured).
func withChange24h(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	if q.Has("include_24hr_change") {
		return raw
	}
	q.Set("include_24hr_change", "true")
	u.RawQuery = q.Encode()
	return u.String()
}

func NewCoinGeckoSource(apiUrl string) *CoinGeckoSource {
	return &CoinGeckoSource{
		apiUrl: apiUrl,
		client: &http.Client{Timeout: 10 * time.Second},
	}
}

func (c *CoinGeckoSource) GetSourceName() string {
	return "CoinGecko"
}

func (c *CoinGeckoSource) GetPrices() ([]Price, error) {
	resp, err := c.client.Get(withChange24h(c.apiUrl))
	if err != nil {
		return []Price{}, fmt.Errorf("failed to fetch from CoinGecko API: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return []Price{}, fmt.Errorf("CoinGecko API returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return []Price{}, fmt.Errorf("failed to read response body: %w", err)
	}

	var coinGeckoResp CoinGeckoResponse
	if err := json.Unmarshal(body, &coinGeckoResp); err != nil {
		return []Price{}, fmt.Errorf("failed to parse CoinGecko response: %w", err)
	}

	var prices []Price
	timestamp := time.Now().UTC()

	coinNameMap := map[string]string{
		"bitcoin":     "Bitcoin",
		"ethereum":    "Ethereum",
		"binancecoin": "BNB",
	}

	coinUnitMap := map[string]string{
		"bitcoin":     "BTC",
		"ethereum":    "ETH",
		"binancecoin": "BNB",
	}

	for coinId, priceData := range coinGeckoResp {
		if priceData.USD > 0 {
			displayName := coinNameMap[coinId]
			if displayName == "" {
				displayName = strings.Title(coinId)
			}

			unit := coinUnitMap[coinId]
			if unit == "" {
				unit = strings.ToUpper(coinId[:3])
			}

			prices = append(prices, Price{
				Type:      displayName,
				BuyPrice:  priceData.USD,
				SellPrice: priceData.USD,
				Unit:      unit,
				Currency:  "USD",
				Source:    "coingecko",
				Timestamp: timestamp,
				Change24h: finiteOrNil(priceData.USD24hChange),
			})
		}
	}

	return prices, nil
}

func finiteOrNil(v *float64) *float64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
		return nil
	}
	return v
}
