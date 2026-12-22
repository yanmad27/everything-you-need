package main

import (
	"testing"
	"time"

	pricetracker "everything-you-need/m/services/price-tracker"
)

type fakePrices struct{}

func (fakePrices) GetAllPrices() (map[string][]pricetracker.Price, error) {
	return map[string][]pricetracker.Price{}, nil
}

type fakeHistory struct{ saved int }

func (*fakeHistory) GetLastPriceHistory() (*pricetracker.PriceHistory, error) { return nil, nil }
func (*fakeHistory) ComparePrices(c, p map[string][]pricetracker.Price) map[string][]pricetracker.PriceChange {
	return nil
}
func (h *fakeHistory) SavePriceHistory(map[string][]pricetracker.Price) error { h.saved++; return nil }

type cmdSender struct{ photos, texts []string }

func (f *cmdSender) SendPhoto(chatID string, _ []byte) error {
	f.photos = append(f.photos, chatID)
	return nil
}
func (f *cmdSender) SendToChannelWithMarkdown(chatID, _ string) error {
	f.texts = append(f.texts, chatID)
	return nil
}
func (f *cmdSender) total() int { return len(f.photos) + len(f.texts) }

const testChannel = "-1002923319232"
const testChat int64 = -1002923319232

func runner(s *cmdSender, h *fakeHistory, save bool) func(string) error {
	return func(id string) error {
		return sendPriceReport(fakePrices{}, h, s, id, nil, time.Millisecond, save)
	}
}

func TestReportCommandAuthorizedSendsOnceToRequestingChat(t *testing.T) {
	s, h := &cmdSender{}, &fakeHistory{}
	run := runner(s, h, false)
	ok := handleReportCommand("/report", "", testChannel, testChat, newReportLimiter(), func() error { return run("-1002923319232") })
	if !ok || s.total() != 1 {
		t.Fatalf("handled=%v sends=%d", ok, s.total())
	}
	if got := append(s.photos, s.texts...)[0]; got != testChannel {
		t.Fatalf("sent to %s", got)
	}
	if h.saved != 0 {
		t.Fatal("on-demand report must not save history")
	}
}

func TestReportCommandOtherChatOrOffGetsNothing(t *testing.T) {
	for _, ch := range []string{testChannel, "@mychannel", ""} {
		s := &cmdSender{}
		run := runner(s, &fakeHistory{}, false)
		chat := int64(12345)
		if ch != testChannel {
			chat = testChat
		}
		if !handleReportCommand("/report", "", ch, chat, newReportLimiter(), func() error { return run("x") }) {
			t.Fatal("command must still be consumed")
		}
		if s.total() != 0 {
			t.Fatalf("channel %q: unauthorized send", ch)
		}
	}
}

func TestReportCommandCooldown(t *testing.T) {
	s := &cmdSender{}
	run := runner(s, &fakeHistory{}, false)
	lim := newReportLimiter()
	now := time.Now()
	lim.now = func() time.Time { return now }
	call := func() {
		handleReportCommand("/report", "", testChannel, testChat, lim, func() error { return run("c") })
	}
	call()
	now = now.Add(reportCooldown - time.Second)
	call()
	if s.total() != 1 {
		t.Fatalf("sends=%d, want 1 within cooldown", s.total())
	}
	now = now.Add(2 * time.Second)
	call()
	if s.total() != 2 {
		t.Fatalf("sends=%d, want 2 after cooldown", s.total())
	}
}

func TestReportCommandRouting(t *testing.T) {
	cases := map[string]bool{
		"/report": true, "/report@PinkBot": true, "/REPORT@pinkbot extra": true,
		"/report@other": false, "report": false, "/reports": false, "": false,
	}
	for in, want := range cases {
		if got := reportCommand(in, "@PinkBot"); got != want {
			t.Errorf("%q: got %v want %v", in, got, want)
		}
	}
	if reportCommand("/report@PinkBot", "") {
		t.Error("suffixed command with unknown bot username must not match")
	}
}

func TestSendPriceReportCronPathSavesHistoryAndSendsToChannel(t *testing.T) {
	s, h := &cmdSender{}, &fakeHistory{}
	if err := sendPriceReport(fakePrices{}, h, s, testChannel, nil, time.Millisecond, true); err != nil {
		t.Fatal(err)
	}
	if s.total() != 1 || h.saved != 1 {
		t.Fatalf("sends=%d saved=%d", s.total(), h.saved)
	}
	if got := append(s.photos, s.texts...)[0]; got != testChannel {
		t.Fatalf("sent to %s", got)
	}
}
