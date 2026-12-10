package main

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func installTestPing(t *testing.T, opt, bin, address, output string, status string) {
	t.Helper()
	dir := filepath.Join(opt, "bin")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n" +
		"[ \"$#\" = 8 ] && [ \"$*\" = '-q -c 3 -w 4 -W 2 " + address + "' ] || exit 2\n" +
		"cat <<'EOF_STATS'\n" + output + "\nEOF_STATS\nexit " + status + "\n"
	if err := os.WriteFile(filepath.Join(dir, bin), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
}

const pingPartial = "3 packets transmitted, 2 packets received, 33% packet loss\nround-trip min/avg/max = 20.000/24.000/28.000 ms"

func TestPing(t *testing.T) {
	const noReply = "3 packets transmitted, 0 packets received, 100% packet loss"
	for _, tc := range []struct {
		input, dns, ip, bin, output, status, want string
	}{
		{"192.168.1.10", "", "192.168.1.10", "ping", pingPartial, "1", "192.168.1.10: 2/3, среднее 24 мс"},
		{"1.1.1.1", "", "1.1.1.1", "ping", noReply, "1", "1.1.1.1: 0/3, нет ответа"},
		{"2001:db8::1", "", "2001:db8::1", "ping6", pingPartial, "0", "2001:db8::1: 2/3, среднее 24 мс"},
		{"example.org", "2001:db8::2 192.0.2.1", "192.0.2.1", "ping", pingPartial, "0", "example.org (192.0.2.1): 2/3, среднее 24 мс"},
		{"nas", "2001:db8::2", "2001:db8::2", "ping6", noReply, "1", "nas (2001:db8::2): 0/3, нет ответа"},
		{"unknown.test", "error", "", "", "", "", "unknown.test: ошибка DNS"},
		{"127.0.0.1", "", "", "", "", "", "127.0.0.1: ошибка запуска ping"},
		{"", "", "", "", "", "", "<IP или имя>"},
		{"a b", "", "", "", "", "", "<IP или имя>"},
		{"-c", "", "", "", "", "", "<IP или имя>"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			opt := t.TempDir()
			if tc.bin != "" {
				installTestPing(t, opt, tc.bin, tc.ip, tc.output, tc.status)
			}
			lookup := func(ctx context.Context, network, host string) ([]netip.Addr, error) {
				if _, ok := ctx.Deadline(); !ok || host != tc.input || network != "ip" || tc.dns == "" {
					t.Fatal("unexpected DNS lookup", network, host)
				}
				if tc.dns == "error" {
					return nil, errors.New("unknown name")
				}
				var addresses []netip.Addr
				for _, ip := range strings.Fields(tc.dns) {
					addresses = append(addresses, netip.MustParseAddr(ip))
				}
				return addresses, nil
			}
			if got := ping(context.Background(), strings.Fields(tc.input), opt, lookup); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
