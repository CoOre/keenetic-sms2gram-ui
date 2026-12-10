package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func rebootTestApp(t *testing.T) *app {
	t.Helper()
	a := &app{opt: t.TempDir(), iface: "UsbLte0"}
	if err := os.MkdirAll(a.commandFile(""), 0700); err != nil {
		t.Fatal(err)
	}
	return a
}
func TestRebootSettings(t *testing.T) {
	a := rebootTestApp(t)
	testDirectory(t, a, trustedNumber{Number: "+1234567", Reboot: true})
	cfg, err := a.rebootState()
	if err != nil || cfg.Enabled || cfg.Name != "/reboot" {
		t.Fatal(cfg, err)
	}
	put := func(v rebootSettings) int {
		raw, _ := json.Marshal(v)
		w := httptest.NewRecorder()
		a.rebootAPI(w, httptest.NewRequest("PUT", "/api/reboot", bytes.NewReader(raw)))
		return w.Code
	}
	cfg.Name = "/restart_home"
	cfg.Enabled = true
	cfg.Number = "+1234567"
	if put(cfg) != 400 {
		t.Fatal("accepted number outside directory")
	}
	cfg.Number = ""
	if put(cfg) != 200 || put(cfg) != 409 {
		t.Fatal("save or revision conflict")
	}
	saved, err := a.rebootState()
	if err != nil || !saved.Enabled || saved.Name != cfg.Name {
		t.Fatal(saved, err)
	}
	normal, _ := a.loadCommands()
	normal.Commands = []smsCommand{{Name: cfg.Name, Kind: "wol", MAC: "00:11:22:33:44:55", Broadcast: "192.168.1.255"}}
	raw, _ := json.Marshal(normal)
	w := httptest.NewRecorder()
	a.commands(w, httptest.NewRequest("PUT", "/api/commands", bytes.NewReader(raw)))
	if w.Code != 400 {
		t.Fatal("accepted conflicting name")
	}
	saved.Enabled = false
	if put(saved) != 200 {
		t.Fatal("disable")
	}
	if err = os.WriteFile(filepath.Join(a.opt, rebootHook), []byte("#!/bin/sh\n# custom"), 0700); err != nil {
		t.Fatal(err)
	}
	if put(saved) != 409 {
		t.Fatal("accepted unknown hook")
	}
}
func TestRebootPDUMatching(t *testing.T) {
	for _, alphabet := range []byte{0, 4, 8} {
		// SMS-DELIVER, sender +12345, SCTS 2026-12-10 12:34:56 UTC.
		data := []byte{3, 0, 0, 5, 145, 0x21, 0x43, 0xf5, 0, alphabet, 0x62, 0x21, 0x01, 0x21, 0x43, 0x65, 0}
		const name = "/r_1"
		switch alphabet {
		case 0:
			data = append(data, 4, 0x2f, 0x79, 0x24, 0x06)
		case 4:
			data = append(data, 4, '/', 'r', '_', '1')
		case 8:
			data = append(data, 8, 0, '/', 0, 'r', 0, '_', 0, '1')
		}
		record := make([]byte, 176)
		copy(record, data)
		for _, tc := range []struct {
			sender, name string
			want         bool
		}{{"12345", name, true}, {"12346", name, false}, {"12345", "/reboot", false}} {
			cmd := exec.Command("awk", "-v", "sender="+tc.sender, "-v", "trigger="+tc.name, "-f", "reboot/pdu.awk")
			cmd.Stdin = strings.NewReader(hex.EncodeToString(record) + "\n")
			out, err := cmd.Output()
			if err != nil || tc.want != (string(out) == "2026-12-10 12:34:56 0\n") {
				t.Fatalf("encoding %d, %v: %q %v", alphabet, tc, out, err)
			}
		}
	}
}

func TestRebootHook(t *testing.T) {
	a := rebootTestApp(t)
	jq, e := exec.LookPath("jq")
	if e != nil {
		t.Skip("jq is required for the NDMS fixture")
	}
	cfg := rebootSettings{Name: "/restart_home", Enabled: true, Number: "+1234567"}
	testDirectory(t, a, trustedNumber{Number: cfg.Number, Reboot: true}, trustedNumber{Number: "+8888888", Reboot: true}, trustedNumber{Number: "+7777777", Commands: true})
	if e = a.saveReboot(t.Context(), cfg); e != nil {
		t.Fatal(e)
	}
	dir := filepath.Join(a.opt, "bin")
	if e = os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(jq, filepath.Join(dir, "jq")); e != nil {
		t.Fatal(e)
	}
	write := func(path, s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Route the actual shell hook through a fixture RCI and deterministic Entware clock.
	for _, f := range []string{rebootHook, "libexec/sms2gram-ui/reboot/hook", "libexec/sms2gram-ui/reboot/watch", "libexec/sms2gram-ui/reboot/policy.sh"} {
		path := filepath.Join(a.opt, f)
		raw, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		script := strings.ReplaceAll(string(raw), "#!/opt/bin/sh", "#!/bin/sh")
		write(path, strings.ReplaceAll(script, "/opt/", a.opt+"/"))
	}
	write(filepath.Join(dir, "date"), `#!/bin/sh
if [ "$1" = "-D" ]; then echo "$SMS_TIME"; else echo 10000; fi
`)
	write(filepath.Join(dir, "logger"), "#!/bin/sh\nexit 0\n")
	write(filepath.Join(dir, "curl"), `#!/bin/sh
case "$*" in
 *'"list"'*) cat "$FIXTURE/message";;
 *'"delete"'*) echo delete >> "$FIXTURE/events"; echo "$ACK";;
 *'"system"'*) echo reboot >> "$FIXTURE/events"; echo '{}';;
 *) exit 1;;
esac
`)
	for _, tc := range []struct {
		name, from, stamp string
		parts             int
		on                bool
		ack, want         string
	}{
		{cfg.Name, cfg.Number, "9400", 1, true, `{"sms":{}}`, "delete\nreboot\n"},
		{cfg.Name, "+8888888", "10000", 1, true, `{"sms":{}}`, "delete\nreboot\n"},
		{"/reboot", cfg.Number, "10000", 1, true, "", ""},
		{cfg.Name, "+7777777", "10000", 1, true, "", ""},
		{cfg.Name, cfg.Number, "9399", 1, true, "", ""},
		{cfg.Name, cfg.Number, "10001", 1, true, "", ""},
		{cfg.Name, cfg.Number, "10000", 2, true, "", ""},
		{cfg.Name, cfg.Number, "10000", 1, true, `{"sms":{"status":"error"}}`, "delete\n"},
		{cfg.Name, cfg.Number, "10000", 1, false, "", ""},
	} {
		cfg.Enabled = tc.on
		cfg.Interface = a.iface
		raw, _ := json.Marshal(cfg)
		write(a.commandFile("reboot.json"), string(raw))
		m := map[string]any{"from": tc.from, "text": tc.name, "timestamp": "display", "parts": tc.parts, "total-parts": tc.parts}
		msg, _ := json.Marshal(map[string]any{"sms": map[string]any{"list": map[string]any{"messages": map[string]any{"nv-1": m}}}})
		write(filepath.Join(a.opt, "message"), string(msg))
		write(filepath.Join(a.opt, "events"), "")
		cmd := exec.Command("/bin/sh", filepath.Join(a.opt, rebootHook))
		cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "FIXTURE=" + a.opt, "interface_id=" + a.iface, "message_id=nv-1", "SMS_TIME=" + tc.stamp, "ACK=" + tc.ack}
		out, runErr := cmd.CombinedOutput()
		got, _ := os.ReadFile(filepath.Join(a.opt, "events"))
		if string(got) != tc.want || (runErr != nil && tc.want != "delete\n") {
			t.Fatalf("%v: %q %s %v", tc, got, out, runErr)
		}
	}
}

func TestRecognizedLegacyReboot(t *testing.T) {
	a := rebootTestApp(t)
	// The installation-specific snapshot is available locally and excluded from releases.
	for _, name := range []string{rebootHook, legacyWorker, "libexec/sms-reboot/pdu.awk"} {
		data, err := os.ReadFile(filepath.Join("../../router/opt", name))
		if os.IsNotExist(err) {
			t.Skip("field snapshot is not in this checkout")
		}
		if err != nil {
			t.Fatal(err)
		}
		if err = installRebootFile(filepath.Join(a.opt, name), data, 0700); err != nil {
			t.Fatal(err)
		}
	}
	policy, err := a.rebootState()
	if err != nil || !policy.Enabled || !phone.MatchString(policy.Number) {
		t.Fatal("failed to recognize original installation", err)
	}
	oldWorker, err := os.ReadFile(filepath.Join(a.opt, legacyWorker))
	if err != nil {
		t.Fatal(err)
	}
	policy.Name = "/router_reset"
	policy.Enabled = false
	if err = a.saveReboot(t.Context(), policy); err != nil {
		t.Fatal(err)
	}
	if err = a.saveReboot(t.Context(), policy); err != nil {
		t.Fatal(err)
	}
	installation, err := a.rebootInstallation()
	if err != nil || !bytes.Equal(installation.worker, oldWorker) {
		t.Fatal("handover did not preserve original worker", err)
	}
	after, err := a.rebootState()
	if err != nil || after.Enabled || after.Name != policy.Name || after.Number != policy.Number {
		t.Fatal("migration lost policy", err)
	}
}

func TestWatchReloadsRebootPolicy(t *testing.T) {
	a := rebootTestApp(t)
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Skip("jq is required for the NDMS fixture")
	}
	base := filepath.Join(a.opt, "worker")
	if err = os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"watch", "policy.sh"} {
		data, err := rebootFiles.ReadFile("reboot/" + name)
		if err != nil {
			t.Fatal(err)
		}
		s := strings.NewReplacer("/opt/libexec/sms2gram-ui/reboot", base, "/opt/bin/jq", jq, "/opt/etc/sms2gram-ui/reboot.json", a.commandFile("reboot.json")).Replace(string(data))
		if err = os.WriteFile(filepath.Join(base, name), []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	policy, _ := json.Marshal(rebootSettings{Name: "/restart_a", Enabled: true, Number: "+1234567", Interface: a.iface})
	if err = os.WriteFile(a.commandFile("reboot.json"), policy, 0600); err != nil {
		t.Fatal(err)
	}
	const script = `
set -eu
set -- library
. "$WORK/watch"
state="$WORK/claims"; mkdir "$state"
# Replace only the modem, clock display and modem cycle with fixtures.
inbox() { printf '%s\n' '{"messages-count":0,"sim-total-slots":1}'; }
record() { echo fixture; }
decode_time() { echo 10000; }
date() { if [ "$1" = "+%s" ]; then echo 10000; else echo display; fi; }
logger() { :; }
cycle_modem() { echo "$trigger" >> "$WORK/cycles"; }
# jq -e uses status 1 for an SMS missing from NDMS, as expected by step.
set +e
step
jq '.name="/restart_b"' "$CONFIG" > "$WORK/next" && mv "$WORK/next" "$CONFIG" || exit 1
step
[ ! -f "$WORK/cycles" ] || exit 1
step
[ "$(cat "$WORK/cycles")" = "/restart_b" ] || exit 1
rm -r "$state/10000-1234567"
jq '.enabled=false' "$CONFIG" > "$WORK/next" && mv "$WORK/next" "$CONFIG" || exit 1
step; step
[ "$(cat "$WORK/cycles")" = "/restart_b" ]
`
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Env = append(os.Environ(), "WORK="+base, "CONFIG="+a.commandFile("reboot.json"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
