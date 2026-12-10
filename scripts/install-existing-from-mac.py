#!/usr/bin/env python3
"""Install the local dev package via the Keenetic CLI's exec sh command."""
import base64
import io
import hashlib
import os
from pathlib import Path
import subprocess
import sys
import tarfile

ROOT = Path(__file__).resolve().parents[1]
ARCHIVE = "sms2gram-ui_dev_aarch64.tar.gz"


def deploy():
    settings = {}
    for line in (ROOT / ".env").read_text().splitlines():
        key, sep, value = line.partition("=")
        if sep and key in {"ROUTER_HOST", "ROUTER_USER", "ROUTER_PASSWORD"}:
            if len(value) > 1 and value[0] == value[-1] and value[0] in ("'", '"'):
                value = value[1:-1]
            settings[key] = value

    archive = (ROOT / "dist" / ARCHIVE).read_bytes()
    checksums = (ROOT / "dist/sha256sums.txt").read_text().splitlines()
    digest = hashlib.sha256(archive).hexdigest()
    if not any(row.split() == [digest, ARCHIVE] for row in checksums):
        raise ValueError("SHA-256 локального архива не совпадает")

    with tarfile.open(fileobj=io.BytesIO(archive)) as package:
        member = package.extractfile("./opt/bin/sms2gram-ui")
        binary_hash = hashlib.sha256(member.read()).hexdigest()

    needed_kib = 5 * ((len(archive) + 1023) // 1024) + 2048
    setup = (ROOT / "scripts/install-existing.sh").read_bytes()
    payload = b"".join([
        b"set -eu\nexport PATH=/opt/bin:/opt/sbin:/bin:/sbin:/usr/bin\numask 077\n",
        b'test "$(uname -m)" = aarch64 && test -x /opt/bin/opkg || exit 1\n',
        b'opkg status sms2gram | grep -q "^Status: .* installed" || exit 1\n',
        b"free=$(df -Pk /opt | awk 'END {print $4}')\n",
        f'[ "$free" -ge {needed_kib} ] || {{ echo "Недостаточно места в /opt"; exit 1; }}\n'.encode(),
        b'dir=$(mktemp -d /opt/.sms2gram-upload.XXXXXX)\n',
        b"""trap 'rm -rf "$dir"' EXIT\n""",
        b'cat > "$dir/setup" <<\'END_SMS2GRAM_SETUP\'\n',
        setup, b"\nEND_SMS2GRAM_SETUP\n",
        b'/opt/bin/busybox base64 -d > "$dir/ui.tar.gz" <<\'END_SMS2GRAM_ARCHIVE\'\n',
        base64.encodebytes(archive), b"END_SMS2GRAM_ARCHIVE\n",
        f'/opt/bin/sh "$dir/setup" "$dir/ui.tar.gz" {digest}\n'.encode(),
        b'pid=$(cat /opt/var/run/sms2gram-ui.pid)\n',
        b'actual=$(/opt/bin/busybox sha256sum "/proc/$pid/exe" | cut -d" " -f1)\n',
        f'test "$actual" = "{binary_hash}" || {{ echo "Ошибка проверки запущенного бинарника"; exit 1; }}\n'.encode(),
        b'echo "SHA-256 running UI: $actual"\n',
        b'echo "$(/opt/etc/init.d/S99sms2gram-ui address)/healthz: OK"\n',
        b'if /opt/etc/init.d/S97sms-watch status; then echo "sms-watch: running"; else echo "sms-watch: unavailable"; fi\n',
        b"df -k /opt\nexit 0\n",
    ])
    user, host = settings["ROUTER_USER"], settings["ROUTER_HOST"]
    if not user or not host or not settings["ROUTER_PASSWORD"]:
        raise ValueError("Заполните ROUTER_HOST, ROUTER_USER и ROUTER_PASSWORD в .env")
    result = subprocess.run(
        ["sshpass", "-e", "ssh", "-T", "-o", "StrictHostKeyChecking=yes",
         "-o", "ConnectTimeout=8", "-o", "NumberOfPasswordPrompts=1",
         "-l", user, "--", host, "exec sh"],
        input=payload, env={**os.environ, "SSHPASS": settings["ROUTER_PASSWORD"]},
        timeout=120,
    )
    return result.returncode


if __name__ == "__main__":
    try:
        sys.exit(deploy())
    except (OSError, KeyError, ValueError, subprocess.TimeoutExpired) as exc:
        sys.exit(str(exc))
