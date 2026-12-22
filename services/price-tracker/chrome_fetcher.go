package pricetracker

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"
)

// chromeOverallTimeout is the hard limit for one browser fetch, launch to DOM.
const chromeOverallTimeout = 30 * time.Second

// chromeRenderWait bounds the wait for the price spans to appear after load.
const chromeRenderWait = 15 * time.Second

// ChromeFetcher renders a page in a throwaway headless Chromium.
type ChromeFetcher struct{}

func NewChromeFetcher() *ChromeFetcher { return &ChromeFetcher{} }

// chromeAllocatorOptions are chromedp's minimal defaults plus the approved
// settings, and nothing else:
//   - AutomationControlled disabled (and chromedp's enable-automation removed,
//     which would undo it);
//   - operational container flags --no-sandbox, --disable-gpu,
//     --disable-dev-shm-usage;
//   - a fresh --user-data-dir per run (deleted by the caller).
//
// The user agent is set from the browser's own after launch (see Fetch).
func chromeAllocatorOptions(userDataDir string) []chromedp.ExecAllocatorOption {
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	return append(opts,
		chromedp.Flag("enable-automation", false),
		chromedp.Flag("disable-blink-features", "AutomationControlled"),
		chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("disable-dev-shm-usage", true),
		chromedp.UserDataDir(userDataDir),
	)
}

// Fetch loads url once and returns the DOM after scripts ran. The browser is
// killed when ctx ends or Fetch returns; the temp profile is removed.
func (ChromeFetcher) Fetch(parent context.Context, url string) (PageResult, error) {
	var res PageResult
	ctx, cancel := context.WithTimeout(parent, chromeOverallTimeout)
	defer cancel()

	dir, err := os.MkdirTemp("", "eyn-chrome-*")
	if err != nil {
		return res, fmt.Errorf("temp profile: %w", err)
	}
	defer os.RemoveAll(dir)

	// Operational only: make the kernel OOM killer pick Chromium, never the bot.
	// Chromium resets oom_score_adj on its own renderers, so inheritance from a
	// launch wrapper is not enough; see chrome_oom.go.
	go watchChromeOOM(ctx, dir)

	actx, acancel := chromedp.NewExecAllocator(ctx, chromeAllocatorOptions(dir)...)
	defer acancel()
	bctx, bcancel := chromedp.NewContext(actx)
	defer bcancel() // closes the tab; the allocator cancel above kills the process

	// Start the browser, read its real UA and send it without "HeadlessChrome".
	v, err := chromedp.CallBrowser(bctx, browser.GetVersion, cdp.Empty{})
	if err != nil {
		return res, fmt.Errorf("start chromium: %w", err)
	}
	res.ChromeVersion = strings.TrimPrefix(strings.TrimPrefix(v.Product, "HeadlessChrome/"), "Chrome/")
	ua := strings.ReplaceAll(v.UserAgent, "HeadlessChrome", "Chrome")
	if _, err := chromedp.Call(bctx, emulation.SetUserAgentOverride, emulation.SetUserAgentOverrideParams{UserAgent: ua}); err != nil {
		return res, fmt.Errorf("set user agent: %w", err)
	}

	resp, err := chromedp.Run(bctx, chromedp.NavigateResponse(url))
	if resp != nil {
		res.Status = int(resp.Status)
	}
	if err != nil && resp == nil {
		return res, err
	}

	// Best-effort wait for the price spans; a block page never has them, so
	// a miss is not an error here: the parser classifies the DOM.
	wctx, wcancel := context.WithTimeout(bctx, chromeRenderWait)
	_ = chromedp.Do(wctx, chromedp.WaitReady(chromedp.CSS("span.gold-price-buy")))
	wcancel()

	if res.WebDriver, err = chromedp.Run(bctx, chromedp.Evaluate[bool](`navigator.webdriver === true`)); err != nil {
		return res, err
	}
	if res.UserAgent, err = chromedp.Run(bctx, chromedp.Evaluate[string](`navigator.userAgent`)); err != nil {
		return res, err
	}
	res.HTML, err = chromedp.Run(bctx, chromedp.OuterHTML(chromedp.CSS("html")))
	return res, err
}
