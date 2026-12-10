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
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (a *app) rci(ctx context.Context, path string, payload, output any) error {
	var body io.Reader
	method := "GET"
	if payload != nil {
		b, e := json.Marshal(payload)
		if e != nil {
			return e
		}
		body = bytes.NewReader(b)
		method = "POST"
	}
	req, e := http.NewRequestWithContext(ctx, method, a.rciURL+path, body)
	if e != nil {
		return e
	}
	req.Header.Set("Content-Type", "application/json")
	res, e := a.client.Do(req)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("RCI недоступен")
	}
	return json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(output)
}

type message struct {
	From       string `json:"from"`
	Timestamp  string `json:"timestamp"`
	Parts      int    `json:"parts"`
	TotalParts int    `json:"total-parts,omitempty"`
	Text       string `json:"text,omitempty"`
	ID         string `json:"id"`
	Key        string `json:"key"`
}
type inbox struct {
	Count    *int               `json:"messages-count"`
	Free     *int               `json:"sim-free-slots"`
	Total    *int               `json:"sim-total-slots"`
	Messages map[string]message `json:"messages"`
}

func (a *app) list(ctx context.Context, id string) (inbox, error) {
	args := map[string]string{"interface": a.iface}
	if id != "" {
		args["id"] = id
	}
	var result struct {
		SMS struct {
			List inbox `json:"list"`
		} `json:"sms"`
	}
	e := a.rci(ctx, "/", map[string]any{"sms": map[string]any{"list": args}}, &result)
	box := result.SMS.List
	if id == "" && (box.Count == nil || *box.Count != len(box.Messages)) {
		e = errors.New("неполный ответ NDMS")
	}
	return box, e
}
func identify(id string, m message) message {
	b, _ := json.Marshal(m)
	m.Key = fmt.Sprintf("%x", sha256.Sum256(b))
	m.ID = id
	return m
}
func messageTime(stamp string) time.Time {
	for _, layout := range []string{time.ANSIC, time.RFC3339, time.DateTime} {
		if t, err := time.ParseInLocation(layout, stamp, time.Local); err == nil {
			return t
		}
	}
	return time.Time{}
}

func (a *app) messages(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	query := r.URL.Query()
	limit := 0
	if query.Has("limit") {
		var err error
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || limit <= 0 {
			http.Error(w, "Некорректный лимит сообщений", http.StatusBadRequest)
			return
		}
	}
	includeText := query.Get("include") == "text"
	box, e := a.list(r.Context(), id)
	if e != nil {
		http.Error(w, "Список NDMS недоступен", http.StatusServiceUnavailable)
		return
	}
	if id != "" {
		m, ok := box.Messages[id]
		m = identify(id, m)
		if !ok || m.Key != r.URL.Query().Get("key") {
			http.Error(w, "Сообщение изменилось. Обновите список.", http.StatusConflict)
			return
		}
		reply(w, m)
		return
	}
	rows := make([]message, 0, len(box.Messages))
	times := make(map[string]time.Time)
	for k, m := range box.Messages {
		m = identify(k, m)
		if includeText {
			times[k] = messageTime(m.Timestamp)
		} else {
			m.Text = ""
		}
		rows = append(rows, m)
	}
	sort.Slice(rows, func(i, j int) bool {
		left, right := rows[i].ID, rows[j].ID
		if includeText && !times[left].Equal(times[right]) {
			return times[left].After(times[right])
		}
		return left < right
	})
	if limit > 0 && limit < len(rows) {
		rows = rows[:limit]
	}
	reply(w, rows)
}

type observation struct {
	Value any       `json:"value"`
	At    time.Time `json:"at"`
	Stale bool      `json:"stale"`
}

func fileText(p string) string { b, _ := os.ReadFile(p); return strings.TrimSpace(string(b)) }

var cpms = regexp.MustCompile(`\+CPMS:\s*"[^"]+",\s*\d+,\s*\d+,\s*"[^"]+",\s*\d+,\s*\d+,\s*"SM",\s*(\d+),\s*(\d+)`)

func command(ctx context.Context, bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = []string{"PATH=/opt/bin:/opt/sbin:/bin:/sbin:/usr/bin", "LC_ALL=C"}
	b, e := cmd.Output()
	return string(b), e
}
func (a *app) overview(w http.ResponseWriter, r *http.Request) {
	a.cacheMu.Lock()
	defer a.cacheMu.Unlock()
	if time.Since(a.sampled) > 15*time.Second {
		now := time.Now()
		record := func(k string, v any, valid bool) {
			o := a.cache[k]
			if valid {
				o = observation{Value: v, At: now}
			} else {
				o.Stale = true
			}
			a.cache[k] = o
		}
		ctx := r.Context()
		var modem struct {
			Operator  string `json:"operator"`
			SIM       string `json:"sim"`
			Connected *bool  `json:"connected"`
		}
		e := a.rci(ctx, "/show/interface/"+a.iface, nil, &modem)
		record("modem", modem, e == nil && modem.SIM != "")
		box, e := a.list(ctx, "")
		record("ndms", map[string]any{"count": box.Count, "free": box.Free, "total": box.Total}, e == nil)
		// Limit direct modem queries across browser tabs.
		if time.Since(a.cpmsAt) > time.Minute {
			s, readErr := command(ctx, "/bin/ndmc", "-c", "interface "+a.iface+" tty send AT+CPMS?")
			m := cpms.FindStringSubmatch(s)
			v := ""
			if m != nil {
				v = m[1] + " / " + m[2]
			}
			record("sim", v, readErr == nil && m != nil)
			a.cpmsAt = now
		}
		var queue []json.RawMessage
		b, e := os.ReadFile(filepath.Join(a.opt, "root/sms2gram/pending_messages.json"))
		queueErr := json.Unmarshal(b, &queue)
		pending, dirErr := os.ReadDir(a.commandFile("forward-queue"))
		count := len(queue)
		for _, file := range pending {
			if strings.HasSuffix(file.Name(), ".json") {
				count++
			}
		}
		packageOK := (e == nil && queueErr == nil && queue != nil) || errors.Is(e, os.ErrNotExist)
		record("queue", count, packageOK && (dirErr == nil || errors.Is(dirErr, os.ErrNotExist)))
		status := filepath.Join(a.opt, "etc/init.d/S97sms-watch")
		_, e = command(ctx, status, "status")
		var exit *exec.ExitError
		record("watch", e == nil, e == nil || (errors.As(e, &exit) && exit.ExitCode() == 1))
		a.sampled = now
	}
	reply(w, a.cache)
}

type event struct {
	Source string `json:"source"`
	Detail string `json:"detail"`
	At     string `json:"at,omitempty"`
}

var eventTime = regexp.MustCompile(`[0-9]{4}-[0-9]{2}-[0-9]{2}[ T][0-9]{2}:[0-9]{2}:[0-9]{2}`)

func (a *app) diagnostics(w http.ResponseWriter, r *http.Request) {
	events := []event{}
	labels := []struct{ match, label string }{
		{"Получено сообщение от", "Получена входящая SMS"},
		{"отправлено в Telegram", "Telegram принял сообщение"},
		{"переслано на", "Модем принял SMS к отправке"},
		{"добавлено в очередь", "Сообщение поставлено в очередь"},
		{"Accepted reboot command", "Принята команда перезагрузки роутера"},
		{"Ignored expired", "Команда просрочена или время не подтверждено"},
		{"cycling UsbLte0", "Запрошен перезапуск LTE-модема"},
		{"Modem cycle request failed", "Ошибка перезапуска модема"},
		{"Startup SMS submitted", "Модем принял уведомление о загрузке"},
		{"SMS submission outcome unknown", "Результат отправки уведомления неизвестен"},
		{"Modem refused startup SMS", "Модем отклонил уведомление о загрузке"},
	}
	add := func(source, line, stamp string) {
		for _, label := range labels {
			if strings.Contains(line, label.match) {
				events = append(events, event{Source: source, Detail: label.label, At: stamp})
				return
			}
		}
	}
	f, e := os.Open(filepath.Join(a.opt, "var/log/sms2gram.log"))
	pkgOK := e == nil
	if e == nil {
		defer f.Close()
		if st, e := f.Stat(); e == nil && st.Size() > 32768 {
			_, _ = f.Seek(-32768, io.SeekEnd)
		}
		b, _ := io.ReadAll(io.LimitReader(f, 32768))
		for _, line := range strings.Split(string(b), "\n") {
			stamp := ""
			if len(line) >= 19 {
				stamp = eventTime.FindString(line[:19])
			}
			add("sms2gram", line, stamp)
		}
	}
	var logs json.RawMessage
	sysErr := a.rci(r.Context(), "/show/log", map[string]int{"max-lines": 100}, &logs)
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case []any:
			for _, item := range x {
				walk(item)
			}
		case map[string]any:
			tag, _ := x["ident"].(string)
			msg, _ := x["message"].(string)
			switch tag {
			case "sms-watch", "sms-boot", "sms-reboot":
				stamp, _ := x["timestamp"].(string)
				add(tag, msg, eventTime.FindString(stamp))
			}
			for _, item := range x {
				walk(item)
			}
		}
	}
	var obj any
	if json.Unmarshal(logs, &obj) == nil {
		walk(obj)
	}
	if len(events) > 40 {
		events = events[len(events)-40:]
	}
	reply(w, map[string]any{"boot": fileText("/proc/sys/kernel/random/boot_id"), "uptime": fileText("/proc/uptime"), "events": events, "package_log": pkgOK, "system_log": sysErr == nil})
}
func (a *app) testChannel(w http.ResponseWriter, r *http.Request) {
	var v struct {
		TrustedRevision string `json:"trusted_revision"`
		Channel         string
		Revision        string
	}
	if !readBody(w, r, &v) {
		return
	}
	b, e := os.ReadFile(filepath.Join(a.opt, configName))
	c, err := parseConfig(b)
	if e != nil || err != nil || v.Revision != c.revision {
		http.Error(w, "Обновите сохранённые настройки", http.StatusConflict)
		return
	}
	const msg = "Проверка пересылки SMS2Gram"
	switch v.Channel {
	case "sms":
		d, err := a.readDirectory()
		if err != nil || d.Revision != v.TrustedRevision {
			http.Error(w, "Список получателей изменился. Перечитайте настройки.", http.StatusConflict)
			return
		}
		count := 0
		var failed []string
		for _, row := range d.Numbers {
			if row.Forward {
				count++
				if !a.replySMS(r.Context(), row.Number, msg) {
					failed = append(failed, row.Number)
				}
			}
		}
		if count == 0 {
			http.Error(w, "Нет получателей", http.StatusBadRequest)
			return
		}
		if len(failed) > 0 {
			http.Error(w, "Отправка не подтверждена для "+strings.Join(failed, ", "), http.StatusBadGateway)
			return
		}
	case "telegram":
		token, id := c.values["BOT_TOKEN"], c.values["CHAT_ID"]
		if !bot.MatchString(token) || !chat.MatchString(id) {
			http.Error(w, "Канал выключен", http.StatusBadRequest)
			return
		}
		dest, topic, _ := strings.Cut(id, "_")
		payload := map[string]any{"chat_id": dest, "text": msg}
		if topic != "" {
			payload["message_thread_id"] = json.Number(topic)
		}
		body, _ := json.Marshal(payload)
		req, _ := http.NewRequestWithContext(r.Context(), "POST", "https://api.telegram.org/bot"+token+"/sendMessage", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, e := a.client.Do(req)
		if e != nil {
			http.Error(w, "Telegram не подтвердил отправку", http.StatusBadGateway)
			return
		}
		defer res.Body.Close()
		var result struct{ OK bool }
		if json.NewDecoder(res.Body).Decode(&result) != nil || !result.OK {
			http.Error(w, "Telegram не подтвердил отправку", http.StatusBadGateway)
			return
		}
	default:
		http.Error(w, "Неизвестный канал", http.StatusBadRequest)
		return
	}
	reply(w, map[string]bool{"accepted": true})
}
