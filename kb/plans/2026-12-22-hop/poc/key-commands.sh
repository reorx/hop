#!/bin/bash
# The two commands hop will tell an admin to paste into a terminal. "ssh" is a fake that
# runs the remote half in a throwaway home, so nothing here touches ~/.ssh.
#   key-commands.sh                                all combinations, about 2 s
#   key-commands.sh <local shell> <remote shell>   one of them
set -uo pipefail
cd "$(dirname "$0")"
if [ $# = 0 ]; then
  echo "== $(uname -s), $(grep --version | head -1)"
  for l in /bin/bash /bin/zsh; do for r in /bin/sh /bin/dash; do
    [ -x $l ] && [ -x $r ] || continue
    bash "$PWD/${0##*/}" $l $r >"run-cmd-$(basename $l)-$(basename $r).out" 2>&1 &
  done; done
  wait
  cat run-cmd-*.out; exit
fi
LOCAL=$1; REMOTE=$2
W=$PWD/run-cmd-$(basename "$LOCAL")-$(basename "$REMOTE")
rm -rf "${W:?}"; mkdir -p "$W/bin"
A='ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAlice+one/xx hop:alice'
B='ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIBob+two//yy hop:bob.li'
OLD='ssh-rsa AAAAB3owner owner@laptop'
printf '%s\n%s\n' "$A" "$B" >"$W/keys"

cat >"$W/bin/ssh" <<EOF
#!/bin/bash
[ "\$1" = -n ] && { shift; exec </dev/null; }
if [ "\$1" = hop ]; then [ -e "$W/hop-down" ] && { echo "hop is down" >&2; exit 255; }; cat "$W/keys"; exit; fi
h=$W/home/\$1; [ -d "\$h" ] || { echo "\$1 is offline" >&2; exit 255; }
HOME=\$h exec $REMOTE -c "\$2"
EOF
chmod +x "$W/bin/ssh"

cat >"$W/install" <<'EOF'
pub=$(ssh hop keys) && for m in root@plain.hop root@nonl.hop root@has.hop root@nofile.hop root@limited.hop root@own.hop root@off.hop root@gone.hop; do
  echo "$pub" | ssh $m 'while read -r t k n; do grep -qs "^[[:blank:]]*[^#[:blank:]].*$k" ~/.ssh/authorized_keys || printf "\n%s\n" "$t $k $n" >> ~/.ssh/authorized_keys; done' && echo "$m 已装好" || echo "$m 没装上"
done
EOF
cat >"$W/remove" <<'EOF'
for m in root@plain.hop root@nonl.hop root@has.hop root@nofile.hop root@limited.hop root@own.hop root@off.hop root@gone.hop; do
  ssh -n $m 'sed -i.hop "/ hop:bob\.li\$/d" ~/.ssh/authorized_keys && rm ~/.ssh/authorized_keys.hop' && echo "$m 已删除" || echo "$m 没删掉"
done
EOF

home() { mkdir -p "$W/home/root@$1.hop/.ssh"; }
keyfile() { echo "$W/home/root@$1.hop/.ssh/authorized_keys"; }
for h in plain nonl has nofile limited own off; do home $h; done
printf '%s\n' "$OLD" >"$(keyfile plain)"; chmod 600 "$(keyfile plain)"
printf '%s' "$OLD" >"$(keyfile nonl)"
printf '%s\n%s\n' "$OLD" "$A" >"$(keyfile has)"
# An admin has limited where the keys work from, or alice's own key was there before hop,
# or her line has been commented out.
LIMIT='from="203.0.113.5" '; OWN="${A% *} alice@laptop"; OFF="#$A"$'\n'"  # $A"
printf '%s\n' "$LIMIT$A" "$LIMIT$B" >"$(keyfile limited)"
printf '%s\n' "$OWN" >"$(keyfile own)"
printf '%s\n' "$OFF" >"$(keyfile off)"

fail=0
want() { # want <what> <machine> <expected key lines, blank lines ignored>
  local got; got=$(grep -v '^$' "$(keyfile "$2")" 2>/dev/null)
  [ "$got" = "$3" ] || { fail=1; echo "WRONG $1 on $2:"; echo "$got" | sed 's/^/    /'; }
}
paste_in() { PATH=$W/bin:$PATH "$LOCAL" -c "$(cat "$W/$1")" 2>/dev/null | tr '\n' ' '; echo; }

touch "$W/hop-down"; echo "hop down:  [$(paste_in install)]"; want "after a failed fetch" plain "$OLD"; rm "$W/hop-down"
echo "install:   $(paste_in install)"
for i in 1 2; do
  want "install" plain "$OLD"$'\n'"$A"$'\n'"$B"; want "install" nonl "$OLD"$'\n'"$A"$'\n'"$B"
  want "install" has "$OLD"$'\n'"$A"$'\n'"$B"; want "install" nofile "$A"$'\n'"$B"
  want "install" limited "$LIMIT$A"$'\n'"$LIMIT$B"; want "install" own "$OWN"$'\n'"$B"; want "install" off "$OFF"$'\n'"$A"$'\n'"$B"
  [ $i = 1 ] && echo "again:     $(paste_in install)"
done
# somebody whose name differs only where the dot is must survive
echo 'ssh-ed25519 AAAAother hop:bobxli' >>"$(keyfile plain)"
echo "remove:    $(paste_in remove)"
want "remove" plain "$OLD"$'\n'"$A"$'\n'"ssh-ed25519 AAAAother hop:bobxli"
for h in nonl has; do want "remove" $h "$OLD"$'\n'"$A"; done
want "remove" nofile "$A"
want "remove" limited "$LIMIT$A"; want "remove" own "$OWN"; want "remove" off "$OFF"$'\n'"$A"
# GNU stat first: to it, the -f of macOS is another question, which it answers
mode=$(stat -c %a "$(keyfile plain)" 2>/dev/null || stat -f %Lp "$(keyfile plain)")
[ "$mode" = 600 ] || { fail=1; echo "WRONG mode: $mode"; }
[ -z "$(find "$W/home" -name '*.hop' -type f)" ] || { fail=1; echo "WRONG backup left behind"; }
[ $fail = 0 ] && echo "$LOCAL + $REMOTE: all as expected"
