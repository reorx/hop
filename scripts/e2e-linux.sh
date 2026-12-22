#!/bin/bash
# Runs the end-to-end tests on Linux, in a virtual machine that only exists for that.
#
#   scripts/e2e-linux.sh [template] [test flags]
#   scripts/e2e-linux.sh debian-13 -test.run TestCrash
#
# template is one of Lima's (limactl create --list-templates), debian-12 by default.
# KEEP=1 leaves the machine running to look at it, and prints how to delete it.
set -euo pipefail
cd "$(dirname "$0")/.."

template=debian-12
if [[ $# -gt 0 && $1 != -* ]]; then template=$1; shift; fi
vm=hop-e2e-$template-$$
work=$(mktemp -d)

cleanup() {
  rm -rf "${work:?}"
  if [[ -n ${KEEP:-} ]]; then
    echo "The machine is still there. Log in: limactl shell $vm  Delete it: limactl delete --force $vm"
  else
    limactl delete --force "$vm" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

step() { echo "== $* ($SECONDS s)"; }

step "creating $vm and compiling the tests"
limactl start --tty=false --name="$vm" --vm-type=vz --mount-none --containerd=none \
  --cpus=4 --memory=2 --timeout=5m "template:$template" >"$work/lima.log" 2>&1 &
starting=$!
export GOOS=linux CGO_ENABLED=0
mkdir "$work/e2e"
mise exec -- go build -trimpath -o "$work/e2e/hop" ./cmd/hop
mise exec -- go test -c -trimpath -o "$work/e2e/e2e.test" ./internal/e2e
cp scripts/e2e-linux-guest.sh "$work/e2e/"
wait "$starting" || { cat "$work/lima.log"; exit 1; }

step "preparing the machine"
limactl copy --recursive "$work/e2e" "$vm:/tmp/"
limactl shell --workdir=/ "$vm" sudo bash /tmp/e2e/e2e-linux-guest.sh "$@"
step "done"
