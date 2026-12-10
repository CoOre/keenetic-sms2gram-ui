package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const trustedFile = "trusted-numbers.json"

type trustedNumber struct {
	Scripts  bool   `json:"scripts"`
	Number   string `json:"number"`
	Forward  bool   `json:"forward"`
	Commands bool   `json:"commands"`
	Reboot   bool   `json:"reboot"`
}
type directory struct {
	Numbers  []trustedNumber `json:"numbers"`
	Revision string          `json:"revision,omitempty"`
}

func canonical(number string) string { return "+" + strings.TrimPrefix(number, "+") }
func (d directory) find(number string) trustedNumber {
	for _, entry := range d.Numbers {
		if entry.Number == canonical(number) {
			return entry
		}
	}
	return trustedNumber{}
}
func (d directory) validate() error {
	seen := map[string]bool{}
	if d.Numbers == nil {
		return errors.New("требуется список номеров")
	}
	for i, row := range d.Numbers {
		n := canonical(strings.TrimSpace(row.Number))
		if !phone.MatchString(n) || seen[n] {
			return errors.New("проверьте формат и уникальность номеров")
		}
		d.Numbers[i].Number = n
		seen[n] = true
	}
	return nil
}
func (a *app) readDirectory() (directory, error) {
	var d directory
	raw, err := os.ReadFile(a.commandFile(trustedFile))
	if err != nil {
		return d, err
	}
	if err = json.Unmarshal(raw, &d); err != nil {
		return d, err
	}
	d.Revision = fmt.Sprintf("%x", sha256.Sum256(raw))
	return d, d.validate()
}
func (a *app) writeDirectory(d directory) error {
	d.Revision = ""
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return atomicFile(a.commandFile(trustedFile), raw, 0600)
}
func (a *app) trustedNumbers(w http.ResponseWriter, r *http.Request) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	if err := a.setupDirectory(r.Context()); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	d, err := a.readDirectory()
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	if r.Method == "PUT" {
		var v directory
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&v) != nil || dec.Decode(&struct{}{}) != io.EOF {
			http.Error(w, "Некорректный список", http.StatusBadRequest)
			return
		}
		if v.Revision != d.Revision {
			http.Error(w, "Список изменился. Перечитайте страницу.", http.StatusConflict)
			return
		}
		if err = v.validate(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err = a.ensurePackageAdapter(); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		if err = a.writeDirectory(v); err == nil {
			d, err = a.readDirectory()
		}
		if err != nil {
			http.Error(w, "Ошибка сохранения справочника", http.StatusInternalServerError)
			return
		}
	}
	reply(w, d)
}

func (a *app) setupDirectory(ctx context.Context) error {
	if a.directoryReady {
		return nil
	}
	if err := a.migrateDirectory(ctx); err != nil {
		return err
	}
	a.directoryReady = true
	return nil
}
func (a *app) migrateDirectory(ctx context.Context) error {
	if _, err := a.readDirectory(); err == nil {
		if err = a.ensureDeliveryAdapters(true); err != nil {
			return err
		}
		return a.clearLegacyNumbers()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	cfg, err := a.loadCommands()
	if err != nil {
		return err
	}
	rb, err := a.rebootState()
	if err != nil {
		return err
	}
	pkg, err := os.ReadFile(filepath.Join(a.opt, configName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	conf, err := parseConfig(pkg)
	if err != nil {
		return err
	}
	boot, err := a.bootRecipient()
	if err != nil {
		return err
	}
	d, err := importNumbers(conf.values["SMS_FORWARD_TO"], cfg.Number, rb.Number, boot)
	if err != nil {
		return err
	}
	if len(cfg.Commands) > 0 {
		if err = a.installCommandHook(); err != nil {
			return fmt.Errorf("00-ui-commands.sh: %w", err)
		}
	}
	if err = a.ensureDeliveryAdapters(false); err != nil {
		return err
	}
	_, statErr := os.Stat(a.commandFile("reboot.json"))
	if rb.Number != "" || statErr == nil {
		if err = a.saveReboot(ctx, rb); err != nil {
			return err
		}
	}

	if err = a.writeDirectory(d); err != nil {
		return err
	}
	if err = a.ensureDeliveryAdapters(true); err != nil {
		return err
	}
	return a.clearLegacyNumbers()
}

func importNumbers(forward, commands, reboot, boot string) (directory, error) {
	d := directory{Numbers: []trustedNumber{}}
	for _, n := range []string{forward, commands, reboot, boot} {
		if n == "" {
			continue
		}
		if !phone.MatchString(n) {
			return d, errors.New("некорректный номер в прежних настройках")
		}
		n = canonical(n)
		if d.find(n).Number != "" {
			continue
		}
		d.Numbers = append(d.Numbers, trustedNumber{Number: n, Forward: n == canonical(forward), Commands: n == canonical(commands), Reboot: n == canonical(reboot)})
	}
	return d, nil
}

// Cleanup follows publication of the directory, so an interrupted migration
// can resume without importing stale permissions or forgetting an address.
func (a *app) clearLegacyNumbers() error {
	path := filepath.Join(a.opt, configName)
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	cfg, err := parseConfig(raw)
	if err != nil {
		return err
	}
	if cfg.values["SMS_FORWARD_TO"] != "" {
		i := cfg.positions["SMS_FORWARD_TO"]
		cfg.lines[i] = `SMS_FORWARD_TO=""` + suffixComment.FindString(cfg.lines[i])
		st, err := os.Stat(path)
		if err != nil {
			return err
		}
		if err = atomicFile(path, []byte(strings.Join(cfg.lines, "\n")), st.Mode().Perm()); err != nil {
			return err
		}
	}
	for _, file := range []string{"reboot.json", "commands.json"} {
		path := a.commandFile(file)
		raw, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		var obj map[string]json.RawMessage
		if err = json.Unmarshal(raw, &obj); err != nil {
			return err
		}
		if _, ok := obj["number"]; !ok {
			continue
		}
		delete(obj, "number")
		raw, err = json.Marshal(obj)
		if err != nil {
			return err
		}
		if err = atomicFile(path, raw, 0600); err != nil {
			return err
		}
	}
	return nil
}
