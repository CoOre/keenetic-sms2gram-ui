package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const configName = "root/sms2gram/config.conf"

var fields = []string{"SMS_FORWARD_TO", "BOT_TOKEN", "CHAT_ID", "MARK_READ_MESSAGE_AFTER_SEND", "DELETE_MESSAGE_AFTER_SEND"}
var phone = regexp.MustCompile(`^\+?[0-9]{5,15}$`)
var bot = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)
var chat = regexp.MustCompile(`^-?[0-9]+(_[0-9]+)?$`)

type forwarding struct {
	Number   string `json:"number,omitempty"`
	Chat     string `json:"chat"`
	HasToken bool   `json:"has_token"`
	Mark     bool   `json:"mark"`
	Delete   bool   `json:"delete"`
	Revision string `json:"revision"`
}
type change struct {
	forwarding
	Token    string `json:"token"`
	Telegram bool   `json:"telegram"`
}

var suffixComment = regexp.MustCompile(`[ \t]+#.*$`)

type config struct {
	lines     []string
	values    map[string]string
	positions map[string]int
	revision  string
}

func parseConfig(raw []byte) (config, error) {
	c := config{strings.Split(string(raw), "\n"), map[string]string{}, map[string]int{}, fmt.Sprintf("%x", sha256.Sum256(raw))}
	for i, line := range c.lines {
		key, val, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		for _, field := range fields {
			if key != field {
				continue
			}
			if _, exists := c.positions[key]; exists {
				return c, errors.New("повтор параметра " + key)
			}
			val = strings.TrimSpace(suffixComment.ReplaceAllString(val, ""))
			if len(val) >= 2 && (val[0] == '"' || val[0] == 39) && val[0] == val[len(val)-1] {
				val = val[1 : len(val)-1]
			}
			c.positions[key] = i
			c.values[key] = val
		}
	}
	return c, nil
}
func (c config) view() forwarding {
	return forwarding{"", c.values[fields[2]], c.values[fields[1]] != "", c.values[fields[3]] == "true", c.values[fields[4]] == "true", c.revision}
}
func atomicFile(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".sms2gram-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	ce := f.Close()
	if err != nil {
		return err
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), path)
}
func readBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(v) != nil {
		http.Error(w, "Некорректный запрос", http.StatusBadRequest)
		return false
	}
	return true
}
func (a *app) settings(w http.ResponseWriter, r *http.Request) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	path := filepath.Join(a.opt, configName)
	raw, e := os.ReadFile(path)
	if e != nil {
		http.Error(w, "Конфигурация sms2gram недоступна", http.StatusServiceUnavailable)
		return
	}
	c, e := parseConfig(raw)
	if e != nil {
		http.Error(w, e.Error(), http.StatusConflict)
		return
	}
	if r.Method == "GET" {
		reply(w, c.view())
		return
	}
	var v change
	if !readBody(w, r, &v) {
		return
	}
	if v.Revision != c.revision {
		http.Error(w, "Настройки изменились. Обновите страницу.", http.StatusConflict)
		return
	}
	token := v.Token
	if token == "" {
		token = c.values["BOT_TOKEN"]
	}
	if !v.Telegram {
		v.Chat = ""
		token = ""
	}
	if v.Number != "" || (v.Telegram && (!chat.MatchString(v.Chat) || !bot.MatchString(token))) {
		http.Error(w, "Проверьте номер, токен и идентификатор чата", http.StatusBadRequest)
		return
	}
	vals := []string{c.values["SMS_FORWARD_TO"], token, v.Chat, strconv.FormatBool(v.Mark), strconv.FormatBool(v.Delete)}
	for i, k := range fields {
		if vals[i] == c.values[k] {
			continue
		}
		line := k + "=" + strconv.Quote(vals[i])
		if idx, ok := c.positions[k]; ok {
			c.lines[idx] = line + suffixComment.FindString(c.lines[idx])
		} else {
			c.lines = append(c.lines, line)
		}
	}
	st, e := os.Stat(path)
	if e != nil {
		http.Error(w, "Ошибка чтения конфигурации", http.StatusServiceUnavailable)
		return
	}
	latest, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(latest, raw) {
		http.Error(w, "Файл изменился", http.StatusConflict)
		return
	}
	out := []byte(strings.TrimRight(strings.Join(c.lines, "\n"), "\n") + "\n")
	if e = atomicFile(path, out, st.Mode().Perm()); e != nil {
		http.Error(w, "Ошибка сохранения", http.StatusInternalServerError)
		return
	}
	updated, _ := parseConfig(out)
	reply(w, updated.view())
}
