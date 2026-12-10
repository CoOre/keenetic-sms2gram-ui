package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type commandSettings struct {
	Drafts   map[string]smsCommand `json:"drafts,omitempty"`
	Number   string                `json:"number,omitempty"`
	Commands []smsCommand          `json:"commands"`
	Revision string                `json:"revision,omitempty"`
}

func (a *app) commandFile(name string) string { return filepath.Join(a.opt, "etc/sms2gram-ui", name) }
func (a *app) loadCommands() (commandSettings, error) {
	var cfg commandSettings
	raw, e := os.ReadFile(a.commandFile("commands.json"))
	if errors.Is(e, os.ErrNotExist) {
		cfg.Commands = []smsCommand{}
	} else if e != nil {
		return cfg, e
	} else if e = json.Unmarshal(raw, &cfg); e != nil {
		return cfg, e
	}
	cfg.Revision = fmt.Sprintf("%x", sha256.Sum256(raw))
	return cfg, nil
}
func (a *app) installCommandHook() error {
	path := filepath.Join(a.opt, "etc/ndm/sms.d/00-ui-commands.sh")
	// The interface is validated on startup. Only identifiers are passed to the binary.
	content := []byte(fmt.Sprintf(`#!/bin/sh
# sms2gram-ui managed SMS event hook
(
  [ "${interface_id:-}" = "%s" ] && [ -n "${message_id:-}" ] && [ -x /opt/bin/sms2gram-ui ] || exit 0
  /opt/bin/sms2gram-ui --interface "%s" --sms-event "$message_id" || logger -t sms2gram-ui "SMS command handler failed"
)
`, a.iface, a.iface))
	old, e := os.ReadFile(path)
	if e == nil {
		if bytes.Equal(content, old) {
			return nil
		}
		if !bytes.HasPrefix(old, []byte("#!/bin/sh\n# sms2gram-ui managed SMS event hook\n")) {
			return errors.New("имя обработчика занято")
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(path), 0755); e != nil {
		return e
	}
	return atomicFile(path, content, 0700)
}
func (a *app) commands(w http.ResponseWriter, r *http.Request) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	cfg, e := a.loadCommands()
	if e != nil {
		http.Error(w, "Настройки команд недоступны", http.StatusServiceUnavailable)
		return
	}
	if r.Method == "GET" {
		reply(w, cfg.summary())
		return
	}
	if _, err := a.readDirectory(); err != nil {
		http.Error(w, "Откройте раздел Доверенные номера для переноса настроек", http.StatusConflict)
		return
	}
	var v commandSettings
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	if dec.Decode(&v) != nil || dec.Decode(&struct{}{}) != io.EOF {
		http.Error(w, "Некорректный запрос или слишком большой список команд", http.StatusBadRequest)
		return
	}
	if cfg.Revision != v.Revision {
		http.Error(w, "Настройки изменились. Перечитайте страницу.", http.StatusConflict)
		return
	}
	if v.Number != "" {
		http.Error(w, "Проверьте доверенный номер", http.StatusBadRequest)
		return
	}
	if !cfg.mergeScriptList(&v) {
		http.Error(w, "Используйте редактор скриптов", http.StatusBadRequest)
		return
	}
	a.storeCommands(w, v)
}

func (a *app) storeCommands(w http.ResponseWriter, v commandSettings) {
	var e error
	names := map[string]bool{}
	if _, err := os.Stat(a.commandFile("reboot.json")); err == nil {
		reboot, err := a.rebootState()
		if err != nil {
			http.Error(w, "Не удалось проверить имя команды перезагрузки", http.StatusConflict)
			return
		}
		names[reboot.Name] = true
	} else if !errors.Is(err, os.ErrNotExist) {
		http.Error(w, "Настройки перезагрузки недоступны", http.StatusServiceUnavailable)
		return
	}
	for i, c := range v.Commands {
		if c.Params == nil {
			v.Commands[i].Params = []parameter{}
		}
		if names[c.Name] {
			http.Error(w, "Проверьте уникальность имён и доверенный номер", http.StatusBadRequest)
			return
		}
		names[c.Name] = true
		if e = c.validate(); e != nil {
			http.Error(w, e.Error(), http.StatusBadRequest)
			return
		}
	}
	if len(v.Commands) > 0 {
		if e = a.installCommandHook(); e != nil {
			http.Error(w, "Не удалось установить обработчик SMS", http.StatusInternalServerError)
			return
		}
	}
	if v.Commands == nil {
		v.Commands = []smsCommand{}
	}
	v.Revision = ""
	raw, e := json.Marshal(v)
	if e != nil || atomicFile(a.commandFile("commands.json"), raw, 0600) != nil {
		http.Error(w, "Ошибка сохранения команд", http.StatusInternalServerError)
		return
	}
	v.Revision = fmt.Sprintf("%x", sha256.Sum256(raw))
	reply(w, v.summary())
}

type commandRecord struct {
	Key    string    `json:"key"`
	At     time.Time `json:"at"`
	Name   string    `json:"name"`
	Result string    `json:"result"`
}

func (a *app) history() ([]commandRecord, error) {
	entries := []commandRecord{}
	b, e := os.ReadFile(a.commandFile("command-log.json"))
	if errors.Is(e, os.ErrNotExist) {
		return entries, nil
	}
	if e != nil {
		return nil, e
	}
	e = json.Unmarshal(b, &entries)
	return entries, e
}
func (a *app) commandLog(w http.ResponseWriter, r *http.Request) {
	entries, e := a.history()
	if e != nil {
		http.Error(w, "Журнал недоступен", http.StatusServiceUnavailable)
		return
	}
	reply(w, entries)
}
func (a *app) saveHistory(entries []commandRecord) error {
	b, e := json.Marshal(entries)
	if e != nil {
		return e
	}
	return atomicFile(a.commandFile("command-log.json"), b, 0600)
}

var slotID = regexp.MustCompile(`^(sim|nv)-[0-9]+$`)

func (a *app) smsTime(ctx context.Context, stamp string) time.Time {
	if ts, e := time.Parse(time.RFC3339, stamp); e == nil {
		return ts
	}
	// Parse the modem's local display time in Entware's timezone (as in the reboot hook).
	if _, e := time.Parse(time.ANSIC, stamp); e != nil {
		return time.Time{}
	}
	out, e := command(ctx, filepath.Join(a.opt, "bin/date"), "-D", "%a %b %e %T %Y", "-d", stamp, "+%s")
	if e != nil {
		return time.Time{}
	}
	seconds, e := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if e != nil {
		return time.Time{}
	}
	return time.Unix(seconds, 0)
}
func freshSMS(stamp time.Time) bool {
	age := time.Now().Unix() - stamp.Unix()
	return !stamp.IsZero() && age >= 0 && age <= 600
}
func hasRCIError(v any) bool {
	switch item := v.(type) {
	case map[string]any:
		if item["status"] == "error" {
			return true
		}
		for _, x := range item {
			if hasRCIError(x) {
				return true
			}
		}
	case []any:
		for _, x := range item {
			if hasRCIError(x) {
				return true
			}
		}
	}
	return false
}
func (a *app) replySMS(ctx context.Context, destination, message string) bool {
	return a.sendSMS(ctx, a.iface, destination, message)
}
func (a *app) sendSMS(ctx context.Context, iface, destination, message string) bool {
	var out map[string]map[string]any
	e := a.rci(ctx, "/", map[string]any{"sms": map[string]any{"send": map[string]string{"interface": iface, "to": destination, "message": message}}}, &out)
	sms := out["sms"]
	if e != nil || sms == nil || hasRCIError(sms) {
		return false
	}
	result := sms["send"]
	switch result.(type) {
	case map[string]any, []any:
		return true
	}
	return false
}

// Some NDMS builds acknowledge a delete with an empty SMS object. In that case
// confirm that the slot is gone from a complete inbox before running the action.
func (a *app) consumeSMS(ctx context.Context, id string) bool {
	var out map[string]any
	args := []map[string]string{{"id": id, "interface": a.iface}}
	if a.rci(ctx, "/", map[string]any{"sms": map[string]any{"delete": args}}, &out) != nil || hasRCIError(out) {
		return false
	}
	sms, ok := out["sms"].(map[string]any)
	if !ok {
		return false
	}
	switch sms["delete"].(type) {
	case map[string]any, []any:
		return true
	}
	box, err := a.list(ctx, "")
	_, present := box.Messages[id]
	return err == nil && !present
}
func (a *app) handleSMS(ctx context.Context, id string) error {
	if !slotID.MatchString(id) {
		return nil
	}
	// Hook invocations can overlap. Serialize lookup, durable claim and dispatch
	// across processes so a reused SIM slot is re-read under the same lock.
	lock, e := os.OpenFile(a.commandFile("command-events.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer lock.Close()
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); e != nil {
		return e
	}
	cfg, e := a.loadCommands()
	if e != nil {
		return e
	}
	box, e := a.list(ctx, id)
	if e != nil {
		return e
	}
	m, ok := box.Messages[id]
	if !ok || m.Parts != 1 || m.TotalParts != 1 {
		return nil
	}
	fields := strings.Fields(m.Text)
	if len(fields) == 0 || strings.TrimSpace(m.Text) != m.Text {
		return nil
	}
	for _, c := range cfg.Commands {
		if !c.Enabled || c.Name != fields[0] {
			continue
		}
		sender := a.commandSender(m.From, c.Kind)
		if sender == "" {
			return nil
		}
		stamp := a.smsTime(ctx, m.Timestamp)
		if !freshSMS(stamp) {
			return nil
		}
		if e = c.validate(); e != nil {
			return e
		}
		return a.dispatch(ctx, id, m, stamp, c, fields[1:], sender)
	}
	return nil
}
func (a *app) dispatch(ctx context.Context, id string, m message, stamp time.Time, c smsCommand, args []string, number string) error {
	history, e := a.history()
	if e != nil {
		return e
	}
	key := identify(id, m).Key + "-" + id
	entries := []commandRecord{{Key: key, At: time.Now(), Name: c.Name, Result: "Обработка прервана или ещё выполняется"}}
	for _, row := range history {
		if row.Key == key {
			return nil
		}
		if len(entries) < 100 || time.Since(row.At) <= 11*time.Minute {
			entries = append(entries, row)
		}
	}
	if e = a.saveHistory(entries); e != nil {
		return e
	}
	box, e := a.list(ctx, id)
	if e != nil || box.Messages[id] != m || !freshSMS(stamp) {
		entries[0].Result = "Сообщение изменилось или устарело"
		return a.saveHistory(entries)
	}
	if a.commandSender(m.From, c.Kind) == "" {
		entries[0].Result = "Право отправителя отозвано"
		return a.saveHistory(entries)
	}
	if !a.consumeSMS(ctx, id) {
		entries[0].Result = "Удаление SMS не подтверждено"
		return a.saveHistory(entries)
	}
	if c.Kind == "script" {
		if a.commandSender(m.From, c.Kind) == "" {
			entries[0].Result = "Право отправителя отозвано"
		} else if !freshSMS(stamp) {
			entries[0].Result = "Команда просрочена"
		} else {
			run := a.runScript(ctx, c, args, false)
			entries[0].Result = run.Status
			if len(run.Parts) > 0 {
				if e = a.saveHistory(entries); e != nil {
					return e
				}
				sent := 0
				for _, part := range run.Parts {
					if !a.replySMS(ctx, number, part) {
						break
					}
					sent++
				}
				entries[0].Result += fmt.Sprintf(". Подтверждено SMS: %d из %d", sent, len(run.Parts))
			}
		}
		return a.saveHistory(entries)
	}
	result := "Команда просрочена"
	if a.commandSender(m.From, c.Kind) == "" {
		result = "Право отправителя отозвано"
	} else if freshSMS(stamp) {
		result = c.run(ctx, args, a)
	}
	entries[0].Result = result
	if e = a.saveHistory(entries); e != nil {
		return e
	}
	replyText := c.Name + " — " + result
	if c.Kind == "ping" {
		replyText = c.Name + " " + result
	}
	if c.Reply && !a.replySMS(ctx, number, replyText) {
		entries[0].Result += ". Ответная SMS не подтверждена"
		return a.saveHistory(entries)
	}
	return nil
}

func (a *app) commandSender(from, kind string) string {
	d, err := a.readDirectory()
	if kind == "script" {
		if row := d.find(from); err == nil && row.Scripts {
			return row.Number
		}
		return ""
	}
	if errors.Is(err, os.ErrNotExist) {
		cfg, e := a.loadCommands()
		if e == nil && cfg.Number != "" && canonical(from) == canonical(cfg.Number) {
			return canonical(cfg.Number)
		}
	}
	if err == nil {
		if entry := d.find(from); entry.Commands {
			return entry.Number
		}
	}
	return ""
}
