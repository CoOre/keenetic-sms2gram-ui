package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
)

var scriptID = regexp.MustCompile(`^[a-f0-9]{32}$`)
var languages = map[string]string{"sh": "sh", "bash": "bash", "python": "python3"}

func (c smsCommand) validateScript() error {
	if !scriptID.MatchString(c.ScriptID) || languages[c.Language] == "" {
		return errors.New("проверьте язык и идентификатор скрипта")
	}
	if c.MaxReplySMS < 1 || c.MaxReplySMS > 128 {
		return errors.New("укажите максимум от 1 до 128 SMS")
	}
	if len(c.Code) > 64<<10 || strings.ContainsRune(c.Code, 0) {
		return errors.New("допускается текстовый скрипт размером до 64 КиБ")
	}
	return nil
}

func (cfg commandSettings) summary() commandSettings {
	cfg.Commands = append([]smsCommand{}, cfg.Commands...)
	for i := range cfg.Commands {
		cfg.Commands[i].Code = ""
	}
	cfg.Number = ""
	cfg.Drafts = nil
	return cfg
}

// The bulk editor may toggle or remove a publication. Source and drafts are
// edited only through the revision-checked script editor.
func (cfg commandSettings) mergeScriptList(v *commandSettings) bool {
	existing := map[string]smsCommand{}
	for _, c := range cfg.Commands {
		if c.Kind == "script" {
			existing[c.ScriptID] = c
		}
	}
	v.Drafts = cfg.Drafts
	for i, c := range v.Commands {
		if c.Kind != "script" {
			continue
		}
		prev, ok := existing[c.ScriptID]
		if !ok {
			return false
		}
		code := prev.Code
		prev.Code = ""
		prev.Enabled = c.Enabled
		if !reflect.DeepEqual(prev, c) {
			return false
		}
		v.Commands[i].Code = code
		delete(existing, c.ScriptID)
	}
	for id := range existing {
		delete(v.Drafts, id)
	}
	return true
}

func (a *app) scriptCatalog(w http.ResponseWriter, r *http.Request) {
	cfg, err := a.loadCommands()
	if err != nil {
		http.Error(w, "Настройки недоступны", http.StatusServiceUnavailable)
		return
	}
	drafts := map[string]string{}
	for id, c := range cfg.Drafts {
		drafts[id] = c.Name
	}
	available := map[string]bool{}
	for lang, bin := range languages {
		s, e := os.Stat(filepath.Join(a.opt, "bin", bin))
		available[lang] = e == nil && s.Mode().IsRegular() && s.Mode().Perm()&0111 != 0
	}
	reply(w, map[string]any{"languages": available, "drafts": drafts})
}

func (a *app) scriptAPI(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !scriptID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	var input struct {
		Rule     smsCommand `json:"rule"`
		Revision string     `json:"revision"`
		SMS      string     `json:"sms"`
	}
	if r.Method == "POST" {
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
		if d.Decode(&input) != nil || d.Decode(&struct{}{}) != io.EOF {
			http.Error(w, "Некорректный запрос", http.StatusBadRequest)
			return
		}
		if input.Rule.Params == nil {
			input.Rule.Params = []parameter{}
		}
		input.Rule.ScriptID = id
		input.Rule.Kind = "script"
		if err := input.Rule.validateScript(); r.PathValue("action") != "discard" && err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	action := r.PathValue("action")
	c := input.Rule
	switch action {
	case "test", "check", "publish":
		if err := c.validate(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(c.Code) == "" {
			http.Error(w, "Введите код", http.StatusBadRequest)
			return
		}
		var args []string
		if action == "test" {
			fields := strings.Fields(input.SMS)
			if len(fields) == 0 || strings.TrimSpace(input.SMS) != input.SMS || fields[0] != c.Name {
				http.Error(w, "Проверьте текст тестовой SMS", http.StatusBadRequest)
				return
			}
			args = fields[1:]
		}
		if err := a.prepareScriptUser(r.Context()); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		result := a.runScript(r.Context(), c, args, action != "test")
		if action != "publish" {
			reply(w, result)
			return
		}
		if result.ExitCode != 0 {
			http.Error(w, result.Status+"\n"+result.Stderr, http.StatusBadRequest)
			return
		}
	case "", "draft", "discard":
	default:
		http.NotFound(w, r)
		return
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	cfg, err := a.loadCommands()
	if err != nil {
		http.Error(w, "Настройки недоступны", http.StatusServiceUnavailable)
		return
	}
	index := -1
	for i, rule := range cfg.Commands {
		if rule.Kind == "script" && rule.ScriptID == id {
			index = i
			break
		}
	}
	if r.Method == "GET" {
		rule, found := cfg.Drafts[id]
		if !found && index >= 0 {
			rule = cfg.Commands[index]
			found = true
		}
		if !found {
			http.NotFound(w, r)
			return
		}
		reply(w, map[string]any{"rule": rule, "revision": cfg.Revision})
		return
	}
	if cfg.Revision != input.Revision {
		http.Error(w, "Настройки изменились. Откройте редактор заново.", http.StatusConflict)
		return
	}
	switch action {
	case "draft":
		if cfg.Drafts == nil {
			cfg.Drafts = map[string]smsCommand{}
		}
		cfg.Drafts[id] = c
	case "discard":
		delete(cfg.Drafts, id)
	case "publish":
		if _, err := a.readDirectory(); err != nil {
			http.Error(w, "Справочник номеров недоступен", http.StatusConflict)
			return
		}
		if index < 0 {
			cfg.Commands = append(cfg.Commands, c)
		} else {
			cfg.Commands[index] = c
		}
		delete(cfg.Drafts, id)
	}
	a.storeCommands(w, cfg)
}
