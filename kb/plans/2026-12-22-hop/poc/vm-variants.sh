#!/bin/bash
# Runs as root inside the VM after vm-selinux.sh. Tries several ways for systemd to start ssh.
set -uo pipefail
W=/tmp/hopw
P="ssh -F /dev/null -o BatchMode=yes -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=$W/kh -o LogLevel=ERROR -p 17300 -i $W/person"
ARGS="-N -T -F /dev/null -i /etc/hop/id_ed25519 -p 17300 -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile=/etc/hop/known_hosts -o GlobalKnownHostsFile=/dev/null -o ExitOnForwardFailure=yes -o ConnectTimeout=15 -o ServerAliveInterval=15 -o ServerAliveCountMax=3 -R 22:127.0.0.1:22 machine@127.0.0.1"
systemctl stop hop-dial 2>/dev/null
semodule -DB 2>/dev/null; echo "dontaudit off: $?"

try() { # name, extra unit lines, ExecStart
  local u=hop-try-$1
  printf '[Service]\n%s\nExecStart=%s\n' "$2" "$3" >/run/systemd/system/$u.service
  systemctl daemon-reload; systemctl start $u; sleep 2.5
  local pid; pid=$(systemctl show -p MainPID --value $u)
  echo "## $1: $(systemctl is-active $u) | domain=$(ps -o label= -p "$pid" 2>/dev/null) | user=$(ps -o user= -p "$pid" 2>/dev/null) | cmd=$(ps -o comm= -p "$pid" 2>/dev/null)"
  $P me@127.0.0.1 ls </dev/null | sed 's/^/   hub sees: /'
  $P me@127.0.0.1 check vm-a </dev/null | sed 's/^/   check: /'
  journalctl -u $u --no-pager -n 3 -o cat | grep -iE 'denied|fail|error' | head -2 | sed 's/^/   log: /'
  systemctl stop $u; rm -f /run/systemd/system/$u.service; sleep 0.5
}
try direct-user   "User=hop-dial" "/usr/bin/ssh $ARGS"
try direct-root   ""              "/usr/bin/ssh $ARGS"
try shell-exec    "User=hop-dial" "/bin/sh -c 'exec /usr/bin/ssh $ARGS'"
try sectx         $'User=hop-dial\nSELinuxContext=-system_u:system_r:unconfined_service_t:s0' "/usr/bin/ssh $ARGS"
try env-exec      "User=hop-dial" "/usr/bin/env ssh $ARGS"
echo "## denials"
ausearch -m avc,user_avc,selinux_err -ts recent 2>/dev/null | grep -E 'denied|SELINUX_ERR' | grep -E 'ssh|hop' | sed -E 's/.*avc: +//' | sort | uniq -c | sort -rn | head -8
semodule -B 2>/dev/null
systemctl daemon-reload
