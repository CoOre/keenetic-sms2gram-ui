package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func testDirectory(t *testing.T, a *app, rows ...trustedNumber) directory {
	t.Helper()
	if err := os.MkdirAll(a.commandFile(""), 0700); err != nil {
		t.Fatal(err)
	}
	d := directory{Numbers: rows}
	if err := a.writeDirectory(d); err != nil {
		t.Fatal(err)
	}
	got, err := a.readDirectory()
	if err != nil {
		t.Fatal(err)
	}
	return got
}
func TestDirectoryDuplicates(t *testing.T) {
	d := directory{Numbers: []trustedNumber{{Number: "1234567"}, {Number: "+1234567"}}}
	if d.validate() == nil {
		t.Fatal("accepted duplicate")
	}
}
func TestRetryRemainingRecipients(t *testing.T) {
	a := app{opt: t.TempDir(), iface: "UsbLte0", rciURL: "http://router"}
	testDirectory(t, &a, trustedNumber{Number: "+111111", Forward: true}, trustedNumber{Number: "+222222", Forward: true}, trustedNumber{Number: "+333333", Commands: true})
	calls := map[string]int{}
	a.client = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		var payload struct {
			SMS struct{ Send struct{ To string } }
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		n := payload.SMS.Send.To
		calls[n]++
		response := `{"sms":{"send":{}}}`
		if calls[n] == 1 && n == "+222222" {
			response = `{"sms":{"status":"error"}}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
	})}
	for _, input := range []io.Reader{strings.NewReader("message"), nil, nil} {
		if err := a.forwardQueue(t.Context(), input); (input != nil && err != errQueued) || (input == nil && err != nil) {
			t.Fatal(err)
		}
	}
	if len(calls) != 2 || calls["+111111"] != 1 || calls["+222222"] != 2 {
		t.Fatal(calls)
	}
}
func TestImportNumberRoles(t *testing.T) {
	d, err := importNumbers("1234567", "+1234567", "7654321", "+3333333")
	if err != nil || len(d.Numbers) != 3 {
		t.Fatal(d, err)
	}
	if n := d.find("1234567"); !n.Commands || !n.Forward || n.Reboot {
		t.Fatal(n)
	}
	if n := d.find("7654321"); !n.Reboot || n.Forward || n.Commands {
		t.Fatal(n)
	}
	if n := d.find("3333333"); n.Commands || n.Forward || n.Reboot {
		t.Fatal(n)
	}
}

func TestDirectoryLifecycle(t *testing.T) {
	a := rebootTestApp(t)
	get := func() directory {
		t.Helper()
		w := httptest.NewRecorder()
		a.trustedNumbers(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
		var d directory
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	put := func(d directory) int {
		t.Helper()
		b, _ := json.Marshal(d)
		w := httptest.NewRecorder()
		a.trustedNumbers(w, httptest.NewRequest("PUT", "/", bytes.NewReader(b)))
		return w.Code
	}
	initial := get()
	if len(initial.Numbers) != 0 {
		t.Fatal(initial)
	}
	edit := initial
	edit.Numbers = []trustedNumber{{Number: "1234567", Commands: true}}
	if put(edit) != 200 || put(initial) != 409 {
		t.Fatal("save or conflict")
	}
	a.directoryReady = false
	loaded := get()
	if !loaded.find("+1234567").Commands || loaded.find("1234567").Forward {
		t.Fatal(loaded)
	}
	loaded.Numbers = []trustedNumber{}
	if put(loaded) != 200 || len(get().Numbers) != 0 {
		t.Fatal("delete")
	}
}

func TestBootRecipients(t *testing.T) {
	a := rebootTestApp(t)
	testDirectory(t, a, trustedNumber{Number: "+111111", Forward: true}, trustedNumber{Number: "+222222", Reboot: true}, trustedNumber{Number: "+333333", Forward: true})
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Skip("requires jq")
	}
	bin := filepath.Join(a.opt, "bin")
	if err = os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(jq, filepath.Join(bin, "jq")); err != nil {
		t.Fatal(err)
	}
	script := a.adapter("boot.sh")
	script = strings.NewReplacer("/opt/", a.opt+"/", "/tmp/sms-boot-notice", filepath.Join(a.opt, "boot-marker"), ") </dev/null >/dev/null 2>&1 &", ")").Replace(script)
	hook := filepath.Join(a.opt, "boot.sh")
	if err = os.WriteFile(hook, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	curl := `#!/bin/sh
case "$*" in *show/interface*) echo '{"sim":"READY","operator":"test"}';; *)
 while [ "$1" != "--data-binary" ];do shift;done
 echo "$2" | jq -r '.sms.send.to' >> "$EVENTS"
 echo '{"sms":{"send":{}}}';;
esac
`
	if err = os.WriteFile(filepath.Join(bin, "curl"), []byte(curl), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(a.opt, "sent")
	for range 2 {
		cmd := exec.Command("sh", hook, "start")
		cmd.Env = append(os.Environ(), "EVENTS="+path)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "+111111\n+333333\n" {
		t.Fatal(string(b), err)
	}
}
