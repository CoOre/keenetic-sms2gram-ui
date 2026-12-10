package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

//go:embed delivery/*
var deliveryFiles embed.FS

const packageHook = "root/sms2gram/01-sms2gram.sh"
const bootHook = "etc/init.d/S99sms-boot"
const bootSHA = "785b1ffb499ae47067f7d9ca41653e384742ae95c899650286212c55934c028f"

func (a *app) adapter(name string) string {
	data, err := deliveryFiles.ReadFile("delivery/" + name)
	if err != nil {
		panic(err)
	}
	return strings.ReplaceAll(string(data), "@IFACE@", a.iface)
}
func (a *app) bootOriginal() (string, error) {
	raw, err := os.ReadFile(filepath.Join(a.opt, bootHook))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	original := strings.TrimPrefix(string(raw), a.adapter("boot.sh"))
	if original != "" && fmt.Sprintf("%x", sha256.Sum256([]byte(original))) != bootSHA {
		return "", fmt.Errorf("обработчик %s изменён вручную", bootHook)
	}
	return original, nil
}
func (a *app) bootRecipient() (string, error) {
	original, err := a.bootOriginal()
	return regexp.MustCompile(`\+[0-9]{5,15}`).FindString(original), err
}
func (a *app) ensureDeliveryAdapters(active bool) error {
	boot, err := a.bootOriginal()
	if err != nil {
		return err
	}
	if err = a.ensurePackageAdapter(); err != nil {
		return err
	}
	bootPath := filepath.Join(a.opt, bootHook)
	mode := os.FileMode(0700)
	if st, e := os.Stat(bootPath); e == nil {
		mode = st.Mode().Perm()
	}
	if active {
		boot = ""
	}
	expected := []byte(a.adapter("boot.sh") + boot)
	if current, _ := os.ReadFile(bootPath); !bytes.Equal(current, expected) {
		return installRebootFile(bootPath, expected, mode)
	}
	return nil
}

func (a *app) ensurePackageAdapter() error {
	path := filepath.Join(a.opt, packageHook)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		// The directory also serves command-only and local development installations.
		if _, e := os.Stat(filepath.Join(a.opt, configName)); errors.Is(e, os.ErrNotExist) {
			return nil
		}
	}
	if err != nil {
		return err
	}
	adapter := a.adapter("package.sh")
	original := strings.Replace(string(raw), adapter, "", 1)
	normalized := strings.Replace(original, `SCRIPT_VERSION="1.8.1"`, `SCRIPT_VERSION=""`, 1)
	if fmt.Sprintf("%x", sha256.Sum256([]byte(normalized))) != "1c0b169ba830df1ff464becd11d39b83bba24bf6a116cde1a03da1fec05bc938" {
		return fmt.Errorf("неизвестный обработчик %s. Требуется штатный sms2gram 1.8.1", packageHook)
	}
	body := strings.Replace(original, "\nmain \"$@\"", "\n"+adapter+"main \"$@\"", 1)
	if body != string(raw) {
		if err = atomicFile(path, []byte(body), 0755); err != nil {
			return err
		}
	}
	return nil
}

var errQueued = errors.New("SMS ожидает повторной отправки")

type forwardJob struct {
	Interface string
	Message   string
	Pending   []string
	Spool     bool `json:",omitempty"`
}

// Publish a complete file under its final extension. The modem and queue
// readers must never see a partially written job.
func publishJob(dir, extension string, data []byte) (string, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "tmp-")
	if err != nil {
		return "", err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	path := name + extension
	return path, os.Rename(name, path)
}
func (a *app) deliverJob(ctx context.Context, path string) (bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	var job forwardJob
	if err = json.Unmarshal(raw, &job); err != nil {
		return false, err
	}
	for _, n := range slices.Clone(job.Pending) {
		current, err := a.readDirectory()
		if err != nil {
			return false, err
		}
		if current.find(n).Forward {
			if job.Spool {
				_, err = publishJob(filepath.Join(a.opt, "var/spool/sms/outgoing"), ".queue", []byte("To: "+n+"\nAlphabet: UTF\n"+job.Message+"\n"))
				if err != nil {
					continue
				}
			} else if !a.sendSMS(ctx, job.Interface, n, job.Message) {
				continue
			}
		}
		i := slices.Index(job.Pending, n)
		job.Pending = slices.Delete(job.Pending, i, i+1)
		raw, err = json.Marshal(job)
		if err != nil {
			return false, err
		}
		if err = atomicFile(path, raw, 0600); err != nil {
			return false, err
		}
	}
	if len(job.Pending) == 0 {
		return true, os.Remove(path)
	}
	return false, nil
}

func (a *app) forwardQueue(ctx context.Context, input io.Reader) error {
	dir := a.commandFile("forward-queue")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	if input != nil {
		d, err := a.readDirectory()
		if err != nil {
			return err
		}
		raw, err := io.ReadAll(io.LimitReader(input, 65537))
		if err != nil {
			return err
		}
		if len(raw) == 0 || len(raw) > 65536 {
			return errors.New("invalid SMS body")
		}
		job := forwardJob{Interface: a.iface, Message: string(raw), Spool: os.Getenv("SMS2GRAM_UI_BACKEND") == "smstools3"}
		for _, row := range d.Numbers {
			if row.Forward {
				job.Pending = append(job.Pending, row.Number)
			}
		}
		if len(job.Pending) == 0 {
			return errQueued
		}
		raw, err = json.Marshal(job)
		if err != nil {
			return err
		}
		path, err := publishJob(dir, ".json", raw)
		if err != nil {
			return err
		}
		done, err := a.deliverJob(ctx, path)
		if err == nil && !done {
			return errQueued
		}
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".json") {
			if _, err = a.deliverJob(ctx, filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}
