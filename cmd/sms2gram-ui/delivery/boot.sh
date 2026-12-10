#!/bin/sh
if [ -f /opt/etc/sms2gram-ui/trusted-numbers.json ]; then
  case "${1:-}" in start|restart) ;; *) exit 0;; esac
  state=/tmp/sms-boot-notice
  umask 077
  mkdir "$state" 2>/dev/null || exit 0
  (
    book=/opt/etc/sms2gram-ui/trusted-numbers.json
    base=http://127.0.0.1:79/rci
    while ! /opt/bin/curl -fsS --max-time 6 "$base/show/interface/@IFACE@" |
      /opt/bin/jq -e '.sim == "READY" and ((.operator // "") | length > 0)' >/dev/null; do sleep 15; done
    pending=$(/opt/bin/jq -er '.numbers[] | select(.forward) | .number' "$book") || exit 0
    while [ -n "$pending" ]; do
      retry=
      for to in $pending; do
        /opt/bin/jq -e --arg n "$to" 'any(.numbers[]; .number == $n and .forward)' "$book" >/dev/null || continue
        payload=$(/opt/bin/jq -nc --arg n "$to" '{sms:{send:{interface:"@IFACE@",to:$n,message:"Роутер включён."}}}') || exit 1
        if ! result=$(/opt/bin/curl -fsS --max-time 30 -H 'Content-Type: application/json' --data-binary "$payload" "$base/"); then
          logger -t sms-boot "Startup SMS submission outcome unknown"
        elif printf '%s' "$result" | /opt/bin/jq -e 'any(.. | objects; .status? == "error")' >/dev/null; then
          retry="$retry $to"
        elif printf '%s' "$result" | /opt/bin/jq -e '.sms | has("send")' >/dev/null; then
          logger -t sms-boot "Startup SMS submitted on @IFACE@"
        else
          logger -t sms-boot "Unexpected startup SMS response"
        fi
      done
      pending=$retry
      [ -z "$pending" ] || sleep 60
    done
  ) </dev/null >/dev/null 2>&1 &
  exit 0
fi
