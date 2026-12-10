#!/opt/bin/sh
set -eu
PATH=/opt/bin:/opt/sbin:/bin:/sbin:/usr/bin
export PATH
dir=/opt/share/sms2gram-ui/install
hook=/opt/etc/init.d/S00sms2gram-ui-setup
service=/opt/etc/init.d/S99sms2gram-ui
lock=/tmp/sms2gram-ui.setup
mkdir "$lock" 2>/dev/null || exit 0
trap 'rc=$?; rmdir "$lock"; [ "$rc" = 0 ] || logger -t sms2gram-ui "ОШИБКА установки ($rc)"' EXIT
i=0
while [ -f /opt/etc/init.d/doinstall ] || [ ! -x /opt/bin/opkg ]; do
 i=$((i+1)); [ "$i" -lt 300 ] || exit 1; sleep 2
done
if ! opkg status sms2gram | grep -q '^Status: .* installed'; then
 mkdir -p /opt/etc/opkg
 if [ ! -e /opt/etc/opkg/feedly.conf ]; then
  printf '%s\n' 'src/gz feedly_aarch64-3.10 https://spatiumstas.github.io/feedly/aarch64-3.10' >/opt/etc/opkg/feedly.conf
 fi
 opkg update && opkg install sms2gram
fi
mkdir -p /opt/bin /opt/etc/init.d
cp "$dir/sms2gram-ui" /opt/bin/.sms2gram-ui.install
chmod 755 /opt/bin/.sms2gram-ui.install
mv -f /opt/bin/.sms2gram-ui.install /opt/bin/sms2gram-ui
cp "$dir/S99sms2gram-ui" "$service"
chmod 755 "$service"
"$service" start
"$service" health "$(cat "$dir/version")"
logger -t sms2gram-ui "Готово: панель доступна по адресу $("$service" address)"
rm -f "$hook"
rm -r "$dir"
