#!/bin/bash
# Runs as root inside the disposable VM. Answers: can a systemd-started ssh, running as
# a system user, read a key under /etc/hop and dial a non-standard port with SELinux on?
# Answer: not with ExecStart=/usr/bin/ssh. vm-variants.sh finds a way that works.
# Usage: limactl shell VM sudo bash -s < vm-selinux.sh, then the other two vm-*.sh
set -uo pipefail
HUB=/tmp/hub.linux
W=/tmp/hopw; rm -rf "${W:?}"; mkdir -p "$W"
echo "## system"
. /etc/os-release; echo "$PRETTY_NAME | selinux=$(getenforce 2>/dev/null || echo none) | $(ssh -V 2>&1) | $(systemctl --version | head -1) | bash $BASH_VERSION"
sshd -T 2>/dev/null | grep -E '^(port|listenaddress|permitrootlogin|pubkeyauthentication|authorizedkeysfile|hostkey|allowusers|persourcepenalties|usepam) ' | sed 's/^/  /'

echo "## setup"
for k in hub person ma; do ssh-keygen -q -t ed25519 -N '' -C "$k" -f "$W/$k"; done
systemctl stop hop-dial hop-poc 2>/dev/null
cp "$HUB" /usr/local/bin/hop-poc && chmod 755 /usr/local/bin/hop-poc; restorecon /usr/local/bin/hop-poc 2>/dev/null
systemd-run --quiet --unit=hop-poc /usr/local/bin/hop-poc -listen 0.0.0.0:17300 -hostkey "$W/hub" -people "$W/person.pub"
sleep 1
P="ssh -F /dev/null -o BatchMode=yes -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=$W/kh -o LogLevel=ERROR -p 17300"
CODE=$($P -i "$W/person" me@127.0.0.1 invite vm-a </dev/null)
$P -i "$W/ma" enroll@127.0.0.1 "$CODE" </dev/null | head -1
$P -i "$W/person" me@127.0.0.1 confirm vm-a </dev/null

useradd --system --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin hop-dial 2>/dev/null
install -d -m 0755 /etc/hop
install -m 0640 -o root -g hop-dial "$W/ma" /etc/hop/id_ed25519
echo "[127.0.0.1]:17300 $(cut -d' ' -f1,2 "$W/hub.pub")" >/etc/hop/known_hosts
cat >/etc/systemd/system/hop-dial.service <<EOF
[Unit]
Description=hop dial-in
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0
[Service]
User=hop-dial
ExecStart=/usr/bin/ssh -N -T -F /dev/null -i /etc/hop/id_ed25519 -p 17300 -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile=/etc/hop/known_hosts -o GlobalKnownHostsFile=/dev/null -o ExitOnForwardFailure=yes -o ConnectTimeout=15 -o ServerAliveInterval=15 -o ServerAliveCountMax=3 -R 22:127.0.0.1:22 machine@127.0.0.1
Restart=always
RestartSec=10
[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload; systemctl start hop-dial; sleep 2

echo "## result"
echo "service: $(systemctl is-active hop-dial)"
ls -lZ /etc/hop/ /usr/bin/ssh 2>/dev/null | sed 's/^/  /'
PID=$(systemctl show -p MainPID --value hop-dial); echo "domain: $(ps -o label=,user=,args= -p "$PID" 2>/dev/null | cut -c1-90)"
$P -i "$W/person" me@127.0.0.1 ls </dev/null
$P -i "$W/person" me@127.0.0.1 check vm-a </dev/null
journalctl -u hop-dial --no-pager -n 5 -o cat | sed 's/^/  log: /'
echo "avc: $(ausearch -m avc -ts recent 2>/dev/null | grep -c denied || true)"
ausearch -m avc -ts recent 2>/dev/null | grep denied | tail -5
