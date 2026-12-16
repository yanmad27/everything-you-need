package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type failSearch struct{}

func (failSearch) Search(context.Context, string, int) ([]WebHit, error) {
	return nil, errors.New("serper status 403: secret-body")
}
func (failSearch) SearchNews(context.Context, string, int) ([]WebHit, error) {
	return nil, errors.New("serper status 403: secret-body")
}

func TestRateDomainsAllowlist(t *testing.T) {
	want := map[string]bool{"webgia.com": true, "24hmoney.vn": true, "simplize.vn": true}
	for _, d := range defaultFetchAllow {
		delete(want, d)
		if strings.HasPrefix(d, ".") || strings.Contains(d, "*") || !strings.Contains(d, ".") {
			t.Fatalf("not a named domain: %q", d)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing rate domains: %v", want)
	}
	for _, d := range []string{"google.com", "vpbank.com.vn", "www.agribank.com.vn", "vietcombank.com.vn"} {
		for _, a := range defaultFetchAllow {
			if d == a {
				t.Fatalf("%s must stay off the allowlist", d)
			}
		}
	}
}

func TestRateSourceFetchTarget(t *testing.T) {
	ok := []string{"https://webgia.com/lai-suat/", "webgia.com/lai-suat", "https://24hmoney.vn/lai-suat-gui-ngan-hang?x=secret", "https://simplize.vn/lai-suat-ngan-hang"}
	always := []string{"https://www.google.com/search?q=lai+suat", "https://www.vpbank.com.vn/", "https://www.agribank.com.vn/lai-suat", "https://evil.test/lai-suat/"}
	taintedOnly := []string{"https://webgia.com/lai-suat/abbank/", "https://webgia.com/other"}
	for _, override := range [][]string{defaultFetchAllow, {"github.com"}} {
		for _, pre := range []preState{{}, {tainted: true}} {
			for _, u := range ok {
				got, err := (&turn{}).fetchTarget(pre, u, override)
				if err != nil || strings.Contains(got, "?") {
					t.Errorf("%s pre=%+v allow=%v: %q %v", u, pre, override, got, err)
				}
			}
			for _, u := range always {
				if _, err := (&turn{}).fetchTarget(pre, u, override); err == nil {
					t.Errorf("%s pre=%+v: must be refused", u, pre)
				}
			}
		}
		// after web_search tainted the turn, other paths on a rate domain stay refused
		for _, u := range taintedOnly {
			if _, err := (&turn{}).fetchTarget(preState{tainted: true}, u, override); err == nil {
				t.Errorf("%s tainted: must be refused", u)
			}
		}
	}
	// private data in the turn: the rate pages are refused too
	if _, err := (&turn{}).fetchTarget(preState{private: true}, "https://webgia.com/lai-suat/", defaultFetchAllow); reasonOf(err) != "private_seen" {
		t.Errorf("private: %v", err)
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
