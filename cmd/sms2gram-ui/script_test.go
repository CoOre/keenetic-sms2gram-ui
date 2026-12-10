package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func TestScriptParts(t *testing.T) {
	for _, row := range []struct {
		text         string
		limit, count int
		cut          bool
	}{
		{strings.Repeat("я", 70), 1, 1, false}, {strings.Repeat("я", 71), 1, 1, true},
		{strings.Repeat("^", 140), 2, 2, false}, {strings.Repeat("😀", 71), 2, 2, true},
		{strings.Repeat("а", 66) + "😀" + strings.Repeat("я", 8), 1, 1, true},
	} {
		parts, cut := scriptParts(row.text, row.limit, false)
		if len(parts) != row.count || cut != row.cut {
			t.Fatal(parts, cut)
		}
		for _, p := range parts {
			if len(utf16.Encode([]rune(p))) > 70 || strings.ContainsRune(p, '�') {
				t.Fatal(p)
			}
		}
		if cut != strings.HasSuffix(parts[len(parts)-1], "...") {
			t.Fatal(parts)
		}
		if !cut && strings.Join(parts, "") != row.text {
			t.Fatal(parts)
		}
	}
}

func fixtureScript() smsCommand {
	return smsCommand{ScriptID: strings.Repeat("a", 32), Kind: "script", Language: "sh", Name: "/hello", Enabled: true, Reply: true, MaxReplySMS: 2, Params: []parameter{}, Code: "printf hello"}
}

func scriptRequest(t *testing.T, a *app, c smsCommand, action, rev, sms string) *httptest.ResponseRecorder {
	t.Helper()
	raw, e := json.Marshal(map[string]any{"revision": rev, "rule": c, "sms": sms})
	if e != nil {
		t.Fatal(e)
	}
	method := "POST"
	if action == "" {
		method = "GET"
	}
	r := httptest.NewRequest(method, "/api/scripts/test", bytes.NewReader(raw))
	r.SetPathValue("id", c.ScriptID)
	r.SetPathValue("action", action)
	w := httptest.NewRecorder()
	a.scriptAPI(w, r)
	return w
}

func TestScriptDraft(t *testing.T) {
	a := app{opt: t.TempDir()}
	testDirectory(t, &a, trustedNumber{Number: "+123456", Commands: true})
	cfg, _ := a.loadCommands()
	c := fixtureScript()
	if w := scriptRequest(t, &a, c, "draft", cfg.Revision, ""); w.Code != 200 || strings.Contains(w.Body.String(), c.Code) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := scriptRequest(t, &a, c, "draft", cfg.Revision, ""); w.Code != 409 {
		t.Fatal(w.Code)
	}
	cfg, _ = a.loadCommands()
	if len(cfg.Commands) != 0 || cfg.Drafts[c.ScriptID].Code != c.Code {
		t.Fatal(cfg)
	}
	if a.commandSender("+123456", "script") != "" {
		t.Fatal("ordinary permission enabled scripts")
	}
	if w := scriptRequest(t, &a, c, "", "", ""); !strings.Contains(w.Body.String(), c.Code) {
		t.Fatal(w.Body.String())
	}
	if w := scriptRequest(t, &a, c, "discard", cfg.Revision, ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	r := a.runScript(context.Background(), c, nil, false)
	if r.ExitCode == 0 || !strings.Contains(r.Status, "Интерпретатор") {
		t.Fatal(r)
	}
}

// On Linux run this fixture as root to exercise the actual credential drop.
// All configuration, SMS records and transports are private to the fixture.
func TestScriptLinux(t *testing.T) {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		t.Skip("requires a Linux root test container or Entware")
	}
	root, err := os.MkdirTemp("", "script-test-opt-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	if err = os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}
	a := app{opt: root, rciURL: "http://fixture", iface: "test"}
	if err = os.MkdirAll(filepath.Join(root, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	testDirectory(t, &a, trustedNumber{Number: "+123456", Scripts: true})
	if err = os.WriteFile(filepath.Join(root, "etc/passwd"), []byte("sms2gram-run:x:65001:65001::/:/bin/false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c := fixtureScript()
	for _, lang := range []string{"sh", "bash", "python"} {
		name := languages[lang]
		target, err := exec.LookPath(name)
		if err != nil {
			t.Log("unavailable:", name)
			continue
		}
		if err = os.Symlink(target, filepath.Join(root, "bin", name)); err != nil {
			t.Fatal(err)
		}
		sample := c
		sample.Language = lang
		sample.Params = []parameter{{Name: "text", Kind: "word"}}
		sample.Code = `while read -r field uid rest; do
  if [ "$field" = "Uid:" ]; then echo "$uid"; break; fi
done </proc/self/status
printf "%s" "$1"`
		if lang == "python" {
			sample.Code = "import os,sys\nprint(os.getuid())\nprint(sys.argv[1],end=\"\")"
		}
		r := a.runScript(context.Background(), sample, []string{"$HOME;foo"}, false)
		if r.ExitCode != 0 || r.Stdout != "65001\n$HOME;foo" {
			t.Fatal(lang, r)
		}
		sample.Code = "if ("
		r = a.runScript(context.Background(), sample, nil, true)
		if r.ExitCode == 0 || r.Line == 0 {
			t.Fatal(lang, r)
		}
	}
	c.Code = "i=0; while [ $i -lt 500 ]; do echo aaaaaaaaaaaaaaaaaaaa; i=$((i+1)); done"
	cfg, _ := a.loadCommands()
	w := scriptRequest(t, &a, c, "publish", cfg.Revision, "")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	cfg, _ = a.loadCommands()
	draft := c
	draft.Code = "printf draft"
	w = scriptRequest(t, &a, draft, "draft", cfg.Revision, "")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = scriptRequest(t, &a, draft, "test", "", "/hello")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"stdout":"draft"`) {
		t.Fatal(w.Body.String())
	}
	cfg, _ = a.loadCommands()
	if cfg.Commands[0].Code != c.Code {
		t.Fatal("draft became active")
	}
	r := a.runScript(context.Background(), c, nil, false)
	if !r.OutputLimited || len(r.Stdout) != 8192 || len(r.Parts) != 2 || !r.Truncated {
		t.Fatal(r.Status, len(r.Stdout), r.Parts)
	}
	m := message{From: "123456", Text: c.Name, Timestamp: time.Now().Format(time.RFC3339), Parts: 1, TotalParts: 1}
	var sends, deletes int
	revoke := false
	a.client = &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(req.Body)
		out := `{"sms":{"delete":[{}]}}`
		switch {
		case bytes.Contains(raw, []byte(`"list"`)):
			data, _ := json.Marshal(map[string]any{"sms": map[string]any{"list": inbox{Messages: map[string]message{"sim-1": m}}}})
			out = string(data)
		case bytes.Contains(raw, []byte(`"delete"`)):
			deletes++
			if revoke {
				testDirectory(t, &a, trustedNumber{Number: "+123456"})
			}
		case bytes.Contains(raw, []byte(`"send"`)):
			sends++
			out = `{"sms":{"send":{}}}`
			if sends == 2 {
				out = `{}`
			}
		default:
			t.Fatalf("unexpected request %s", raw)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(out))}, nil
	})}
	for i := 0; i < 2; i++ {
		if err = a.handleSMS(context.Background(), "sim-1"); err != nil {
			t.Fatal(err)
		}
	}
	h, err := a.history()
	if err != nil || len(h) != 1 || sends != 2 || deletes != 1 || !strings.Contains(h[0].Result, "1 из 2") {
		t.Fatal(h, sends, deletes, err)
	}
	revoke = true
	m.Timestamp = time.Now().Add(-time.Minute).Format(time.RFC3339)
	if err = a.handleSMS(context.Background(), "sim-1"); err != nil {
		t.Fatal(err)
	}
	h, _ = a.history()
	if len(h) != 2 || !strings.Contains(h[0].Result, "отозвано") || sends != 2 {
		t.Fatal(h, sends)
	}
	c.Code = "(while :; do :; done) & wait"
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Millisecond)
	defer cancel()
	r = a.runScript(ctx, c, nil, false)
	if r.ExitCode == 0 || r.Duration > 2000 || !strings.Contains(r.Status, "истекло") {
		t.Fatal(r)
	}
}
