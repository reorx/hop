#!/bin/bash
# A prototype: an ordinary user enrolls the machine and logs in to it later. It works
# with the hop of 2026-12-23 as it is, so the invitation has to name that user:
#
#   ssh hop invite vendor-a --user deploy
#   enroll-as-user.sh https://hop.example.com 7F3K-92QD     on the machine, as deploy
#
# It is only here to show what works, and results.out is what it said in throwaway
# virtual machines. It takes nothing back when something fails, does not ask, and
# cannot repair, check or uninstall.
set -uf
export LC_ALL=C
umask 077
PATH=$PATH:/usr/sbin:/usr/bin:/sbin:/bin
site=$1 code=$2
me=$(id -un)
home=$(getent passwd "$me" | cut -d: -f6) # after su, HOME may be somebody else's
dir=$home/.config/hop
unit=$home/.config/systemd/user/hop-dial.service
say() { printf '%s\n' "$@"; }
fail() { printf 'FAIL: %s\n' "$@" >&2; exit 1; }
has() { command -v "$1" >/dev/null 2>&1; }

script=$(curl -fsSL "$site/install.sh") || fail "cannot get the script"
eval "$(grep -E '^hop_(host|port|known_host)=' <<<"$script")"
work=$(mktemp -d)
keys=$home/.ssh/authorized_keys
trial_comment=hop-trial-$$
trap 'rm -rf "$work"' EXIT

# ---- Where is the sshd of this machine, and does it let me in with a key? ----
greets() { [[ $(timeout 5 bash -c 'exec 3<>"/dev/tcp/$1/$2" && IFS= read -r l <&3 && printf %s "$l"' _ "$1" "$2" 2>/dev/null) == SSH-* ]]; }
candidates=()
read -r _ _ address port <<<"${SSH_CONNECTION-}"
if [ -n "${port-}" ]; then candidates+=("127.0.0.1 $port" "$address $port"); say "came through sshd: port $port"; else say "came another way: no SSH_CONNECTION"; fi
candidates+=("127.0.0.1 22")
listening=$(ss -ltnH 2>/dev/null | awk '{ print $4 }' | sed -n 's/^\(0\.0\.0\.0\|\*\|\[::\]\|127\.0\.0\.1\|127\.0\.0\.1%lo\):\([0-9]*\)$/\2/p' | sort -un)
for port in $listening; do candidates+=("127.0.0.1 $port"); done
say "listening ports that anybody sees: $(tr '\n' ' ' <<<"$listening")"

mkdir -p "$home/.ssh"
ssh-keygen -q -t ed25519 -N '' -C "$trial_comment" -f "$work/trial"
[ ! -s "$keys" ] || [ -z "$(tail -c 1 "$keys")" ] || echo >>"$keys"
echo "restrict,command=\"echo hop-trial-ok\" $(cat "$work/trial.pub")" >>"$keys"
target= why= tried=' '
for c in "${candidates[@]}"; do
  [[ $tried != *" ${c// /:} "* ]] || continue
  tried+="${c// /:} "
  read -r host port <<<"$c"
  greets "$host" "$port" || continue
  ssh-keyscan -T 5 -p "$port" "$host" 2>/dev/null | grep -v '^#' >"$work/sshd_known"
  [ -s "$work/sshd_known" ] || continue
  trial=$(ssh -F /dev/null -T -i "$work/trial" -p "$port" -o IdentitiesOnly=yes -o IdentityAgent=none -o BatchMode=yes \
    -o StrictHostKeyChecking=yes -o UserKnownHostsFile="$work/sshd_known" -o GlobalKnownHostsFile=/dev/null -o LogLevel=VERBOSE \
    -o ConnectTimeout=10 "$me@$host" 2>"$work/trial.err" </dev/null)
  if [[ $trial == *hop-trial-ok* ]]; then target=$host:$port; say "trial login at $target: works"; break; fi
  if grep -q 'partial success' "$work/trial.err"; then target=$host:$port; say "trial login at $target: the key is accepted, it asks for more: $(tail -1 "$work/trial.err")"; break; fi
  why="$host:$port: $(tail -1 "$work/trial.err")"
done
grep -v "$trial_comment" "$keys" >"$work/keys"; cat "$work/keys" >"$keys"
[ -n "$target" ] || fail "cannot log in as $me with a public key; $why"

# ---- Who can start the program when the machine starts? ----
[ -n "${XDG_RUNTIME_DIR-}" ] && say "XDG_RUNTIME_DIR was set" || say "XDG_RUNTIME_DIR was not set"
export XDG_RUNTIME_DIR=/run/user/$(id -u)
start=
if [ -d /run/systemd/system ] && has loginctl; then
  if loginctl --no-ask-password enable-linger "$me" 2>"$work/err"; then
    for _ in {1..20}; do systemctl --user show-environment >/dev/null 2>&1 && break; sleep 0.25; done
    if systemctl --user show-environment >/dev/null 2>"$work/err"; then start=service; else say "no user manager: $(cat "$work/err")"; fi
  else
    say "no linger: $(cat "$work/err")"
  fi
else
  say "no systemd here"
fi
if [ -z "$start" ]; then
  if ! has crontab; then
    say "no crontab command"
  elif ! pgrep -x 'cron|crond' >/dev/null; then
    say "cron does not run"
  elif { crontab -l 2>/dev/null; echo "# $trial_comment"; } | crontab - 2>"$work/err"; then
    { crontab -l | grep -v "$trial_comment"; } | crontab -
    start=cron
  else
    say "no crontab: $(head -1 "$work/err")"
  fi
fi
say "started at boot by: ${start:-nobody}"

# ---- Register ----
mkdir -p "$dir"
ssh-keygen -q -t ed25519 -N '' -C hop -f "$dir/id_ed25519" <<<y >/dev/null
say "$hop_known_host" >"$dir/known_hosts"
{
  say "hostname $(uname -n)" "os $(. /etc/os-release && echo "$NAME ${VERSION_ID-}")" "arch $(uname -m)"
  awk '{ print "host-key", $2, $3 }' "$work/sshd_known"
} >"$work/report"
answer=$(ssh -F /dev/null -T -i "$dir/id_ed25519" -p "$hop_port" -o IdentitiesOnly=yes -o IdentityAgent=none -o BatchMode=yes \
  -o StrictHostKeyChecking=yes -o UserKnownHostsFile="$dir/known_hosts" -o GlobalKnownHostsFile=/dev/null \
  -o ConnectTimeout=15 -o LogLevel=ERROR "enroll@$hop_host" "$code" <"$work/report") || fail "hop said no, exit code $?"
user=$(sed -n 's/^user //p' <<<"$answer")
[ "$user" = "$me" ] || fail "the invitation is for $user, not for $me"
sed -n 's/^key //p' <<<"$answer" | while IFS= read -r line; do
  read -r _ blob _ <<<"$line"
  grep -qF "$blob" "$keys" || say "$line" >>"$keys"
done

# ---- The program ----
cat >"$dir/dial" <<END
#!/bin/sh
# Keeps this machine connected to hop. If it runs already, it ends at once.
exec 9>>"$dir/lock"
flock -n 9 || { echo "already running"; exit 0; }
echo \$\$ >"$dir/pid"
trap 'kill \$child 2>/dev/null; exit' TERM INT HUP
while :; do
  /usr/bin/env ssh -N -T -F /dev/null -i $dir/id_ed25519 -p $hop_port -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile=$dir/known_hosts -o GlobalKnownHostsFile=/dev/null -o ExitOnForwardFailure=yes -o ConnectTimeout=15 -o ServerAliveInterval=15 -o ServerAliveCountMax=3 -R 22:$target machine@$hop_host 9>&- &
  child=\$!
  wait \$child
  sleep 10 9>&- &
  child=\$!
  wait \$child
done
END
chmod 700 "$dir/dial"
if [ "$start" = service ]; then
  mkdir -p "${unit%/*}"
  cat >"$unit" <<END
[Unit]
Description=Keeps this machine connected to hop
StartLimitIntervalSec=0

[Service]
ExecStart=$dir/dial
Restart=always
RestartSec=10

[Install]
WantedBy=default.target
END
  systemctl --user daemon-reload && systemctl --user --quiet enable hop-dial.service && systemctl --user restart hop-dial.service || fail "cannot start the user service"
else
  if [ "$start" = cron ]; then
    { crontab -l 2>/dev/null | grep -v '/\.config/hop/dial'; say "@reboot $dir/dial >/dev/null 2>&1" "*/5 * * * * $dir/dial >/dev/null 2>&1"; } | crontab - || fail "cannot write the crontab"
  fi
  setsid "$dir/dial" >/dev/null 2>&1 </dev/null &
fi
say "check: $(sed -n 's/^check //p' <<<"$answer")"
