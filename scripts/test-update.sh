#!/bin/sh
# Linux integration test: exercise the release init script in HTTP and HTTPS modes.
set -eu
root=$(mktemp -d)
svc="$root/etc/init.d/S99sms2gram-ui"
cleanup() {
 [ ! -x "$svc" ] || "$svc" stop
 rm -rf "$root"
}
trap cleanup EXIT
mkdir -p "$root/etc/sms2gram-ui" "$root/bin" "$root/etc/init.d"
port=$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])')
echo "127.0.0.1:$port" >"$root/etc/sms2gram-ui/listen"
sed -e "s|/opt|$root|g" -e "s|/tmp/sms2gram-ui.update|$root/update|g" \
 -e 's|"$bin" --listen|"$bin" --opt "'"$root"'" --listen|' \
 packaging/entware/S99sms2gram-ui >"$svc"
chmod +x "$svc"
bin="$root/bin/sms2gram-ui"
go build -ldflags '-X main.version=v0.1.0' -o "$bin" ./cmd/sms2gram-ui
go build -ldflags '-X main.version=v0.1.1' -o "$bin.next" ./cmd/sms2gram-ui
"$svc" start
"$svc" health v0.1.0
test ! -e "$root/etc/sms2gram-ui/tls/cert.pem"
url="http://127.0.0.1:$port"
curl -fsS --noproxy '*' -c "$root/cookies" -H 'Content-Type: application/json' \
 -d '{"new_password":"fixture-password"}' "$url/api/password" >/dev/null
curl -fsS --noproxy '*' -b "$root/cookies" "$url/api/session" >/dev/null
csrf=$(awk '$6 == "sms2gram_csrf_http" {print $7}' "$root/cookies")
curl -fsS --noproxy '*' -b "$root/cookies" -H 'Content-Type: application/json' \
 -H "X-CSRF-Token: $csrf" -d '{}' "$url/api/logout" >/dev/null
# A package update runs the staged service and installs it after the health check.
cp "$svc" "$root/staged-service"
echo '# staged service' >>"$root/staged-service"
mkdir "$root/update"
"$root/staged-service" apply v0.1.1
grep -q "^# staged service$" "$svc"
"$svc" health v0.1.1
mkdir "$root/update"
printf '#!/bin/sh\nexit 1\n' >"$bin.next"
chmod +x "$bin.next"
if "$svc" apply v0.1.2; then exit 1; fi
"$svc" health v0.1.1

echo "https://127.0.0.1:$port" >"$root/etc/sms2gram-ui/listen"
"$svc" restart
"$svc" health v0.1.1
curl -fsS --noproxy '*' --cacert "$root/etc/sms2gram-ui/tls/cert.pem" "https://127.0.0.1:$port/healthz" | grep -qx v0.1.1
