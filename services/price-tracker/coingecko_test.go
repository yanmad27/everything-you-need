package pricetracker

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
)

const geckoFixture = `{"bitcoin":{"usd":60809,"usd_24h_change":2.1234},"ethereum":{"usd":1845.5,"usd_24h_change":-1.3},"binancecoin":{"usd":598}}`

func TestCoinGecko24hChange(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		_, _ = w.Write([]byte(geckoFixture))
	}))
	defer srv.Close()
	src := NewCoinGeckoSource(srv.URL + "/api/v3/simple/price?ids=bitcoin,ethereum,binancecoin&vs_currencies=usd")
	prices, err := src.GetPrices()
	if err != nil {
		t.Fatal(err)
	}
	q, _ := http.NewRequest("GET", "http://x/?"+gotQuery, nil)
	if q.URL.Query().Get("include_24hr_change") != "true" || q.URL.Query().Get("vs_currencies") != "usd" || q.URL.Query().Get("ids") != "bitcoin,ethereum,binancecoin" {
		t.Fatalf("query %q", gotQuery)
	}
	sort.Slice(prices, func(i, j int) bool { return prices[i].Type < prices[j].Type })
	if len(prices) != 3 {
		t.Fatalf("got %d", len(prices))
	}
	want := []struct {
		typ, unit string
		usd       float64
		ch        *float64
	}{{"BNB", "BNB", 598, nil}, {"Bitcoin", "BTC", 60809, f64(2.1234)}, {"Ethereum", "ETH", 1845.5, f64(-1.3)}}
	for i, w := range want {
		p := prices[i]
		if p.Type != w.typ || p.Unit != w.unit || p.BuyPrice != w.usd || p.SellPrice != w.usd || p.Currency != "USD" || p.Source != "coingecko" {
			t.Errorf("existing fields changed: %+v", p)
		}
		if (p.Change24h == nil) != (w.ch == nil) || (w.ch != nil && *p.Change24h != *w.ch) {
			t.Errorf("%s change24h = %v", p.Type, p.Change24h)
		}
	}
}

func f64(v float64) *float64 { return &v }

func TestWithChange24hOnlyWhenKeyAbsent(t *testing.T) {
	for _, keep := range []string{
		"http://x/p?ids=a&include_24hr_change=false",
		"http://x/p?ids=a&include_24hr_change=",
		"http://x/p?ids=a&include_24hr_change",
	} {
		if got := withChange24h(keep); got != keep {
			t.Errorf("%q rewritten to %q", keep, got)
		}
	}
	if got := withChange24h("http://x/p?ids=a"); !strings.Contains(got, "include_24hr_change=true") || !strings.Contains(got, "ids=a") {
		t.Fatal(got)
	}
}

func TestPriceHistoryBackwardCompatible(t *testing.T) {
	old := `{"timestamp":"2026-11-26T00:00:00Z","prices":{"CoinGecko":[{"type":"Bitcoin","buy_price":60000,"sell_price":60000,"unit":"BTC","currency":"USD","source":"coingecko","timestamp":"2026-11-26T00:00:00Z"}]}}`
	var h PriceHistory
	if err := json.Unmarshal([]byte(old), &h); err != nil {
		t.Fatal(err)
	}
	if h.Prices["CoinGecko"][0].Change24h != nil {
		t.Fatal("old history must decode with nil Change24h")
	}
	out, _ := json.Marshal(Price{Type: "x"})
	if strings.Contains(string(out), "change_24h") {
		t.Fatalf("nil Change24h must be omitted: %s", out)
	}
	out, _ = json.Marshal(Price{Type: "x", Change24h: f64(1.5)})
	if !strings.Contains(string(out), `"change_24h":1.5`) {
		t.Fatal(string(out))
	}
	svc := &PriceHistoryService{}
	cur := map[string][]Price{"CoinGecko": {{Type: "Bitcoin", BuyPrice: 66000, SellPrice: 66000, Change24h: f64(2)}}}
	ch := svc.ComparePrices(cur, h.Prices)
	if len(ch["CoinGecko"]) != 1 || ch["CoinGecko"][0].BuyChange < 9.99 || ch["CoinGecko"][0].BuyChange > 10.01 {
		t.Fatalf("%+v", ch)
	}
}
