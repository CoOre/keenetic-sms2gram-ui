#!/opt/bin/sh
# Run inside the target's active Entware. Arguments: release archive and SHA-256.
set -eu
export PATH=/opt/bin:/opt/sbin:/bin:/sbin:/usr/bin
[ "$(uname -m)" = aarch64 ] && [ -x /opt/bin/opkg ] || { echo "Требуется Entware aarch64" >&2; exit 1; }
[ "$#" = 2 ] || { echo "install-existing.sh ARCHIVE SHA256" >&2; exit 2; }
actual=$(sha256sum "$1" | cut -d' ' -f1)
[ "$actual" = "$2" ] || { echo "SHA-256 не совпадает" >&2; exit 1; }
opkg status sms2gram | grep -q '^Status: .* installed' || { echo "Установите sms2gram через opkg" >&2; exit 1; }
need=$(du -k "$1" | awk '{print $1*4 + 1024}')
free=$(df -Pk /opt | awk 'END {print $4}')
[ "$free" -ge "$need" ] || { echo "Недостаточно места в /opt" >&2; exit 1; }
umask 077
stage=$(mktemp -d /opt/.sms2gram-ui.XXXXXX)
trap 'rm -rf "$stage"' EXIT
tar -xzf "$1" -C "$stage" ./opt/bin/sms2gram-ui ./opt/etc/init.d/S99sms2gram-ui
bin=/opt/bin/sms2gram-ui
svc=/opt/etc/init.d/S99sms2gram-ui
chmod 755 "$stage$bin" "$stage$svc"
tag=$("$stage$bin" --version | cut -d' ' -f1)
if [ -x "$bin" ]; then
 [ -x "$svc" ] && mkdir /tmp/sms2gram-ui.update || exit 1
 mv "$stage$bin" "$bin.next" || { rmdir /tmp/sms2gram-ui.update; exit 1; }
 "$stage$svc" apply "$tag"
else
 mv "$stage$svc" "$svc"; mv "$stage$bin" "$bin"
 "$svc" start && "$svc" health "$tag"
fi
