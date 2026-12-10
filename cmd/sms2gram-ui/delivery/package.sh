# sms2gram-ui delivery adapter for sms2gram 1.8.1
if [ -f /opt/etc/sms2gram-ui/trusted-numbers.json ]; then
  is_sms_forward_enabled() {
    /opt/bin/jq -e 'any(.numbers[]; .forward)' /opt/etc/sms2gram-ui/trusted-numbers.json >/dev/null
  }
  send_to_sms_forward() {
    local body iface
    iface="${4:-${INTERFACE_ID:-@IFACE@}}"
    body=$(build_notification_message "$1" "$2" "$3" "$iface" plain "${5:-normal}" "${6:-}") || return 1
    body=$(truncate_text_chars "$body" "$SMS_FORWARD_LIMIT") || return 1
    printf '%s' "$body" | SMS2GRAM_UI_BACKEND="$SMS_FORWARD_BACKEND" /opt/bin/sms2gram-ui --interface "$iface" --forward-sms
    case $? in
      0) return 0;;
      # The remaining recipients are already in our durable queue. Keep the
      # original SMS and avoid a second copy in the package retry queue.
      3) finalize_on_success=0; return 0;;
      *) return 1;;
    esac
  }
  /opt/bin/sms2gram-ui --retry-sms || logger -t sms2gram-ui "SMS delivery queue unavailable"
fi
