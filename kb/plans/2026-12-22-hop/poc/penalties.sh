#!/bin/bash
# Every login through hop reaches a machine's sshd from 127.0.0.1. Since OpenSSH 9.8,
# sshd punishes addresses for failed logins by default. What does that do to the others?
#   penalties.sh                 all parts at the same time, about 30 s
#   penalties.sh <part> <port>   one part, with its own user-level sshd on that port
set -uo pipefail
cd "$(dirname "$0")"

if [ $# = 0 ]; then
  go build -o keyask.bin ./keyask || exit 1
  port=17611
  parts="failures check ask-mixed ask-installed"
  for p in $parts; do port=$((port + 10)); "$0" "$p" $port >"run-$p.out" 2>&1 & done
  wait
  ssh -V 2>&1
  for p in $parts; do echo; cat "run-$p.out"; done
  exit
fi

PART=$1; PORT=$2
W=$PWD/run-$PART
ME=$(id -un)
SSHD_PID=
trap '[ -n "$SSHD_PID" ] && kill "$SSHD_PID" 2>/dev/null' EXIT
rm -rf "${W:?}"; mkdir -p "$W"; chmod 700 "$W"
for k in sshd good good2 bad bad2; do ssh-keygen -q -t ed25519 -N '' -C "$k" -f "$W/$k"; done
cat "$W/good.pub" "$W/good2.pub" >"$W/authorized"
cat >"$W/sshd.conf" <<EOF
Port $PORT
ListenAddress 127.0.0.1
HostKey $W/sshd
PidFile $W/sshd.pid
AuthorizedKeysFile $W/authorized
StrictModes no
UsePAM no
PasswordAuthentication no
KbdInteractiveAuthentication no
EOF
/usr/sbin/sshd -D -e -f "$W/sshd.conf" 2>"$W/sshd.log" & SSHD_PID=$!
sleep 0.5

t0=$(date +%s)
now() { printf '%2ss ' "$(($(date +%s) - t0))"; }
login() { # what a person with this key sees
  ssh -F /dev/null -i "$W/$1" -p "$PORT" -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=5 \
    -o UserKnownHostsFile="$W/known_hosts" -o StrictHostKeyChecking=accept-new \
    "$ME@127.0.0.1" echo logged in 2>&1 | grep -v 'Permanently added' | sed "s/$ME@/me@/" | tr '\n' ' '
}
check() { ./keyask.bin hostkey 127.0.0.1:"$PORT"; }
ask() { ./keyask.bin ask 127.0.0.1:"$PORT" "$ME" "$@"; }

echo "## $PART"
case $PART in
failures)
  /usr/sbin/sshd -T -f "$W/sshd.conf" | grep -E '^persourcepenal'
  for i in 1 2 3 4 5; do echo "$(now)wrong key, try $i: $(login bad)"; done
  echo "$(now)somebody else, right key: $(login good)"
  echo "$(now)hop's check: $(check)"
  for i in $(seq 1 20); do
    r=$(login good); case $r in *"logged in"*) echo "$(now)right key works again: $r"; break ;; esac
    sleep 2
  done
  ;;
check)
  for i in $(seq 1 40); do r=$(check); case $r in "no host key"*) break ;; esac; done
  echo "hop's check, over and over: number $i is refused: $r"
  ;;
ask-mixed)
  ask "$W/good.pub" "$W/bad.pub" "$W/good2.pub" "$W/bad2.pub"
  echo "somebody else, right key, after asking once about four keys: $(login good)"
  echo "and after asking a second time:"; ask "$W/good.pub" "$W/bad.pub" "$W/good2.pub" "$W/bad2.pub" >/dev/null
  echo "  $(login good)"
  ;;
ask-installed)
  for i in $(seq 1 40); do r=$(ask "$W/good.pub"); case $r in *"Not allowed"*) break ;; esac; done
  echo "asking about one installed key, over and over: number $i is refused: $r"
  ;;
esac
echo "sshd log:"
sed -E "s/port [0-9]+/port N/g; s/\]:[0-9]+/]:N/g; s/$ME/me/g" "$W/sshd.log" | grep -E 'penalty|penalties' | sort | uniq -c | sort -rn | head -4
