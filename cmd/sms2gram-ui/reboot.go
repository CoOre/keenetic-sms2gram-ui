package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
)

const rebootHook = "etc/ndm/sms.d/00-trusted-reboot.sh"
const legacyWorker = "libexec/sms-reboot/watch"
const watchService = "etc/init.d/S97sms-watch"
const hookDigest = "384f0ab42e4bc562d10f56ee3eab42b84488587860fff6411de7c7f635350d11"
const workerDigest = "6af2ef20a0aa4dd8ba22df64a3579029b177c428a252a5ad45681327d29cf45c"
const decoderDigest = "ca2c3c6c7cc610054b6ffd729d8a3679d8794b8026acc1bfb9f1fa84c85b23e6"
const serviceDigest = "671cd933da1bcbd14d16091a413d801eedc1c602846e12511a2aa39f8221aaa2"

//go:embed reboot/*
var rebootFiles embed.FS

type rebootSettings struct {
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
	Number    string `json:"number,omitempty"`
	Interface string `json:"interface,omitempty"`
	Revision  string `json:"revision,omitempty"`
}

func bridge(name string) string {
	// Sourcing keeps the worker's original argv visible to S97sms-watch status/stop.
	return "#!/bin/sh\nif [ -f /opt/etc/sms2gram-ui/reboot.json ]; then\n . /opt/libexec/sms2gram-ui/reboot/" + name + "\n exit $?\nfi\n"
}

type rebootInstallation struct {
	hook, worker []byte
	active       bool
}

func (a *app) rebootInstallation() (rebootInstallation, error) {
	var i rebootInstallation
	for _, f := range []struct{ path, digest, prefix string }{
		{rebootHook, hookDigest, bridge("hook")}, {legacyWorker, workerDigest, bridge("watch")},
		{"libexec/sms-reboot/pdu.awk", decoderDigest, ""}, {watchService, serviceDigest, ""},
	} {
		path := filepath.Join(a.opt, f.path)
		raw, e := os.ReadFile(path)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return i, e
		}
		original := bytes.TrimPrefix(raw, []byte(f.prefix))
		managedOnly := f.path == rebootHook && string(raw) == f.prefix
		if !managedOnly && fmt.Sprintf("%x", sha256.Sum256(original)) != f.digest {
			return i, fmt.Errorf("обработчик %s изменён вручную", f.path)
		}
		switch f.path {
		case rebootHook:
			i.hook = original
			st, e := os.Stat(path)
			if e != nil {
				return i, e
			}
			i.active = st.Mode().Perm()&0111 != 0
		case legacyWorker:
			i.worker = original
		}
	}
	// Recognize the managed scripts from the single-sender release during upgrade.
	for name, old := range map[string]string{
		"hook":      "32a9f58764870bd45521ca8f286d0219ecc654cc4cdc6b102b3cdd3796c03613",
		"watch":     "17a89f82584a35d55682c9e7983132b0415022826fde169a888fcdc2042c825b",
		"policy.sh": "f48b9fa1d0f169d4c0d22fc6c7678832d231b447b90981ac69735f0ef3867daa",
		"pdu.awk":   "89d7a325632f80658a2078390aaca39a01735f78fa21d14f81f4da2c59707ef5"} {
		path := filepath.Join(a.opt, "libexec/sms2gram-ui/reboot", name)
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return i, err
		}
		current, _ := rebootFiles.ReadFile("reboot/" + name)
		if !bytes.Equal(data, current) && fmt.Sprintf("%x", sha256.Sum256(data)) != old {
			return i, fmt.Errorf("обработчик %s изменён вручную", path)
		}
	}
	return i, nil
}

func (a *app) rebootState() (rebootSettings, error) {
	i, e := a.rebootInstallation()
	if e != nil {
		return rebootSettings{}, e
	}
	cfg := rebootSettings{Name: "/reboot", Interface: a.iface}
	raw, e := os.ReadFile(a.commandFile("reboot.json"))
	if errors.Is(e, os.ErrNotExist) {
		if len(i.hook) > 0 {
			cfg.Number = regexp.MustCompile(`\+[0-9]{5,15}`).FindString(string(i.hook))
			cfg.Enabled = i.active
		}
	} else if e != nil {
		return cfg, e
	} else if e = json.Unmarshal(raw, &cfg); e != nil {
		return cfg, e
	}
	cfg.Revision = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s|%t|%s|%s", cfg.Name, cfg.Enabled, cfg.Number, cfg.Interface))))
	return cfg, nil
}

func installRebootFile(path string, body []byte, mode os.FileMode) error {
	old, err := os.ReadFile(path)
	if err == nil && bytes.Equal(old, body) {
		return os.Chmod(path, mode)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return atomicFile(path, body, mode)
}
func (a *app) installRebootFiles(i rebootInstallation, hookMode os.FileMode) error {
	for _, file := range []string{"watch", "pdu.awk", "policy.sh", "hook"} {
		b, e := rebootFiles.ReadFile("reboot/" + file)
		if e != nil {
			return e
		}
		if e = installRebootFile(filepath.Join(a.opt, "libexec/sms2gram-ui/reboot", file), b, 0700); e != nil {
			return e
		}
	}
	if i.worker != nil {
		if e := installRebootFile(filepath.Join(a.opt, legacyWorker), append([]byte(bridge("watch")), i.worker...), 0700); e != nil {
			return e
		}
	}
	return installRebootFile(filepath.Join(a.opt, rebootHook), append([]byte(bridge("hook")), i.hook...), hookMode)
}

func (a *app) saveReboot(ctx context.Context, v rebootSettings) (err error) {
	i, err := a.rebootInstallation()
	if err != nil {
		return err
	}
	path := a.commandFile("reboot.json")
	_, err = os.Stat(path)
	first := errors.Is(err, os.ErrNotExist)
	if err != nil && !first {
		return err
	}
	v.Revision = ""
	v.Interface = a.iface
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	svc := filepath.Join(a.opt, watchService)
	marker := a.commandFile("resume-sms-watch")
	// A running shell loop retains its loaded functions until restarted.
	defer func() {
		if e := a.resumeWatch(); e != nil {
			err = errors.Join(err, e)
		}
	}()
	installedWatch, readErr := os.ReadFile(filepath.Join(a.opt, "libexec/sms2gram-ui/reboot/watch"))
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return readErr
	}
	newWatch, _ := rebootFiles.ReadFile("reboot/watch")
	if (first || !bytes.Equal(installedWatch, newWatch)) && i.worker != nil {
		if _, e := os.Stat(svc); e == nil {
			_, err = command(ctx, svc, "status")
			var status *exec.ExitError
			switch {
			case err == nil:
				if err = atomicFile(marker, []byte("1"), 0600); err != nil {
					return err
				}
				if _, err = command(ctx, svc, "stop"); err != nil {
					return err
				}
			case errors.As(err, &status) && status.ExitCode() == 1:
			default:
				return err
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return e
		}
	}
	mode := os.FileMode(0700)
	if first && len(i.hook) > 0 && !i.active {
		mode = 0600
	}
	if err = a.installRebootFiles(i, mode); err != nil {
		return err
	}
	if err = atomicFile(path, raw, 0600); err != nil {
		return err
	}
	if mode != 0700 {
		return os.Chmod(filepath.Join(a.opt, rebootHook), 0700)
	}
	return nil
}
func (a *app) resumeWatch() error {
	path := a.commandFile("resume-sms-watch")
	if _, e := os.Stat(path); errors.Is(e, os.ErrNotExist) {
		return nil
	} else if e != nil {
		return e
	}
	if _, e := command(context.Background(), filepath.Join(a.opt, watchService), "start"); e != nil {
		return errors.New("не удалось возобновить проверку SIM")
	}
	return os.Remove(path)
}
func (a *app) rebootAPI(w http.ResponseWriter, r *http.Request) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	cfg, e := a.rebootState()
	if e != nil {
		http.Error(w, "Настройки перезагрузки недоступны: "+e.Error(), http.StatusConflict)
		return
	}
	if r.Method == "GET" {
		cfg.Number = ""
		reply(w, cfg)
		return
	}
	if _, err := a.readDirectory(); err != nil {
		http.Error(w, "Откройте раздел Доверенные номера для переноса настроек", http.StatusConflict)
		return
	}
	var v rebootSettings
	if !readBody(w, r, &v) {
		return
	}
	if v.Revision != cfg.Revision {
		http.Error(w, "Настройки изменились. Обновите страницу.", http.StatusConflict)
		return
	}
	if !commandName.MatchString(v.Name) || v.Number != "" {
		http.Error(w, "Проверьте имя команды и доверенный номер", http.StatusBadRequest)
		return
	}
	regular, e := a.loadCommands()
	if e != nil {
		http.Error(w, "Не удалось проверить имена команд", http.StatusConflict)
		return
	}
	for _, c := range regular.Commands {
		if c.Name == v.Name {
			http.Error(w, "Имя занято другой командой", http.StatusConflict)
			return
		}
	}
	if e = a.saveReboot(r.Context(), v); e != nil {
		http.Error(w, "Ошибка настройки перезагрузки: "+e.Error(), http.StatusInternalServerError)
		return
	}
	cfg, e = a.rebootState()
	if e != nil {
		http.Error(w, "Ошибка чтения настроек", http.StatusInternalServerError)
		return
	}
	cfg.Number = ""
	reply(w, cfg)
}
