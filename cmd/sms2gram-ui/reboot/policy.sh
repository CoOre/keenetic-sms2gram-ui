# Fields are validated by the panel and may not contain whitespace.
read_policy() {
    if [ -f /opt/etc/sms2gram-ui/trusted-numbers.json ]; then
        /opt/bin/jq -er --slurpfile book /opt/etc/sms2gram-ui/trusted-numbers.json '
          select(.enabled == true) | [.name, ([$book[0].numbers[] | select(.reboot == true) | .number | ltrimstr("+")] | join(",")), .interface] | @tsv' /opt/etc/sms2gram-ui/reboot.json
        return
    fi
    /opt/bin/jq -er 'select(.enabled == true) | [.name, (.number | ltrimstr("+")), .interface] | @tsv' /opt/etc/sms2gram-ui/reboot.json
}
load_policy() {
    policy=$(read_policy) || return 1
    read -r trigger senders iface <<FIELDS
$policy
FIELDS
    [ -n "$trigger" ] && [ -n "$senders" ] && [ -n "$iface" ]
}
policy_current() {
    latest=$(read_policy) && [ "$latest" = "$policy" ]
}
