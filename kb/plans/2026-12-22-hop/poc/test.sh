#!/bin/bash
# End-to-end PoC run on loopback: stock ssh/sshd on both ends, the Go hub in the middle.
# Uses its own ssh_config (-F), so ~/.ssh is never read or written.
set -uo pipefail
cd "$(dirname "$0")"
W=$PWD/run
ME=$(id -un)
HUB=27300
pids=()
cleanup() { for p in "${pids[@]}"; do kill -9 "$p" 2>/dev/null; done; }
trap cleanup EXIT

rm -rf "${W:?}"; mkdir -p "$W"; chmod 700 "$W"
go build -o "$W/hub" . || exit 1

for k in hub_host person stranger ma mb sshd_a sshd_b; do
  ssh-keygen -q -t ed25519 -N '' -C "$k" -f "$W/$k"
done
cp "$W/person.pub" "$W/people"

for m in a:27322 b:27323; do
  n=${m%%:*}; p=${m##*:}
  cat >"$W/sshd_$n.conf" <<EOF
Port $p
ListenAddress 127.0.0.1
HostKey $W/sshd_$n
PidFile $W/sshd_$n.pid
AuthorizedKeysFile $W/person.pub
StrictModes no
UsePAM no
PasswordAuthentication no
EOF
  /usr/sbin/sshd -D -e -f "$W/sshd_$n.conf" 2>"$W/sshd_$n.log" & pids+=($!)
done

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
  LogLevel ERROR
EOF
S="ssh -F $W/ssh_config"

"$W/hub" -listen 127.0.0.1:$HUB -hostkey "$W/hub_host" -people "$W/people" 2>"$W/hub.log" & HUBPID=$!; pids+=($HUBPID)
sleep 1

dial() { # key localport remote-port  -> starts a machine-side stock ssh, sets LAST
  ssh -F "$W/ssh_config" -N -T -i "$W/$1" -o ExitOnForwardFailure=yes -o ServerAliveInterval=15 \
    -p $HUB -R "$3:127.0.0.1:$2" machine@127.0.0.1 2>>"$W/dial_$1.log" & LAST=$!; pids+=($LAST)
}
enroll() { ssh -F "$W/ssh_config" -i "$W/$1" -p $HUB enroll@127.0.0.1 "$2"; }
say() { echo; echo "## $*"; }
now() { perl -MTime::HiRes=time -e 'printf "%.2f", time'; }

say "1 enroll over the same SSH port; code is single-use; pending machines cannot connect"
CA=$($S hop invite vendor-a); CB=$($S hop invite vendor-b)
enroll ma "$CA"; echo "exit=$?"
echo "reuse:"; enroll mb "$CA"; echo "exit=$?"
enroll mb "$CB" >/dev/null
dial ma 27322 22; sleep 1; kill -0 $LAST 2>/dev/null && echo "pending machine CONNECTED (bad)" || echo "pending machine refused: $(tail -1 "$W/dial_ma.log")"
$S hop confirm vendor-a; $S hop confirm vendor-b

say "2 stock ssh -R in, stock ssh -J by name out"
dial ma 27322 22; A=$LAST; dial mb 27323 22; B=$LAST; sleep 1
$S hop ls
echo "a -> $($S vendor-a.hop 'echo hello from $(ps -o command= -p $PPID | head -c 40)')"
$S vendor-a.hop true; $S vendor-b.hop true
echo "known_hosts entries:"; cut -d' ' -f1,2 "$W/known_hosts"
echo "host keys differ and match the machines' own: a=$(ssh-keygen -lf "$W/sshd_a.pub" | cut -d' ' -f2) b=$(ssh-keygen -lf "$W/sshd_b.pub" | cut -d' ' -f2)"
$S hop check vendor-a

say "3 file copy and port forwarding work unchanged"
head -c 5000000 /dev/urandom >"$W/blob"
scp -q -F "$W/ssh_config" "$W/blob" "vendor-a.hop:$W/blob.copy" && cmp "$W/blob" "$W/blob.copy" && echo "scp 5MB identical"
(cd "$W" && mkdir -p www && echo "page on the machine" >www/index.html && exec python3 -m http.server 27380 --bind 127.0.0.1 -d www >/dev/null 2>&1) & pids+=($!)
$S -N -L 27381:127.0.0.1:27380 vendor-a.hop & pids+=($!)
sleep 2; echo "-L: $(curl -s http://127.0.0.1:27381/)"

say "4 what a machine key cannot do"
echo "publish an unlisted port:"; ssh -F "$W/ssh_config" -N -i "$W/mb" -o ExitOnForwardFailure=yes -p $HUB -R 8787:127.0.0.1:1 machine@127.0.0.1; echo "exit=$?"
echo "run hub commands:"; ssh -F "$W/ssh_config" -i "$W/ma" -p $HUB machine@127.0.0.1 ls; echo "exit=$?"
echo "reach another machine:"; ssh -F "$W/ssh_config" -i "$W/ma" -p $HUB -W vendor-b:22 machine@127.0.0.1 </dev/null; echo "exit=$?"
echo "log in as a person:"; ssh -F /dev/null -o BatchMode=yes -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -i "$W/ma" -p $HUB "$ME@127.0.0.1" ls; echo "exit=$?"
echo "unknown key:"; ssh -F /dev/null -o BatchMode=yes -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -i "$W/stranger" -p $HUB "$ME@127.0.0.1" ls; echo "exit=$?"

say "5 second connection with the same key while the first is alive"
dial ma 27322 22; sleep 2; kill -0 $LAST 2>/dev/null && echo "second connection accepted (bad)" || echo "second connection refused"
echo "a still works: $($S vendor-a.hop echo yes)"

say "6 frozen machine connection (no FIN), then the machine reconnects"
kill -STOP $A; T0=$(now); dial ma 27322 22; A2=$LAST
until $S -o ConnectTimeout=3 vendor-a.hop true 2>/dev/null; do sleep 0.2; done
echo "usable again after $(perl -e "printf '%.1f', $(now)-$T0")s"
kill -9 $A 2>/dev/null

say "7 sshd down but tunnel up"
kill "$(cat "$W/sshd_a.pid")"; sleep 0.5; $S hop check vendor-a
/usr/sbin/sshd -D -e -f "$W/sshd_a.conf" 2>>"$W/sshd_a.log" & pids+=($!); sleep 0.5; $S hop check vendor-a

say "8 revoke with a session open"
$S vendor-a.hop 'sleep 60' & SA=$!; $S vendor-b.hop 'sleep 60' & SB=$!; pids+=($SA $SB); sleep 1.5
$S hop ls
T0=$(now); $S hop revoke vendor-a; wait $SA; echo "open session to a ended, exit=$?, after $(perl -e "printf '%.2f', $(now)-$T0")s"
sleep 0.5; kill -0 $A2 2>/dev/null && echo "a tunnel still up (bad)" || echo "a tunnel dropped"
kill -0 $SB 2>/dev/null && echo "session to b untouched"
dial ma 27322 22; sleep 1; kill -0 $LAST 2>/dev/null && echo "a reconnected (bad)" || echo "a reconnect refused: $(tail -1 "$W/dial_ma.log")"
$S hop ls

say "9 throughput on loopback (three SSH layers on this Mac)"
T0=$(now); $S vendor-b.hop 'head -c 400000000 /dev/zero' | wc -c; echo "$(perl -e "printf '%.0f MB/s', 400/($(now)-$T0)")"

say "10 idle machines vs hub memory"
kill $HUBPID; sleep 0.5
"$W/hub" -bulk -listen 127.0.0.1:27301 -hostkey "$W/hub_host" -people "$W/people" 2>"$W/hub_bulk.log" & H2=$!; pids+=($H2); sleep 1
echo "0 machines: $(( $(ps -o rss= -p $H2) / 1024 )) MB"
"$W/hub" -listen 127.0.0.1:27301 -load 100 2>"$W/load1.log" & pids+=($!); sleep 4
echo "100 machines: $(( $(ps -o rss= -p $H2) / 1024 )) MB ($(tail -1 "$W/load1.log"))"
"$W/hub" -listen 127.0.0.1:27301 -load 400 2>"$W/load2.log" & pids+=($!); sleep 8
echo "500 machines: $(( $(ps -o rss= -p $H2) / 1024 )) MB ($(tail -1 "$W/load2.log"))"
