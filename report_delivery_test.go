package main

import (
	"errors"
	"testing"
)

type fakeSender struct {
	photoErr       error
	photos, texts  int
	chat, textChat string
	text           string
	png            []byte
}

func (f *fakeSender) SendPhoto(chatID string, png []byte) error {
	f.photos++
	f.chat, f.png = chatID, png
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
			if err := sendWithPhoto(f, "-100123", "t", c.render, "TEXT"); err != nil {
				t.Fatal(err)
			}
			if f.photos != c.wantPhotos || f.texts != c.wantTexts {
				t.Fatalf("photos=%d texts=%d", f.photos, f.texts)
			}
			if f.texts == 1 && (f.text != "TEXT" || f.textChat != "-100123") {
				t.Fatalf("fallback text/chat wrong: %q %q", f.text, f.textChat)
			}
			if f.photos == 1 && (f.chat != "-100123") {
				t.Fatalf("photo chat wrong: %q", f.chat)
			}
		})
	}
}

func TestFallbackNoData(t *testing.T) {
	f := &fakeSender{}
	err := sendWithPhoto(f, "1", "t", func() ([]byte, error) {
		return renderReportPNG(newReportImageData(nil, nil, nil, 0, imgTestNow))
	}, "T")
	if err != nil || f.texts != 1 || f.photos != 0 {
		t.Fatalf("err=%v photos=%d texts=%d", err, f.photos, f.texts)
	}
}
