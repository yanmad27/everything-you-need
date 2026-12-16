package chat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"
)

type failSearch struct{}

func (failSearch) Search(context.Context, string, int) ([]WebHit, error) {
	return nil, errors.New("serper status 500: secret-body")
}
func (failSearch) SearchNews(context.Context, string, int) ([]WebHit, error) {
	return nil, errors.New("serper status 500: secret-body")
}

func TestRateDomainsNotAllowlisted(t *testing.T) {
	for _, d := range []string{"webgia.com", "24hmoney.vn", "simplize.vn", "google.com", "vpbank.com.vn"} {
		for _, a := range defaultFetchAllow {
			if d == a {
				t.Fatalf("%s must not be in defaultFetchAllow", d)
			}
		}
	}
	for _, u := range []string{"https://x.webgia.com/foo", "https://simplize.vn/other", "https://webgia.com/lai-suat/abbank/", "https://www.google.com/search?q=lai+suat"} {
		if _, err := (&turn{}).fetchTarget(preState{}, u, defaultFetchAllow); err == nil {
			t.Errorf("%s must be refused on an untainted turn", u)
		}
	}
	for _, u := range rateSourceURLs {
		if got, err := (&turn{}).fetchTarget(preState{}, u, defaultFetchAllow); err != nil || got != u {
			t.Errorf("%s: %q %v", u, got, err)
		}
	}
}

func TestRateSourceFetchTarget(t *testing.T) {
	canon := map[string]string{ // input -> exact URL that must be fetched
		"https://webgia.com/lai-suat/":                        "https://webgia.com/lai-suat/",
		"webgia.com/lai-suat":                                 "https://webgia.com/lai-suat/",
		"http://webgia.com/lai-suat/":                         "https://webgia.com/lai-suat/",
		"https://webgia.com:443/lai-suat/":                    "https://webgia.com/lai-suat/",
		"https://webgia.com:80/lai-suat/":                     "https://webgia.com/lai-suat/",
		"https://WEBGIA.com/lai-suat/":                        "https://webgia.com/lai-suat/",
		"https://webgia.com/lai-suat/?k=secret#f":             "https://webgia.com/lai-suat/",
		"https://24hmoney.vn/lai-suat-gui-ngan-hang?x=secret": "https://24hmoney.vn/lai-suat-gui-ngan-hang",
		"https://24hmoney.vn/lai-suat-gui-ngan-hang/":         "https://24hmoney.vn/lai-suat-gui-ngan-hang",
		"https://simplize.vn/lai-suat-ngan-hang":              "https://simplize.vn/lai-suat-ngan-hang",
	}
	refused := []string{"https://webgia.com/lai-suat//", "https://webgia.com/lai-suat//////", "https://webgia.com:8443/lai-suat/",
		"https://www.google.com/search?q=lai+suat", "https://www.vpbank.com.vn/", "https://evil.test/lai-suat/",
		"https://webgia.com/lai-suat/abbank/", "https://simplize.vn/"}
	for _, override := range [][]string{defaultFetchAllow, {"github.com"}} {
		for _, pre := range []preState{{}, {tainted: true}} {
			for in, want := range canon {
				got, err := (&turn{}).fetchTarget(pre, in, override)
				if err != nil || got != want {
					t.Errorf("%s pre=%+v: got %q err %v, want %q", in, pre, got, err, want)
				}
			}
			for _, u := range refused {
				if got, err := (&turn{}).fetchTarget(pre, u, override); err == nil {
					t.Errorf("%s pre=%+v: must be refused, got %q", u, pre, got)
				}
			}
		}
		// private data in the turn: refused even for the canonical pages
		for _, u := range rateSourceURLs {
			if _, err := (&turn{}).fetchTarget(preState{private: true}, u, override); reasonOf(err) != "private_seen" {
				t.Errorf("private %s override=%v: %v", u, override, err)
			}
		}
	}
}

type ctxSearch struct{ err error }

func (c ctxSearch) Search(context.Context, string, int) ([]WebHit, error)     { return nil, c.err }
func (c ctxSearch) SearchNews(context.Context, string, int) ([]WebHit, error) { return nil, c.err }

func TestSearchTimeoutGetsNoRateHint(t *testing.T) {
	for _, e := range []error{context.DeadlineExceeded, context.Canceled, errTimeout, fmt.Errorf("serper request: %w", context.DeadlineExceeded)} {
		r := newRig(t, func(tl *Tools) { tl.Search = ctxSearch{e} },
			toolStep(call("1", "web_search", `{"query":"x"}`)), textStep("ok"))
		r.ask("tìm")
		if got := r.toolResult(1); strings.Contains(got, "webgia.com") {
			t.Errorf("%v got the rate hint: %q", e, got)
		}
	}
}

func TestSearchFailureKeepsLogReason(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	r := newRig(t, func(tl *Tools) { tl.Search = failSearch{} }, toolStep(call("1", "web_search", `{"query":"x"}`)), textStep("ok"))
	r.ask("tìm")
	if !strings.Contains(buf.String(), "reason=serper_status_500") {
		t.Errorf("log reason lost:\n%s", buf.String())
	}
}

func TestWebSearchFailureNamesRateSources(t *testing.T) {
	r := newRig(t, func(tl *Tools) { tl.Search = failSearch{} },
		toolStep(call("1", "web_search", `{"query":"lãi suất tiết kiệm cao nhất"}`)),
		toolStep(call("2", "fetch_url", `{"url":"https://webgia.com/lai-suat/"}`)),
		textStep("**VPBank cao nhất** (nguồn webgia.com)"))
	r.ask("Ngân hàng nào có lãi suất tiết kiệm cao nhất?")
	got := r.toolResult(1)
	for _, u := range rateSourceURLs {
		if !strings.Contains(got, u) {
			t.Errorf("search failure result lacks %s: %q", u, got)
		}
	}
	if strings.Contains(got, "secret-body") {
		t.Errorf("provider text leaked: %q", got)
	}
	if f := lastTool(r.sc.calls[2]); !strings.Contains(f, "page of https://webgia.com/lai-suat/") {
		t.Errorf("fetch after failed search refused: %q", f)
	}
	if len(r.snd.md) != 1 {
		t.Errorf("no final answer: %v", r.snd.md)
	}
	for _, u := range rateSourceURLs {
		if !strings.Contains(r.sc.sys[0], u) {
			t.Errorf("system prompt lacks %s", u)
		}
	}
}

func TestGoogleStillBlockedAfterSearchFailure(t *testing.T) {
	r := newRig(t, func(tl *Tools) { tl.Search = failSearch{} },
		toolStep(call("1", "web_search", `{"query":"x"}`)),
		toolStep(call("2", "fetch_url", `{"url":"https://www.google.com/search?q=lai+suat"}`)),
		textStep("ok"))
	r.ask("lãi suất?")
	if f := lastTool(r.sc.calls[2]); strings.Contains(f, "page of") {
		t.Errorf("google fetched: %q", f)
	}
}
