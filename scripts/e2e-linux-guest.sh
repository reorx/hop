#!/bin/bash
# The part of e2e-linux.sh that runs in the virtual machine, as root. The tests
# themselves run as an ordinary user, whose ~/.ssh is watched: they must not touch it.
set -euo pipefail
cd /

{
  if command -v apt-get; then
    apt-get update
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends rsync openssh-server openssh-client inotify-tools procps jq
  else
    dnf install -y epel-release
    dnf install -y rsync openssh-server openssh-clients inotify-tools procps-ng jq
  fi
} </dev/null >/tmp/packages.log 2>&1 || { cat /tmp/packages.log; exit 1; }

useradd --create-home --shell /bin/bash --password '*' tester
home=/home/tester
install -d -m 700 -o tester -g tester $home/.ssh $home/tmp
# An ssh that reads this can connect to nothing.
printf 'Host *\n  ProxyCommand false\n' >$home/.ssh/config
touch $home/.ssh/known_hosts $home/.ssh/authorized_keys $home/.ssh/canary
chown -R tester:tester $home/.ssh

watch=/tmp/watch.log
inotifywait --monitor --recursive --quiet --format '%e %w%f' $home/.ssh >$watch 2>&1 &
watcher=$!
trap 'kill $watcher' EXIT
until grep -q canary $watch; do cat $home/.ssh/canary; sleep 0.1; done

echo "== running the tests on $(. /etc/os-release && echo "$PRETTY_NAME"), $(uname -m), $(ssh -V 2>&1)"
status=0
began=$SECONDS
runuser -u tester -- env -C $home HOME=$home TMPDIR=$home/tmp HOP_E2E_BINARY=/tmp/e2e/hop \
  /tmp/e2e/e2e.test -test.v -test.parallel 16 -test.timeout 60s "$@" </dev/null >/tmp/e2e.log 2>&1 || status=$?
if [[ $status != 0 ]]; then
  cat /tmp/e2e.log
else
  grep -E '^ *(---|[a-z_]+_test.go:|PASS|testing:)' /tmp/e2e.log || true
fi
echo "== the tests took $((SECONDS - began)) s, exit code $status"

if grep -v canary $watch; then
  echo "== ~/.ssh was used, see above"
  status=1
else
  echo "== ~/.ssh was not touched"
fi
exit $status
