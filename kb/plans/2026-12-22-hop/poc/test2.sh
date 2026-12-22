#!/bin/bash
# Re-run of the parts test.sh got wrong. Each part has its own hub, sshd, ports and
# folder, so parts can run at the same time:  test2.sh <copy|limits|check> <base port>
set -uo pipefail
cd "$(dirname "$0")"
PART=$1; HUB=$2; SSHD=$(($2 + 1))
W=$PWD/run-$PART
ME=$(id -un)
pids=()
cleanup() { for p in "${pids[@]}"; do kill -9 "$p" 2>/dev/null; done; }
trap cleanup EXIT

rm -rf "${W:?}"; mkdir -p "$W"; chmod 700 "$W"
for k in hub_host person ma mb sshd; do ssh-keygen -q -t ed25519 -N '' -C "$k" -f "$W/$k"; done
cat >"$W/sshd.conf" <<EOF
Port $SSHD
ListenAddress 127.0.0.1
HostKey $W/sshd
PidFile $W/sshd.pid
AuthorizedKeysFile $W/person.pub
StrictModes no
UsePAM no
PasswordAuthentication no
Subsystem sftp internal-sftp
EOF
cat >"$W/ssh_config" <<EOF
Host hop
  HostName 127.0.0.1
  Port $HUB
  User $ME
  IdentityFile $W/person
Host *.hop
  ProxyJump hop
  User $ME
  IdentityFile $W/person
Host *
  IdentitiesOnly yes
  BatchMode yes
  ConnectTimeout 8
  UserKnownHostsFile $W/known_hosts
  GlobalKnownHostsFile /dev/null
  StrictHostKeyChecking accept-new
EOF
S="ssh -F $W/ssh_config -o LogLevel=ERROR"
/usr/sbin/sshd -D -e -f "$W/sshd.conf" 2>"$W/sshd.log" & pids+=($!)
./hub.bin -listen 127.0.0.1:$HUB -hostkey "$W/hub_host" -people "$W/person.pub" 2>"$W/hub.log" & pids+=($!)
sleep 0.7
for m in ma:vendor-a mb:vendor-b; do
  code=$($S hop invite ${m##*:})
  $S -i "$W/${m%%:*}" -p $HUB enroll@127.0.0.1 "$code" >/dev/null
  $S hop confirm ${m##*:} >/dev/null
done
$S -N -T -i "$W/ma" -o ExitOnForwardFailure=yes -p $HUB -R 22:127.0.0.1:$SSHD machine@127.0.0.1 & pids+=($!)
sleep 0.7

echo "## $PART"
case $PART in
copy)
  head -c 5000000 /dev/urandom >"$W/blob"
  scp -q -F "$W/ssh_config" "$W/blob" "vendor-a.hop:$W/blob.copy" && cmp "$W/blob" "$W/blob.copy" && echo "scp 5MB identical"
  rsync -a -e "ssh -F $W/ssh_config" "$W/blob" "vendor-a.hop:$W/blob.rsync" && cmp "$W/blob" "$W/blob.rsync" && echo "rsync 5MB identical"
  ;;
limits) # vendor-b's key is valid and NOT connected, so each refusal comes from the check itself
  M="ssh -F $W/ssh_config -i $W/mb -p $HUB"
  echo "- publish unlisted port 8787:"; $M -N -o ExitOnForwardFailure=yes -R 8787:127.0.0.1:1 machine@127.0.0.1 2>&1; echo "  exit=$?"
  echo "- run a hub command:"; $M machine@127.0.0.1 ls 2>&1; echo "  exit=$?"
  echo "- reach vendor-a:"; $M -W vendor-a:22 machine@127.0.0.1 </dev/null 2>&1; echo "  exit=$?"
  echo "- open -L to vendor-a and use it:"; $M -N -L 127.0.0.1:$(($HUB + 5)):vendor-a:22 machine@127.0.0.1 2>"$W/L.log" & L=$!; pids+=($L)
  sleep 1; echo "  banner: '$(nc -w 2 127.0.0.1 $(($HUB + 5)) </dev/null | head -c 20)'"; kill $L
  sleep 0.3; echo "- publish 22 itself (allowed) while vendor-a is up:"; $M -N -o ExitOnForwardFailure=yes -R 22:127.0.0.1:$SSHD machine@127.0.0.1 & pids+=($!); sleep 0.7; $S hop ls
  echo "- hub log:"; grep -E 'deny|publish' "$W/hub.log" | cut -c17-
  ;;
check)
  $S hop check vendor-a
  kill "$(cat "$W/sshd.pid")"; sleep 0.4; $S hop check vendor-a
  kill "${pids[2]}"; sleep 0.4; $S hop check vendor-a
  ;;
esac
