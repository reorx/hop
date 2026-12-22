#!/bin/bash
# AlmaLinux 8 on a Mac with Apple's own processor. Its arm64 kernel uses pages of
# 64 KB, which these processors do not have, so Lima cannot boot it. This makes an
# ordinary virtual machine and runs AlmaLinux 8 inside, in an emulator.
#
#   scripts/almalinux-8-vm.sh NAME DIRECTORY
#
# writes DIRECTORY/ssh.config, with which "ssh -F DIRECTORY/ssh.config vm" gets in as
# a user who may use sudo. It takes about 4 minutes. limactl delete --force NAME
# removes everything.
set -euo pipefail

name=$1
work=$2
image=https://repo.almalinux.org/almalinux/8/cloud/aarch64/images/AlmaLinux-8-GenericCloud-latest.aarch64.qcow2
mkdir -p "$work"
key=$work/key
[[ -f $key ]] || ssh-keygen -q -t ed25519 -N '' -C hop-e2e -f "$key"

limactl start --tty=false --name="$name" --vm-type=vz --mount-none --containerd=none \
  --cpus=4 --memory=3 --timeout=20m template:debian-12 >"$work/lima.log" 2>&1
outer=$(limactl list --format '{{.SSHConfigFile}}' "$name")

# Lima may have the image already.
for cached in "$HOME"/Library/Caches/lima/download/by-url-sha256/*/; do
  if [[ $(cat "$cached/url") == *AlmaLinux-8-GenericCloud*aarch64.qcow2 ]]; then
    scp -q -F "$outer" "$cached/data" "lima-$name:/tmp/image.qcow2"
  fi
done

cat >"$work/user-data" <<EOF
#cloud-config
users:
  - name: tester
    sudo: ALL=(ALL) NOPASSWD:ALL
    ssh_authorized_keys: ["$(cat "$key.pub")"]
runcmd:
  - echo 192.168.5.2 host.lima.internal >>/etc/hosts
EOF
printf 'instance-id: hop-e2e\nlocal-hostname: almalinux-8\n' >"$work/meta-data"
scp -q -F "$outer" "$work/user-data" "$work/meta-data" "lima-$name:/tmp/"

ssh -F "$outer" "lima-$name" "IMAGE='$image' bash -s" <<'EOF'
set -euo pipefail
cd /tmp
sudo DEBIAN_FRONTEND=noninteractive bash -c 'apt-get update && apt-get install -y --no-install-recommends \
  qemu-system-arm qemu-utils qemu-efi-aarch64 ipxe-qemu genisoimage curl ca-certificates' </dev/null >packages.log 2>&1 || { cat packages.log; exit 1; }
[[ -f image.qcow2 ]] || curl -fsSLo image.qcow2 "$IMAGE"
genisoimage -quiet -output seed.iso -volid cidata -joliet -rock user-data meta-data
cp /usr/share/AAVMF/AAVMF_VARS.fd vars.fd
sudo systemd-run --quiet --unit=almalinux-8 --working-directory=/tmp \
  qemu-system-aarch64 -M virt -cpu cortex-a72 -accel tcg,thread=multi -smp 4 -m 1536 -display none -serial file:serial.log \
  -drive if=pflash,format=raw,readonly=on,file=/usr/share/AAVMF/AAVMF_CODE.fd -drive if=pflash,format=raw,file=vars.fd \
  -drive if=virtio,file=image.qcow2 -drive if=virtio,format=raw,readonly=on,file=seed.iso \
  -netdev user,id=net,hostfwd=tcp:127.0.0.1:2200-:22 -device virtio-net-pci,netdev=net
EOF

cat >"$work/ssh.config" <<EOF
Host vm
  HostName 127.0.0.1
  Port 2200
  User tester
  IdentityFile $key
  IdentitiesOnly yes
  StrictHostKeyChecking no
  UserKnownHostsFile /dev/null
  LogLevel ERROR
  ControlMaster auto
  ControlPath $work/control
  ControlPersist yes
  ProxyCommand ssh -F $outer -W %h:%p lima-$name
EOF
for _ in {1..90}; do
  if ssh -F "$work/ssh.config" -o ConnectTimeout=20 vm 'sudo cloud-init status --wait' >/dev/null 2>&1; then
    ssh -F "$work/ssh.config" vm 'grep PRETTY_NAME /etc/os-release; uname -r'
    exit 0
  fi
  sleep 5
done
echo "AlmaLinux 8 does not answer. Its console:" >&2
ssh -F "$outer" "lima-$name" 'tail -n 30 /tmp/serial.log' >&2
exit 1
