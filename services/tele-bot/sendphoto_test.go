package telebot

import (
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type captured struct {
	path   string
	fields map[string]string
	photo  []byte
	ctype  string
}

func capture(t *testing.T, status int, body string) (*httptest.Server, *captured) {
	t.Helper()
	c := &captured{fields: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.path = r.URL.Path
		mt, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if strings.HasPrefix(mt, "multipart/") {
			mr := multipart.NewReader(r.Body, params["boundary"])
			for {
				p, err := mr.NextPart()
				if err != nil {
					break
				}
				b, _ := io.ReadAll(p)
				if p.FormName() == "photo" {
					c.photo, c.ctype = b, p.Header.Get("Content-Type")
				} else {
					c.fields[p.FormName()] = string(b)
				}
			}
		} else {
			var m map[string]any
			_ = json.NewDecoder(r.Body).Decode(&m)
			for k, v := range m {
				c.fields[k], _ = v.(string)
				if _, ok := v.(string); !ok {
					c.fields[k] = "non-string"
				}
			}
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, c
}

func TestSendPhotoSuccessAndRouting(t *testing.T) {
	srv, ph := capture(t, 200, `{"ok":true}`)
	svc := &TeleBotService{botToken: "SECRET-TOKEN", client: srv.Client(), apiBase: srv.URL}
	if err := svc.SendPhoto("-100777", []byte("\x89PNGdata")); err != nil {
		t.Fatal(err)
	}
	if ph.path != "/botSECRET-TOKEN/sendPhoto" || ph.ctype != "image/png" || string(ph.photo) != "\x89PNGdata" {
		t.Fatalf("bad upload: %+v", ph)
	}
	if ph.fields["chat_id"] != "-100777" || len(ph.photo) == 0 {
		t.Fatalf("chat_id/photo missing: %v", ph.fields)
	}
	for _, k := range []string{"caption", "parse_mode"} {
		if _, ok := ph.fields[k]; ok {
			t.Fatalf("photo has %s: %v", k, ph.fields)
		}
	}

	srv2, tx := capture(t, 200, `{"ok":true}`)
	svc2 := &TeleBotService{botToken: "SECRET-TOKEN", client: srv2.Client(), apiBase: srv2.URL}
	if err := svc2.SendToChannelWithMarkdown("-100777", "hello"); err != nil {
		t.Fatal(err)
	}
	if tx.fields["chat_id"] != ph.fields["chat_id"] || ph.fields["chat_id"] != "-100777" {
		t.Fatalf("chat_id differs: text=%q photo=%q", tx.fields["chat_id"], ph.fields["chat_id"])
	}
	for _, k := range []string{"message_thread_id", "reply_to_message_id"} {
		if _, ok := ph.fields[k]; ok {
			t.Errorf("photo has %s", k)
		}
		if _, ok := tx.fields[k]; ok {
			t.Errorf("text has %s", k)
		}
	}
	if len(ph.fields) != 1 {
		t.Errorf("unexpected photo fields: %v", ph.fields)
	}
}

func TestSendPhotoErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"HTTP 400":     {400, `{"ok":false,"description":"Bad Request: wrong file"}`},
		"ok false 200": {200, `{"ok":false,"description":"nope"}`},
		"garbage":      {200, `<html>`},
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := capture(t, tc.status, tc.body)
			svc := &TeleBotService{botToken: "SECRET-TOKEN", client: srv.Client(), apiBase: srv.URL}
			err := svc.SendPhoto("1", []byte("x"))
			if err == nil || strings.Contains(err.Error(), "SECRET-TOKEN") {
				t.Fatalf("err=%v", err)
			}
		})
	}
	srv, _ := capture(t, 200, `{"ok":true}`)
	base := srv.URL
	srv.Close()
	svc := &TeleBotService{botToken: "SECRET-TOKEN", client: &http.Client{}, apiBase: base}
	err := svc.SendPhoto("1", []byte("x"))
	if err == nil || strings.Contains(err.Error(), "SECRET-TOKEN") {
		t.Fatalf("network error leaked or nil: %v", err)
	}
}

func TestSendPhotoRedactsTokenAndBoundsBody(t *testing.T) {
	srv, _ := capture(t, 400, `{"ok":false,"description":"bad url /botSECRET-TOKEN/sendPhoto"}`)
	svc := &TeleBotService{botToken: "SECRET-TOKEN", client: srv.Client(), apiBase: srv.URL}
	err := svc.SendPhoto("1", []byte("x"))
	if err == nil || strings.Contains(err.Error(), "SECRET-TOKEN") || !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("token echoed: %v", err)
	}
	big := `{"ok":true,"pad":"` + strings.Repeat("a", maxPhotoResponse) + `"}`
	srv2, _ := capture(t, 200, big)
	svc2 := &TeleBotService{botToken: "T", client: srv2.Client(), apiBase: srv2.URL}
	if err := svc2.SendPhoto("1", []byte("x")); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("want overflow error, got %v", err)
	}
}
