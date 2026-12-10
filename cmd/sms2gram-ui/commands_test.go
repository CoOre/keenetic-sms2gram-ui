package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSMSDispatch(t *testing.T) {
	for _, scenario := range []string{"accepted", "ping", "ping_foreign", "empty_ack", "still_present", "foreign", "unknown", "disabled", "multipart", "expired", "future", "invalid_time", "reused", "invalid_argument", "delete_failed", "reply_failed"} {
		t.Run(scenario, func(t *testing.T) {
			var calls atomic.Int32
			dest := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				b, _ := io.ReadAll(r.Body)
				if r.Method != "POST" || string(b) != `{"value":22}` || r.URL.Path != "/set/22" || r.URL.Query().Get("value") != "22" || r.Header.Get("Authorization") != "Bearer private" {
					t.Errorf("incorrect request")
				}
				w.WriteHeader(204)
			})
			m := message{From: "1234567", Text: "/temperature 22", Timestamp: time.Now().Format(time.RFC3339), Parts: 1, TotalParts: 1}
			switch scenario {
			case "foreign", "ping_foreign":
				m.From = "9876543"
			case "unknown":
				m.Text = "/reboot"
			case "expired":
				m.Timestamp = time.Now().Add(-601 * time.Second).Format(time.RFC3339)
			case "future":
				m.Timestamp = time.Now().Add(time.Minute).Format(time.RFC3339)
			case "multipart":
				m.TotalParts = 2
			case "invalid_time":
				m.Timestamp = ""
			case "invalid_argument":
				m.Text = "/temperature 40"
			}
			a := app{opt: t.TempDir(), iface: "UsbLte0", rciURL: "http://fixture"}
			dir := a.commandFile("")
			os.MkdirAll(dir, 0700)
			maxVal := float64(28)
			rule := smsCommand{Name: "/temperature", Kind: "http", Enabled: scenario != "disabled", Reply: true, Params: []parameter{{Name: "value", Kind: "number", Max: &maxVal}}, URL: "http://device/set/{{value}}?value={{value}}", Method: "POST", Format: "json", Body: `{"value":"{{value}}"}`, Headers: map[string]string{"Authorization": "Bearer private"}}
			if scenario == "ping" || scenario == "ping_foreign" {
				m.Text = "/ping 192.168.1.10"
				rule = smsCommand{Name: "/ping", Kind: "ping", Enabled: true, Reply: true}
				installTestPing(t, a.opt, "ping", "192.168.1.10", pingPartial, "0")
			}
			initial, _ := a.loadCommands()
			testDirectory(t, &a, trustedNumber{Number: "+1234567", Commands: true}, trustedNumber{Number: "+9876543", Forward: true})
			cfg := commandSettings{Commands: []smsCommand{rule}, Revision: initial.Revision}
			body, _ := json.Marshal(cfg)
			save := func() int {
				w := httptest.NewRecorder()
				a.commands(w, httptest.NewRequest("PUT", "/api/commands", bytes.NewReader(body)))
				return w.Code
			}
			if save() != 200 || save() != 409 {
				t.Fatal("save or revision check")
			}
			info, err := os.Stat(filepath.Join(a.opt, "etc/ndm/sms.d/00-ui-commands.sh"))
			if err != nil || info.Mode().Perm() != 0700 {
				t.Fatal("missing hook")
			}
			var reads, deletes, replies atomic.Int32
			a.client = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "device" {
					w := httptest.NewRecorder()
					dest.ServeHTTP(w, r)
					return w.Result(), nil
				}
				b, _ := io.ReadAll(r.Body)
				raw := string(b)
				var res []byte
				switch {
				case strings.Contains(raw, `"list"`):
					if !strings.Contains(raw, `"id"`) {
						if scenario == "empty_ack" {
							res = []byte(`{"sms":{"list":{"messages-count":0}}}`)
						} else {
							res = []byte(`{"sms":{"list":{"messages-count":1,"messages":{"sim-1":{}}}}}`)
						}
						break
					}
					copy := m
					if reads.Add(1) > 1 && scenario == "reused" {
						copy.Text = "new message"
					}
					res, _ = json.Marshal(map[string]any{"sms": map[string]any{"list": inbox{Messages: map[string]message{"sim-1": copy}}}})
				case strings.Contains(raw, `"delete"`):
					deletes.Add(1)
					res = []byte(`{"sms":{"delete":[{}]}}`)
					if scenario == "empty_ack" || scenario == "still_present" {
						res = []byte(`{"sms":{}}`)
					}
					if scenario == "delete_failed" {
						res = []byte(`{"sms":{"delete":[{"status":"error"}]}}`)
					}
				case strings.Contains(raw, `"send"`):
					replies.Add(1)
					if scenario == "ping" && !strings.Contains(raw, `"message":"/ping 192.168.1.10: 2/3, среднее 24 мс"`) {
						t.Errorf("unexpected ping SMS %s", raw)
					}
					if !strings.Contains(raw, `"to":"+1234567"`) || strings.Contains(raw, "private") {
						t.Error("wrong reply")
					}
					res = []byte(`{"sms":{"send":{}}}`)
					if scenario == "reply_failed" {
						res = []byte(`{}`)
					}
				default:
					t.Error("unexpected RCI operation")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(res))}, nil
			})}
			var wg sync.WaitGroup
			for i := 0; i < 2; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if e := a.handleSMS(context.Background(), "sim-1"); e != nil {
						t.Error(e)
					}
				}()
			}
			wg.Wait()
			var wantCalls, wantDeletes, wantReplies int32
			var result string
			switch scenario {
			case "ping":
				wantDeletes, wantReplies = 1, 1
				result = "2/3, среднее 24 мс"
			case "accepted", "empty_ack":
				wantCalls, wantDeletes, wantReplies = 1, 1, 1
				result = "HTTP 204"
			case "reply_failed":
				wantCalls, wantDeletes, wantReplies = 1, 1, 1
				result = "Ответная SMS не подтверждена"
			case "invalid_argument":
				wantDeletes, wantReplies = 1, 1
				result = "диапазона"
			case "delete_failed", "still_present":
				wantDeletes = 1
				result = "Удаление SMS не подтверждено"
			case "reused":
				result = "Сообщение изменилось"
			}
			if calls.Load() != wantCalls || deletes.Load() != wantDeletes || replies.Load() != wantReplies {
				t.Fatalf("calls=%d deletes=%d replies=%d", calls.Load(), deletes.Load(), replies.Load())
			}
			entries, e := a.history()
			if e != nil || len(entries) > 1 || ((result != "") != (len(entries) == 1)) || len(entries) > 0 && !strings.Contains(entries[0].Result, result) {
				t.Fatal(entries, e)
			}
		})
	}
}
func TestCommandTemplateBoundaries(t *testing.T) {
	c := smsCommand{Name: "/set", Kind: "http", Method: "PATCH", URL: "http://service/{{word}}?q={{word}}", Format: "json", Body: `{"a":["{{word}}","{{n}}"]}`, Params: []parameter{{Name: "word", Kind: "word"}, {Name: "n", Kind: "number"}}}
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
	word := `a&b#"{{n}}%`
	req, e := c.request(context.Background(), map[string]any{"word": word, "n": json.Number("2")})
	if e != nil || req.URL.Host != "service" || req.URL.Path != "/"+word || req.URL.Query().Get("q") != word {
		t.Fatal(e)
	}
	var got struct{ A []any }
	if json.NewDecoder(req.Body).Decode(&got) != nil || len(got.A) != 2 || got.A[0] != word || got.A[1] != float64(2) {
		t.Fatal(got)
	}
	c.URL = "https://{{word}}/"
	if c.validate() == nil {
		t.Fatal("dynamic host")
	}
	c.Name = "/reboot"
	c.URL = "https://service/"
	if c.validate() == nil {
		t.Fatal("reserved command")
	}
	p := parameter{Name: "mode", Kind: "choice", Choices: []string{"on", "off"}}
	if _, e = p.parse("ON"); e == nil {
		t.Fatal("unknown choice")
	}
	mac, _ := net.ParseMAC("00:11:22:33:44:55")
	packet := magicPacket(mac)
	if !bytes.Equal(packet[:6], bytes.Repeat([]byte{255}, 6)) || !bytes.Equal(packet[6:], bytes.Repeat(mac, 16)) {
		t.Fatal("bad wake packet")
	}
	now := time.Now()
	if !freshSMS(now.Add(-600*time.Second)) || freshSMS(now.Add(-601*time.Second)) {
		t.Fatal("freshness boundary")
	}
}
func TestHTTPUnknownOutcome(t *testing.T) {
	tr := transport(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() })
	c := smsCommand{Kind: "http", Method: "POST", URL: "http://device", Format: "none"}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if got := c.run(ctx, nil, &app{client: &http.Client{Transport: tr}}); got != "Результат HTTP-запроса неизвестен" {
		t.Fatal(got)
	}
}

func TestPreserveOtherNDMSHooks(t *testing.T) {
	a := app{opt: t.TempDir(), iface: "UsbLte0"}
	path := filepath.Join(a.opt, "etc/ndm/sms.d/00-ui-commands.sh")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n# local hook"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := a.installCommandHook(); err == nil {
		t.Fatal("overwrote a local hook")
	}
	b, _ := os.ReadFile(path)
	if string(b) != "#!/bin/sh\n# local hook" {
		t.Fatal("hook changed")
	}
}

func TestWakeDevices(t *testing.T) {
	pc := wakeDevice{Name: "pc", MAC: "00:11:22:33:44:55"}
	nas := wakeDevice{Name: "NAS", MAC: "02:22:33:44:55:66"}
	cmd := smsCommand{Name: "/wake", Kind: "wol", Broadcast: "192.168.1.255", Devices: []wakeDevice{pc, nas}}
	if err := cmd.validate(); err != nil {
		t.Fatal(err)
	}
	for alias, want := range map[string]wakeDevice{"pc": pc, "NAS": nas, "nas": nas} {
		got, err := cmd.wakeTarget([]string{alias})
		if err != nil || got != want {
			t.Fatalf("%s resolved to %+v (%v)", alias, got, err)
		}
	}
	for _, args := range [][]string{nil, {"unknown"}, {"pc", "NAS"}, {pc.MAC}} {
		if _, err := cmd.wakeTarget(args); err == nil {
			t.Fatal("unexpected target for", args)
		}
	}
	cmd.MAC = pc.MAC
	target, err := cmd.wakeTarget(nil)
	if err != nil || target.MAC != pc.MAC {
		t.Fatal("legacy default missing")
	}
	for _, bad := range []wakeDevice{{Name: "Pc", MAC: nas.MAC}, {Name: "with space", MAC: nas.MAC}, {Name: "other", MAC: "bad"}} {
		cmd.Devices = []wakeDevice{pc, bad}
		if cmd.validate() == nil {
			t.Fatal("accepted invalid device", bad)
		}
	}
	cmd.Devices = nil
	if err := cmd.validate(); err != nil {
		t.Fatal("legacy command rejected", err)
	}
	cmd.MAC = ""
	if cmd.validate() == nil {
		t.Fatal("accepted empty device list")
	}
}
