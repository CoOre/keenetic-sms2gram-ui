package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"sms2gram-ui/internal/auth"
)

func TestFirstPasswordAndCSRF(t *testing.T) {
	a := app{}
	au := auth.NewAuthenticator("", auth.NewSessionStore(time.Hour))
	h := a.routes(au)
	request := func(method, path, body string, cookies []*http.Cookie, csrf string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://router"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(auth.CSRFHeader, csrf)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	var wg sync.WaitGroup
	results := make(chan *httptest.ResponseRecorder, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- request("POST", "/api/password", `{"new_password":"long-password"}`, nil, "")
		}()
	}
	wg.Wait()
	close(results)
	var cookies []*http.Cookie
	success := 0
	for w := range results {
		switch w.Code {
		case 200:
			success++
			cookies = w.Result().Cookies()
		case 401:
		default:
			t.Fatal(w.Code)
		}
	}
	if success != 1 {
		t.Fatal(success)
	}
	if w := request("POST", "/api/logout", "{}", cookies, ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	var csrf string
	for _, c := range cookies {
		if c.Name == auth.CSRFCookieName {
			csrf = c.Value
		}
		if !c.Secure {
			t.Fatal("insecure cookie")
		}
	}
	if w := request("POST", "/api/password", `{"current_password":"long-password","new_password":"changed-password"}`, cookies, csrf); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := request("GET", "/api/session", "", cookies, ""); w.Code != 401 {
		t.Fatal("previous session still active")
	}
}
func TestChannelSettings(t *testing.T) {
	for _, tc := range []struct {
		name, number, chat string
		tg                 bool
	}{{"both", "+10000000", "-123_4", true}, {"telegram", "", "-123", true}, {"sms", "+10000000", "", false}, {"disabled", "", "", false}} {
		t.Run(tc.name, func(t *testing.T) {
			a := app{opt: t.TempDir()}
			path := filepath.Join(a.opt, configName)
			os.MkdirAll(filepath.Dir(path), 0700)
			raw := []byte("SMS_FORWARD_TO=" + tc.number + "\n# private config\nBOT_TOKEN=\"123:secret\"\nCHAT_ID=\"-55\" # owner\nUNKNOWN=kept\n")
			os.WriteFile(path, raw, 0600)
			c, _ := parseConfig(raw)
			v := change{forwarding: forwarding{Chat: tc.chat, Revision: c.revision, Mark: true}, Telegram: tc.tg}
			b, _ := json.Marshal(v)
			save := func() *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				a.settings(w, httptest.NewRequest("PUT", "/api/forwarding", bytes.NewReader(b)))
				return w
			}
			w := save()
			if w.Code != 200 || strings.Contains(w.Body.String(), "123:secret") {
				t.Fatalf("status %d", w.Code)
			}
			after, _ := os.ReadFile(path)
			updated, _ := parseConfig(after)
			if updated.values["CHAT_ID"] != tc.chat || updated.values["SMS_FORWARD_TO"] != tc.number || (updated.values["BOT_TOKEN"] == "123:secret") != tc.tg || !bytes.Contains(after, []byte(" # owner")) || !bytes.Contains(after, []byte("UNKNOWN=kept")) {
				t.Fatal("incorrect config")
			}
			if save().Code != 409 {
				t.Fatal("stale revision accepted")
			}
			st, _ := os.Stat(path)
			if st.Mode().Perm() != 0600 {
				t.Fatal(st.Mode())
			}
		})
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestInboxIdentityAndPartialFailure(t *testing.T) {
	a := app{opt: t.TempDir(), iface: "UsbLte0", rciURL: "http://fixture", cache: map[string]observation{}, cpmsAt: time.Now()}
	dir := filepath.Join(a.opt, "root/sms2gram")
	os.MkdirAll(dir, 0700)
	os.WriteFile(filepath.Join(dir, "pending_messages.json"), []byte("[{}]"), 0600)
	body := "original SMS"
	available := true
	a.client = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		response := map[string]any{"sms": map[string]any{"list": map[string]any{"messages-count": 1, "sim-free-slots": 2, "sim-total-slots": 15, "messages": map[string]any{"sim-1": message{From: "123", Text: body}}}}}
		b, _ := json.Marshal(response)
		code := 200
		if !available {
			code = 503
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(b))}, nil
	})}
	list := httptest.NewRecorder()
	a.messages(list, httptest.NewRequest("GET", "/api/messages", nil))
	var rows []message
	if json.Unmarshal(list.Body.Bytes(), &rows) != nil || len(rows) != 1 || rows[0].Text != "" {
		t.Fatal("metadata only")
	}
	detail := func() int {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/messages/sim-1?key="+rows[0].Key, nil)
		r.SetPathValue("id", "sim-1")
		a.messages(w, r)
		return w.Code
	}
	if detail() != 200 {
		t.Fatal("missing SMS")
	}
	body = "different SMS"
	if detail() != 409 {
		t.Fatal("slot reuse")
	}
	a.overview(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/overview", nil))
	available = false
	a.sampled = time.Time{}
	a.overview(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/overview", nil))
	if !a.cache["ndms"].Stale || a.cache["ndms"].Value == nil || a.cache["queue"].Value != 1 || a.cache["queue"].Stale {
		t.Fatal(a.cache)
	}
}

func TestChannelChecksUseOnlySelectedDestination(t *testing.T) {
	a := app{opt: t.TempDir(), iface: "UsbLte0", rciURL: "http://router/rci"}
	dir := filepath.Join(a.opt, "root/sms2gram")
	os.MkdirAll(dir, 0700)
	raw := []byte("SMS_FORWARD_TO=+10000000\nCHAT_ID=-123_4\nBOT_TOKEN=123:sample\n")
	os.WriteFile(filepath.Join(dir, "config.conf"), raw, 0600)
	cfg, _ := parseConfig(raw)
	book := testDirectory(t, &a, trustedNumber{Number: "+10000000", Forward: true})
	for _, channel := range []string{"sms", "telegram"} {
		calls := 0
		a.client = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
			calls++
			b, _ := io.ReadAll(r.Body)
			response := `{"sms":{"send":{}}}`
			if channel == "telegram" {
				if r.URL.Host != "api.telegram.org" || !bytes.Contains(b, []byte(`"message_thread_id":4`)) {
					t.Fatal("wrong Telegram destination")
				}
				response = `{"ok":true}`
			} else if r.URL.Host != "router" || !bytes.Contains(b, []byte(`"to":"+10000000"`)) {
				t.Fatal("wrong SMS destination")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
		})}
		payload, _ := json.Marshal(map[string]string{"channel": channel, "revision": cfg.revision, "trusted_revision": book.Revision})
		w := httptest.NewRecorder()
		a.testChannel(w, httptest.NewRequest("POST", "/api/test", bytes.NewReader(payload)))
		if w.Code != 200 || calls != 1 {
			t.Fatal(w.Code, calls)
		}
	}
}

func TestOnlyNewerStableRelease(t *testing.T) {
	for _, tc := range []struct {
		current, latest string
		want            bool
	}{{"dev", "0.1.0", true}, {"v0.1.9", "0.1.10", true}, {"v1.0.0", "0.9.9", false}, {"v1.0.0", "1.0.0", false}} {
		if newerRelease(tc.current, tc.latest) != tc.want {
			t.Fatal(tc)
		}
	}
}

func TestMessagesWithTextNewestFirst(t *testing.T) {
	messages := map[string]message{
		"sim-9": {Timestamp: "Thu Dec 10 14:25:00 2026", Text: "строка 1\nстрока 2"},
		"nv-2":  {Timestamp: "Wed Dec  9 23:59:59 2026", Text: "вчера"},
		"sim-1": {Timestamp: "2026-12-01T10:00:00Z", Text: "первого декабря"},
		"nv-1":  {Timestamp: "Mon Nov 30 12:00:00 2026", Text: "в ноябре"},
		"nv-0":  {Text: "без даты"},
	}
	data, err := json.Marshal(map[string]any{"sms": map[string]any{"list": map[string]any{"messages-count": len(messages), "messages": messages}}})
	if err != nil {
		t.Fatal(err)
	}
	a := app{rciURL: "http://fixture", client: &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})}}
	expected := []string{"sim-9", "nv-2", "sim-1", "nv-1", "nv-0"}
	for query, want := range map[string][]string{"include=text": expected, "include=text&limit=3": expected[:3]} {
		w := httptest.NewRecorder()
		a.messages(w, httptest.NewRequest("GET", "/api/messages?"+query, nil))
		var rows []message
		if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil || len(rows) != len(want) {
			t.Fatalf("%s: expected %d rows, got %d (%v)", query, len(want), len(rows), err)
		}
		for i, id := range want {
			if rows[i].ID != id || rows[i].Text != messages[id].Text {
				t.Fatalf("%s row %d: %+v", query, i, rows[i])
			}
		}
	}
	w := httptest.NewRecorder()
	a.messages(w, httptest.NewRequest("GET", "/api/messages?include=text&limit=-1", nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid limit: %d", w.Code)
	}
}
