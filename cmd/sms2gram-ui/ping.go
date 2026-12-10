package main

import (
	"context"
	"fmt"
	"net/netip"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	hostLabel  = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
	pingCounts = regexp.MustCompile(`(?m)^3 packets transmitted, ([0-3]) packets received,`)
	pingTimes  = regexp.MustCompile(`(?m)^round-trip min/avg/max = [0-9.]+/([0-9]+(?:\.[0-9]+)?)/[0-9.]+ ms`)
)

func validPingHost(host string) bool {
	name := strings.TrimSuffix(host, ".")
	if len(name) > 253 {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func ping(ctx context.Context, args []string, opt string, lookup func(context.Context, string, string) ([]netip.Addr, error)) string {
	if len(args) != 1 {
		return "<IP или имя>"
	}
	target := args[0]
	addr, err := netip.ParseAddr(target)
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if err != nil {
		if !validPingHost(target) {
			return "<IP или имя>"
		}
		// Leave time for all three probes, even if a DNS server is slow.
		dnsCtx, done := context.WithTimeout(ctx, 3*time.Second)
		addrs, err := lookup(dnsCtx, "ip", target)
		done()
		if err != nil || len(addrs) == 0 {
			return target + ": ошибка DNS"
		}
		addr = addrs[0].Unmap()
		for _, candidate := range addrs {
			if candidate.Unmap().Is4() {
				addr = candidate.Unmap()
				break
			}
		}
		target += " (" + addr.String() + ")"
	}
	bin := "ping"
	if addr.Is6() {
		bin = "ping6"
	}
	cmd := exec.CommandContext(ctx, filepath.Join(opt, "bin", bin), "-q", "-c", "3", "-w", "4", "-W", "2", addr.String())
	cmd.Env = []string{"LC_ALL=C"}
	output, err := cmd.Output()
	if ctx.Err() != nil {
		return target + ": истекло время проверки"
	}
	// BusyBox also exits with status 1 when probes get no reply.
	if err != nil && (cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1) {
		return target + ": ошибка запуска ping"
	}
	stats := string(output)
	count := pingCounts.FindStringSubmatch(stats)
	if count == nil {
		return target + ": ошибка выполнения ping"
	}
	if count[1] == "0" {
		return target + ": 0/3, нет ответа"
	}
	times := pingTimes.FindStringSubmatch(stats)
	if times == nil {
		return target + ": ошибка чтения результата ping"
	}
	avg := times[1]
	if strings.Contains(avg, ".") {
		avg = strings.TrimSuffix(strings.TrimRight(avg, "0"), ".")
	}
	return fmt.Sprintf("%s: %s/3, среднее %s мс", target, count[1], avg)
}
