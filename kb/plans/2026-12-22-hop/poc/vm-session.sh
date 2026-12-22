#!/bin/bash
# Runs as root inside the VM after vm-selinux.sh, whose hub is still up.
set -uo pipefail
W=/tmp/hopw
sed -i 's#^ExecStart=/usr/bin/ssh #ExecStart=/usr/bin/env ssh #' /etc/systemd/system/hop-dial.service
systemctl daemon-reload; systemctl enable --now hop-dial 2>&1 | tail -1; sleep 1.5
install -d -m 0700 /root/.ssh; touch /root/.ssh/authorized_keys; chmod 600 /root/.ssh/authorized_keys
grep -q 'hop:me$' /root/.ssh/authorized_keys || sed 's/ person$/ hop:me/' "$W/person.pub" >>/root/.ssh/authorized_keys
restorecon -R /root/.ssh 2>/dev/null
cat >"$W/cfg" <<EOF
Host hop
  HostName 127.0.0.1
  Port 17300
Host *.hop
  ProxyJump hop
  User root
Host *
  IdentityFile $W/person
  IdentitiesOnly yes
  BatchMode yes
  StrictHostKeyChecking accept-new
  UserKnownHostsFile $W/kh
  LogLevel ERROR
EOF
S="ssh -F $W/cfg"
$S vm-a.hop 'echo "logged in as $(id -un), service $(systemctl is-active hop-dial)"; systemd-run --quiet --on-active=2 --timer-property=AccuracySec=100ms systemctl restart hop-dial && echo "restart scheduled, session still alive"' </dev/null
A=$(systemctl show -p MainPID --value hop-dial); sleep 4; B=$(systemctl show -p MainPID --value hop-dial)
echo "restarted: $([ "$A" != "$B" ] && echo yes || echo no), service $(systemctl is-active hop-dial)"
$S vm-a.hop 'echo "logged in again"' </dev/null
echo "sshd log of the periodic check:"; journalctl -u sshd --no-pager -o cat -n 40 | grep -iE 'hop-check|preauth|closed' | tail -3
sed -i '/ hop:me$/d' /root/.ssh/authorized_keys
