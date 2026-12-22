#!/bin/bash
# Small SSH behaviours that shape the command-line design. Loopback only, about 5 s.
cd "$(dirname "$0")"
W=$PWD/run-probe; rm -rf "${W:?}"; mkdir -p "$W"; chmod 700 "$W"
ssh-keygen -q -t rsa -b 3072 -N '' -f "$W/rsa"
for k in host x1 x2 x3 x4; do ssh-keygen -q -t ed25519 -N '' -f "$W/$k"; done
./hub.bin -listen 127.0.0.1:27700 -hostkey "$W/host" -people "$W/rsa.pub" 2>"$W/hub.log" & P=$!
trap 'kill $P; rm -rf "${W:?}"' EXIT
sleep 0.5
S="ssh -F /dev/null -o BatchMode=yes -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -p 27700"
Q="$S -o LogLevel=ERROR"
echo "## RSA person key"; $Q -i "$W/rsa" me@127.0.0.1 invite a >/dev/null; echo "exit=$?"
echo "## refusal text with non-ASCII"; $S -i "$W/rsa" -W '机器一:22' me@127.0.0.1 </dev/null 2>&1 | grep -v Warning
echo "## refusal text, ASCII"; $S -i "$W/rsa" -W 'vendor-a:22' me@127.0.0.1 </dev/null 2>&1 | grep -v Warning
echo "## upper-case name as the hub sees it"; $S -i "$W/rsa" -W 'Vendor-A.HOP:22' me@127.0.0.1 </dev/null 2>&1 | grep -v Warning
echo "## non-ASCII on stdout"; $Q -i "$W/rsa" me@127.0.0.1 invite 机器二 >/dev/null; $Q -i "$W/rsa" me@127.0.0.1 ls
echo "## quoting is lost on the way"; $Q -i "$W/rsa" me@127.0.0.1 invite "two words" >/dev/null; $Q -i "$W/rsa" me@127.0.0.1 ls | grep two
echo "## no command, with a tty"; $S -tt -i "$W/rsa" me@127.0.0.1 </dev/null 2>&1 | grep -v Warning
echo "## right key offered 5th, server allows 3 tries"
$Q -i "$W/x1" -i "$W/x2" -i "$W/x3" -i "$W/x4" -i "$W/rsa" me@127.0.0.1 ls; echo "exit=$?"
