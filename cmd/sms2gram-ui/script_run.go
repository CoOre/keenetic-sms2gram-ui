package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

type scriptResult struct {
	Status        string   `json:"status"`
	Stdout        string   `json:"stdout"`
	Stderr        string   `json:"stderr"`
	ExitCode      int      `json:"exitCode"`
	Duration      int64    `json:"durationMs"`
	Line          int      `json:"line,omitempty"`
	Parts         []string `json:"parts"`
	Truncated     bool     `json:"truncated"`
	OutputLimited bool     `json:"outputLimited"`
}

type limitedOutput struct {
	buf     bytes.Buffer
	limited bool
}

func (o *limitedOutput) Write(p []byte) (int, error) {
	n := min(len(p), 8192-o.buf.Len())
	o.buf.Write(p[:n])
	if n < len(p) {
		o.limited = true
	}
	return len(p), nil
}

// Independent messages of at most 70 UTF-16 units fit both UCS-2 and GSM-7,
// even when every GSM character takes two septets.
func scriptParts(message string, limit int, more bool) (parts []string, truncated bool) {
	if limit < 1 {
		return nil, true
	}
	for len(message) > 0 && len(parts) < limit {
		end, units := 0, 0
		for _, ch := range message {
			cost := utf16.RuneLen(ch)
			if units+cost > 70 {
				break
			}
			units += cost
			end += utf8.RuneLen(ch)
		}
		parts = append(parts, message[:end])
		message = message[end:]
	}
	truncated = message != "" || more
	if truncated && len(parts) > 0 {
		i := len(parts) - 1
		units := utf16.Encode([]rune(parts[i]))
		if len(units) > 67 {
			units = units[:67]
			if utf16.IsSurrogate(rune(units[len(units)-1])) && units[len(units)-1] <= 0xdbff {
				units = units[:len(units)-1]
			}
			parts[i] = string(utf16.Decode(units))
		}
		parts[i] += "..."
	}
	return
}

func (a *app) scriptUser() (*syscall.Credential, error) {
	raw, err := os.ReadFile(filepath.Join(a.opt, "etc/passwd"))
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Split(line, ":")
		if len(f) < 7 || f[0] != "sms2gram-run" {
			continue
		}
		uid, e := strconv.ParseUint(f[2], 10, 32)
		gid, g := strconv.ParseUint(f[3], 10, 32)
		if e == nil && g == nil && uid > 0 && gid > 0 {
			return &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}, nil
		}
	}
	return nil, errors.New("нет пользователя sms2gram-run")
}

// Provision on first use, including installations upgraded by replacing the
// binary. Incoming SMS can only use an already provisioned identity.
func (a *app) prepareScriptUser(ctx context.Context) error {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	if _, err := a.scriptUser(); err == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if os.Geteuid() == 0 {
		// addgroup can report that the group already exists after a partial setup.
		_ = exec.CommandContext(ctx, filepath.Join(a.opt, "sbin/addgroup"), "-S", "sms2gram-run").Run()
		_ = exec.CommandContext(ctx, filepath.Join(a.opt, "sbin/adduser"), "-S", "-D", "-H", "-G", "sms2gram-run", "-s", "/bin/false", "sms2gram-run").Run()
		if _, err := a.scriptUser(); err == nil {
			return nil
		}
	}
	return errors.New("не удалось подготовить пользователя Entware sms2gram-run. Проверьте /opt/etc/passwd и утилиты adduser и addgroup")
}

var errorLine = regexp.MustCompile(`(?:line |script: )(\d+)`)

func (a *app) runScript(ctx context.Context, c smsCommand, args []string, check bool) (r scriptResult) {
	start := time.Now()
	r.ExitCode = -1
	defer func() {
		r.Duration = time.Since(start).Milliseconds()
		if c.Reply && !check {
			msg := r.Status
			if r.ExitCode == 0 && strings.TrimSpace(r.Stdout) != "" {
				msg = strings.TrimSpace(r.Stdout)
			}
			r.Parts, r.Truncated = scriptParts(msg, c.MaxReplySMS, r.ExitCode == 0 && r.OutputLimited)
		}
	}()
	if !check {
		if len(c.Params) != len(args) {
			r.Status = "Неверное число параметров"
			return
		}
		for i, p := range c.Params {
			if _, err := p.parse(args[i]); err != nil {
				r.Status = err.Error()
				return
			}
		}
	}
	bin, ok := languages[c.Language]
	if !ok {
		r.Status = "Неизвестный язык"
		return
	}
	path := filepath.Join(a.opt, "bin", bin)
	if s, err := os.Stat(path); err != nil || !s.Mode().IsRegular() || s.Mode().Perm()&0111 == 0 {
		r.Status = "Интерпретатор недоступен: " + bin
		return
	}
	cred, err := a.scriptUser()
	if err != nil {
		r.Status = "Недоступна учётная запись sms2gram-run"
		return
	}
	// The parent and source stay owned by the service. Only work is writable.
	dir, err := os.MkdirTemp("", "sms2gram-script-")
	if err != nil {
		r.Status = "Ошибка временного каталога"
		return
	}
	defer os.RemoveAll(dir)
	work := filepath.Join(dir, "work")
	file := filepath.Join(dir, "script")
	if os.Chmod(dir, 0711) != nil || os.Mkdir(work, 0700) != nil || os.Chown(work, int(cred.Uid), int(cred.Gid)) != nil || os.WriteFile(file, []byte(c.Code), 0400) != nil || os.Chown(file, 0, int(cred.Gid)) != nil || os.Chmod(file, 0440) != nil {
		r.Status = "Не удалось подготовить запуск с ограниченными правами"
		return
	}
	argv := []string{file}
	if c.Language == "python" {
		argv = []string{"-I", "-B", file}
		if check {
			argv = []string{"-I", "-B", "-c", `import sys; p=sys.argv[1]; compile(open(p,"rb").read(),p,"exec")`, file}
		}
	} else if check {
		argv = []string{"-n", file}
	}
	argv = append(argv, args...)
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, argv...)
	cmd.Dir = work
	cmd.Env = []string{"PATH=" + filepath.Join(a.opt, "bin") + ":/bin:/usr/bin", "HOME=" + work, "TMPDIR=" + work, "LANG=C.UTF-8"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: cred, Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 500 * time.Millisecond
	var out, diagnostic limitedOutput
	cmd.Stdout = &out
	cmd.Stderr = &diagnostic
	if err = cmd.Start(); err != nil {
		r.Status = "Ошибка запуска " + bin
		r.Stderr = err.Error()
		return
	}
	err = cmd.Wait()
	// Clean up any background jobs that kept running after the script exited.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	r.Stdout = strings.ToValidUTF8(out.buf.String(), "�")
	r.Stderr = strings.ToValidUTF8(diagnostic.buf.String(), "�")
	r.OutputLimited = out.limited
	if diagnostic.limited {
		r.Stderr += "\n..."
	}
	if ctx.Err() != nil {
		r.Status = "Время выполнения истекло"
		return
	}
	if err != nil {
		r.ExitCode = cmd.ProcessState.ExitCode()
		if r.ExitCode == 0 {
			r.ExitCode = -1
		}
		r.Status = fmt.Sprintf("Ошибка выполнения (код %d)", r.ExitCode)
		if check {
			r.Status = "Ошибка проверки синтаксиса"
			if lines := errorLine.FindAllStringSubmatch(r.Stderr, -1); len(lines) > 0 {
				r.Line, _ = strconv.Atoi(lines[len(lines)-1][1])
			}
		}
		return
	}
	r.ExitCode = 0
	r.Status = "Выполнено"
	if check {
		r.Status = "Синтаксис проверен"
	}
	return
}
