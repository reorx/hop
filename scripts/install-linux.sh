#!/bin/bash
# Tests the install script on Linux, in virtual machines that only exist for that:
# enrolling, repairing, checking and uninstalling. hop runs on this computer.
#
#   scripts/install-linux.sh                       on all four systems, about 20 minutes
#   scripts/install-linux.sh debian-12             on one, about 10 minutes
#   scripts/install-linux.sh --slow [debian-12]    5 minutes without network, a reboot, a start
#                                                  without network, and a reboot for each way in
#                                                  which an ordinary user's connection comes
#                                                  back; about 6 minutes
#   scripts/install-linux.sh debian-12 -test.run TestVMCheck
#
# Every system has two machines at the same time, unless there are flags: one for root
# with systemd, and one for whoever has to install into their home directory. The
# emulated AlmaLinux 8 is slow, so it has two of the latter.
#
# KEEP=1 leaves the machines running to look at them, and prints how to delete them.
set -euo pipefail
cd "$(dirname "$0")/.."

slow=
systems=()
while [[ $# -gt 0 && $1 != -test.* ]]; do
  if [[ $1 == --slow ]]; then slow=1; else systems+=("$1"); fi
  shift
done
work=$(mktemp -d /tmp/hop-install.XXXXXX) # short, for the path of a socket
names=()

# shellcheck disable=SC2329 # the trap calls it
cleanup() {
  for name in ${names[@]+"${names[@]}"}; do # empty is an error in the bash of macOS
    if [[ -n ${KEEP:-} ]]; then
      echo "Still there: $name. Delete it: limactl delete --force $name"
    else
      limactl delete --force "$name" >/dev/null 2>&1 || true
    fi
  done
  if [[ -n ${KEEP:-} ]]; then echo "Logs and logins: $work"; else rm -rf "${work:?}"; fi
}
trap cleanup EXIT

# run NAME SYSTEM TESTS [FLAG…]
run() {
  local name=$1 system=$2 tests=$3 began=$SECONDS log=$work/$1 login title=${1#hop-install-}
  title=${title%-*}
  shift 3
  mkdir -p "$log"
  if [[ $system == almalinux-8 ]]; then
    scripts/almalinux-8-vm.sh "$name" "$log" >"$log/create.log" 2>&1 || { cat "$log"/*.log; return 1; }
    login="ssh -F $log/ssh.config vm"
  else
    limactl start --tty=false --name="$name" --vm-type=vz --mount-none --containerd=none \
      --cpus=2 --memory=1 --timeout=20m "template:$system" >"$log/create.log" 2>&1 || { cat "$log/create.log"; return 1; }
    login=$(limactl list --format '{{.SSHConfigFile}}' "$name")
    login="ssh -F $login $(awk '$1 == "Host" { print $2 }' "$login")" # not always lima-NAME
  fi
  echo "== $title is ready after $((SECONDS - began)) s"
  began=$SECONDS
  if HOP_E2E_VM=$login HOP_E2E_BINARY=$work/hop "$work/e2e.test" -test.v -test.timeout 30m -test.run "$tests" "$@" >"$log/test.log" 2>&1; then
    grep -E '^(---|PASS)' "$log/test.log" | sed "s/^/$title: /"
    echo "== $title passed in $((SECONDS - began)) s"
  else
    cat "$log/test.log"
    echo "== $title FAILED"
    return 1
  fi
}

mise exec -- go build -o "$work/hop" ./cmd/hop
mise exec -- go test -c -o "$work/e2e.test" ./internal/e2e
pids=()
start() {
  names+=("$1")
  run "$@" &
  pids+=($!)
}
if [[ -n $slow ]]; then
  [[ ${#systems[@]} -gt 0 ]] || systems=(debian-12)
  for test in Outage Reboot BootWithoutNetwork UserRebootService UserRebootCron UserRebootByHand; do
    start "hop-install-$test-$$" "${systems[0]}" "^TestSlowVM$test\$" "$@"
  done
else
  [[ ${#systems[@]} -gt 0 ]] || systems=(debian-12 ubuntu-24.04 almalinux-9 almalinux-8)
  at_home='^TestVM(User|RootWithoutSystemd)'
  for system in "${systems[@]}"; do
    if [[ $# -gt 0 ]]; then
      start "hop-install-$system-$$" "$system" '^TestVM' "$@"
    else
      start "hop-install-$system-$$" "$system" '^TestVM' -test.skip "$at_home"
      if [[ $system == almalinux-8 ]]; then # divided by the first letter
        start "hop-install-$system-home1-$$" "$system" "$at_home" -test.skip '^TestVM(User[M-Z]|Root)'
        start "hop-install-$system-home2-$$" "$system" "$at_home" -test.skip '^TestVMUser[A-L]'
      else
        start "hop-install-$system-home-$$" "$system" "$at_home"
      fi
    fi
  done
fi
status=0
for pid in "${pids[@]}"; do wait "$pid" || status=1; done
exit $status
