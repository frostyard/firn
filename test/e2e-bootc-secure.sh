#!/usr/bin/env bash
# E2E: recipe-driven bootc install under UEFI Secure Boot (ADR-0014).
#
# Also exercises disk release/refusal on marked scratch disks in the guest.
# Proves firn's secure-install schema-1: firn stages the ESP chain (shim ->
# MOK-signed systemd-boot -> MokManager) and enrolls the MOK via mokutil, and
# the result boots under ENFORCED Secure Boot.
#
# WHY NESTED: firn's mok-stage runs `mokutil --import`, which writes the MOK
# request into the RUNNING machine's firmware NVRAM. Run on the host that would
# be the snow-ab dev box's firmware — a stray MokManager prompt on its next
# boot. Inside a throwaway VM the mokutil write lands in the guest's OVMF
# varstore, which is discarded. (bootc disks may be loop-mounted on the host
# for the ESP assertion — ADR-0009 exempts them.)
#
# THE MOK DANCE: on a real machine shim launches MokManager on first boot to
# enroll the pending request firn staged; a human types the one-time password.
# That is not automatable unattended, so — exactly as dakota's secure harness
# does — we prove the boot host-side: boot the installed disk with a FRESH
# MS-keys varstore into which virt-fw-vars has enrolled the snosi MOK (MokList),
# with no pending MokNew, so shim trusts the MOK-signed second stage and boots
# with no prompt. The install proves firn staged the chain + ran mokutil; the
# secure boot proves that chain is what firmware accepts.
#
# Requirements: root; qemu-system-x86_64 (KVM); secboot OVMF code and an
# MS-keys varstore; virt-fw-vars; genisoimage; curl; ssh; the snosi MOK
# certificate. Network. ~30 GiB scratch.
#
# Usage: sudo test/e2e-bootc-secure.sh
#   FIRN_E2E_IMAGE    secureboot-capable bootc image (default ghcr.io/frostyard/floe:latest)
#   FIRN_E2E_MOK_CERT snosi MOK cert (default: snosi checkout shared/native-ab/keys/mok-2026.crt)
#   FIRN_E2E_DIR      scratch dir     FIRN_E2E_TIMEOUT seconds (default 900)
set -euo pipefail

[[ $EUID -eq 0 ]] || { echo "e2e: must run as root (qemu KVM + disk images)" >&2; exit 1; }

here=$(cd "$(dirname "$0")/.." && pwd)
image=${FIRN_E2E_IMAGE:-ghcr.io/frostyard/floe:latest}
work=${FIRN_E2E_DIR:-$(mktemp -d /var/tmp/firn-e2e-bootc-secure.XXXXXX)}
timeout=${FIRN_E2E_TIMEOUT:-900}
cache=${FIRN_E2E_CACHE:-/var/tmp/firn-e2e-cache}
hostname=frn-sb-e2e
base_url=https://cloud.debian.org/images/cloud/trixie/latest
base_img=debian-13-genericcloud-amd64.qcow2

# The snosi MOK: the cert firn's mok-stage enrolls and that signs the second
# stage. Same key the native-ab path uses; the image ships it at
# /usr/lib/snosi/mok.crt. We enroll it host-side into the boot varstore.
mok_cert=${FIRN_E2E_MOK_CERT:-}
if [[ -z $mok_cert ]]; then
  for c in "$here/../snosi/shared/native-ab/keys/mok-2026.crt" \
           /home/bjk/projects/frostyard/snosi/shared/native-ab/keys/mok-2026.crt; do
    [[ -f $c ]] && mok_cert=$c && break
  done
fi
[[ -n $mok_cert && -f $mok_cert ]] || { echo "e2e: snosi MOK cert not found; set FIRN_E2E_MOK_CERT" >&2; exit 1; }

# Both guests use secboot OVMF + a Microsoft-keys varstore: the install guest
# so firn's mokutil sees the SecureBoot EFI variable it requires, the verify
# guest so Secure Boot is genuinely ENFORCED on firn's staged chain. secboot
# OVMF requires a q35 machine (set on the QEMU lines below).
sb_code=/usr/share/OVMF/OVMF_CODE_4M.secboot.fd
sb_vars=/usr/share/OVMF/OVMF_VARS_4M.ms.fd
for f in "$sb_code" "$sb_vars"; do
  [[ -f $f ]] || { echo "e2e: secboot firmware missing: $f (need OVMF_CODE_4M.secboot.fd + OVMF_VARS_4M.ms.fd)" >&2; exit 1; }
done
# virt-fw-vars is often a pip --user install in the invoking user's
# ~/.local/bin, which sudo's secure_path strips. Resolve it via SUDO_USER.
virtfw=${FIRN_E2E_VIRT_FW_VARS:-$(command -v virt-fw-vars 2>/dev/null || true)}
[[ -z $virtfw && -n ${SUDO_USER:-} ]] && virtfw="$(eval echo "~$SUDO_USER")/.local/bin/virt-fw-vars"
[[ -n $virtfw && -x $virtfw ]] || { echo "e2e: virt-fw-vars required (set FIRN_E2E_VIRT_FW_VARS)" >&2; exit 1; }
# Its `virt` module tree lives in the invoking user's site-packages, which
# root's Python does not search — point PYTHONPATH at the dir that has it.
vpp=""
if [[ -n ${SUDO_USER:-} ]]; then
  for d in "$(eval echo "~$SUDO_USER")"/.local/lib/python*/site-packages; do
    [[ -d $d/virt ]] && vpp="$d" && break
  done
fi
vfw() { PYTHONPATH="${vpp:+$vpp:}${PYTHONPATH:-}" "$virtfw" "$@"; }

qemu_pid=""
cleanup() { [[ -n $qemu_pid ]] && kill "$qemu_pid" 2>/dev/null || true; }
trap cleanup EXIT
mkdir -p "$cache" "$work"

echo "e2e: providing a static firn for the guest"
if command -v go >/dev/null 2>&1; then
  (cd "$here" && CGO_ENABLED=0 go build -o "$work/firn" ./cmd/firn-cli)
elif [[ -x $here/build/firn || -x $here/firn ]]; then
  cp "$(ls "$here/build/firn" "$here/firn" 2>/dev/null | head -1)" "$work/firn"
else
  echo "e2e: go not on PATH and no prebuilt ./firn — run 'make build' first" >&2; exit 1
fi

if [[ ! -f $cache/$base_img ]]; then
  echo "e2e: fetching Debian cloud image (once)"
  curl -fSL --retry 3 -o "$cache/$base_img.tmp" "$base_url/$base_img"
  mv "$cache/$base_img.tmp" "$cache/$base_img"
fi

echo "e2e: preparing installer-env overlay + blank target disk"
qemu-img create -f qcow2 -F qcow2 -b "$cache/$base_img" "$work/installer.qcow2" 30G >/dev/null
truncate -s 30G "$work/target.raw"
truncate -s 1G "$work/peer.raw"
ssh-keygen -t ed25519 -N "" -f "$work/id_e2e" -C firn-e2e >/dev/null

# Uses a version-2 bootc recipe: v1 is deprecated, and rejected from
# 2026-12-30, so the harness must not depend on the compatibility window.
cat >"$work/recipe.toml" <<EOF
version = 2

[image]
family = "bootc"
ref = "$image"

[target]
disk = "/dev/vdb"
filesystem = "btrfs"
btrfs_subvolumes = true

[security]
encryption = "none"
mok = "enroll"
mok_password_file = "/run/firn-mok.pass"

[system]
hostname = "$hostname"
root_ssh_authorized_key_file = "/root/id_e2e.pub"

[system.user]
name = "e2e"
password_hash = "\$6\$firn.e2e\$XjSAJP9d3TXbJ4wIcZarBOUpAo6yLh4uYUniEcpKPGqAe7EfWbrKZOfjfHiZ0KOhSjrqAGdRhrGxU0aTsTfW/1"
groups = ["wheel"]
ssh_authorized_key_file = "/root/id_e2e.pub"
EOF

cat >"$work/meta-data" <<EOF
instance-id: firn-sb-e2e
local-hostname: firn-installer
EOF
cat >"$work/user-data" <<EOF
#cloud-config
ssh_authorized_keys:
  - $(cat "$work/id_e2e.pub")
EOF
genisoimage -quiet -output "$work/seed.iso" -volid cidata -joliet -rock \
  "$work/user-data" "$work/meta-data"

# --- Install phase: drive firn over SSH inside a throwaway VM. ---
inst_port=2224
sshopts=(-i "$work/id_e2e" -o StrictHostKeyChecking=no
  -o UserKnownHostsFile=/dev/null -o ConnectTimeout=5 -o BatchMode=yes)
gssh() { ssh "${sshopts[@]}" -p "$inst_port" debian@127.0.0.1 "$@"; }
gscp() { scp "${sshopts[@]}" -P "$inst_port" "$@"; }

# The install guest boots under the secboot firmware + MS-keys varstore so
# firn's mok-stage `mokutil` sees the SecureBoot EFI variable it requires (it
# refuses with "system doesn't support Secure Boot" under plain OVMF). The
# Debian genericcloud shim is Microsoft-3rd-party-signed and the MS varstore
# carries that CA, so the installer guest boots. secboot OVMF needs a q35
# machine — on the default `pc` machine it never boots (empty console).
cp "$sb_vars" "$work/vars.fd"
echo "e2e: booting installer VM under Secure Boot (firn installs $image to /dev/vdb)"
qemu-system-x86_64 \
  -m 6144 -smp 4 -machine q35,accel=kvm -cpu host \
  -drive if=pflash,format=raw,readonly=on,file="$sb_code" \
  -drive if=pflash,format=raw,file="$work/vars.fd" \
  -drive file="$work/installer.qcow2",format=qcow2,if=none,id=installer \
  -device virtio-blk-pci,drive=installer,bootindex=1 \
  -drive file="$work/target.raw",format=raw,if=none,id=target \
  -device virtio-blk-pci,drive=target,serial=FIRN_E2E_TARGET \
  -drive file="$work/peer.raw",format=raw,if=none,id=peer \
  -device virtio-blk-pci,drive=peer,serial=FIRN_E2E_PEER \
  -drive file="$work/seed.iso",format=raw,if=none,id=seed,readonly=on \
  -device virtio-blk-pci,drive=seed \
  -nic "user,model=virtio-net-pci,hostfwd=tcp:127.0.0.1:$inst_port-:22" \
  -display none -serial file:"$work/installer-console.log" &
qemu_pid=$!

echo "e2e: waiting for installer VM SSH"
deadline=$((SECONDS + timeout)); up=0
while ((SECONDS < deadline)); do
  gssh true 2>/dev/null && { up=1; break; }
  kill -0 "$qemu_pid" 2>/dev/null || { echo "e2e: installer VM exited early" >&2; break; }
  sleep 5
done
((up)) || { echo "e2e: FAIL — installer VM never reachable (console: $work/installer-console.log)" >&2; exit 1; }

echo "e2e: staging firn + recipe into the installer VM"
gscp "$work/firn" "$work/recipe.toml" "$work/id_e2e.pub" debian@127.0.0.1:/tmp/ >/dev/null

# Tools firn's bootc + secure-boot preflight demands. The one-time MokManager
# password is created in the guest (0600) so it never crosses scp.
echo "e2e: installing tool deps in the guest"
gssh "sudo DEBIAN_FRONTEND=noninteractive sh -c 'apt-get update -q && apt-get install -y -q \
  podman skopeo sbsigntool mokutil openssl btrfs-progs dosfstools e2fsprogs cryptsetup-bin parted fdisk kmod lvm2 mdadm'" >/dev/null 2>&1 \
  || { echo "e2e: FAIL — could not install guest tool deps" >&2; exit 1; }
gssh "sudo cp /tmp/id_e2e.pub /root/id_e2e.pub && \
  sudo sh -c 'LC_ALL=C tr -dc A-Za-z0-9 </dev/urandom | head -c 16 > /run/firn-mok.pass; chmod 600 /run/firn-mok.pass'" \
  || { echo "e2e: FAIL — could not seed MOK password in the guest" >&2; exit 1; }

# Test the kernel-level guards against the same virtio target, not the
# host disk or a simulated lsblk tree. This is a disposable VM disk.
echo "e2e: checking in-use disk refusals inside the VM"
if ! gssh 'sudo bash -s' >"$work/disk-safety.log" 2>&1 <<'GUEST_DISK_SAFETY'
set -euo pipefail
disk=/dev/vdb
part=${disk}2
peer=/dev/vdc
if [[ $(lsblk -dn -o SERIAL "$disk") != FIRN_E2E_TARGET ||
      $(lsblk -dn -o SERIAL "$peer") != FIRN_E2E_PEER ]]; then
  echo "e2e: refusing to write disks without the expected scratch serials" >&2
  exit 1
fi
modprobe loop
# Do not let Debian's default md udev rules reassemble our fixtures after
# the test explicitly stops an array. Still allow manual --assemble below.
printf '\nAUTO -all\n' >> /etc/mdadm/mdadm.conf
reset_target() {
  sfdisk --wipe=always --wipe-partitions=always "$disk" <<'PARTITIONS'
label: gpt
size=1GiB, type=uefi
size=128MiB, type=linux
PARTITIONS
  udevadm settle
}
reset_target
mkfs.ext4 -q "$part"
flags=(--uefi on --secure-boot on --tpm off --json-progress)
firn() { /tmp/firn install "${flags[@]}" "$@" /tmp/recipe.toml; }

expect_refusal() {
  local case_name=$1 step=$2 reason=$3 table digest log
  shift 3
  table=$(sfdisk --dump "$disk")
  digest=$(sha256sum <"$part")
  log=$(mktemp)
  if firn --confirm "$disk" "$@" >"$log" 2>&1; then
    cat "$log"
    echo "e2e: $case_name was not refused" >&2
    exit 1
  fi
  if ! grep -F "\"event\":\"error\",\"step\":\"$step\"" "$log" | grep -F -- "$reason" >/dev/null; then
    cat "$log"
    echo "e2e: $case_name did not fail at $step with $reason" >&2
    exit 1
  fi
  if [[ $(sfdisk --dump "$disk") != "$table" || $(sha256sum <"$part") != "$digest" ]]; then
    echo "e2e: $case_name changed the partition table or the existing filesystem" >&2
    exit 1
  fi
  rm -f "$log"
  echo "e2e: ok $case_name refused without changing the disk"
}

# The loop becomes a separate lsblk tree; its mountpoint isn't visible
# under /dev/vdb. Test both the partition and the whole-disk backing file.
check_loop_mount() (
  backing=$1
  mnt=$(mktemp -d)
  wrapped=
  # Called by the EXIT trap below.
  # shellcheck disable=SC2329
  cleanup_loop() {
    if mountpoint -q "$mnt"; then umount "$mnt"; fi
    if [[ -n $wrapped ]]; then losetup -d "$wrapped"; fi
    rmdir "$mnt"
  }
  trap cleanup_loop EXIT
  if [[ $backing == "$disk" ]]; then
    wrapped=$(losetup --find --show --partscan "$backing")
    udevadm settle
    mount -o ro "${wrapped}p2" "$mnt"
  else
    wrapped=$(losetup --find --show "$backing")
    mount -o ro "$wrapped" "$mnt"
  fi
  expect_refusal "loop mount backed by $backing" preflight-disk "$backing is in use as the backing device for $wrapped"
  expect_refusal "loop mount with release enabled" preflight-disk "manually unmounted and detached" --release-disk
)
check_loop_mount "$part"
check_loop_mount "$disk"
udevadm settle

# Hold an ordinary fd across the real install attempt. O_EXCL alone
# doesn't detect these openers, but the pre-write kernel reread must.
( exec 9<"$part"; expect_refusal 'partition reader' partition 'before partitioning: device or resource busy' )
( exec 9<>"$part"; expect_refusal 'partition read-write opener' partition 'before partitioning: device or resource busy' )
( exec 9<>"$part"; expect_refusal 'partition opener with release enabled' partition 'before partitioning: device or resource busy' --release-disk )

# Each successful release reaches a real sfdisk write, then stops before
# mkfs/bootc so the matrix does not install or pull an image for every row.
# The final install below uses the unmodified PATH and faces the real tools.
shim=$(mktemp -d)
cat >"$shim/mkfs.fat" <<'STOP_AFTER_PARTITION'
#!/bin/sh
echo 'e2e release proved: reached format after partition' >&2
exit 77
STOP_AFTER_PARTITION
chmod +x "$shim/mkfs.fat"
expect_release() {
  local label=$1 before log
  before=$(sfdisk --dump "$disk")
  log=$(mktemp)
  if PATH="$shim:$PATH" firn --confirm "$disk" --release-disk >"$log" 2>&1 ||
     ! grep -F '"event":"error","step":"format-boot"' "$log" | grep -F 'e2e release proved' >/dev/null ||
     [[ $(sfdisk --dump "$disk") == "$before" ]]; then
    cat "$log"
    echo "e2e: $label failed to release and partition" >&2
    exit 1
  fi
  echo "e2e: ok $label released; real partition write reached"
  rm -f "$log"
}

mnt=$(mktemp -d)
mount -o ro "$part" "$mnt"
expect_refusal 'mounted filesystem without opt-in' preflight-disk 'has a filesystem mounted at'
before=$(sha256sum <"$disk")
if firn --release-disk --confirm /dev/not-the-target; then
  echo 'e2e: unconfirmed release was allowed' >&2; exit 1
fi
firn --release-disk --dry-run | grep -F 'will unmount' >/dev/null
mountpoint -q "$mnt"
[[ $(sha256sum <"$disk") == "$before" ]]
expect_release 'mounted filesystem'
! mountpoint -q "$mnt" || exit 1

# Two mounts of the same filesystem: the deeper bind unmounts, but the
# original stays busy because this shell holds its cwd. No lazy unmount,
# process killing, partitioning or format is permitted after the failure.
reset_target
mkfs.ext4 -q "$part"
mount -o ro "$part" "$mnt"
bind=$(mktemp -d)/subdir
mkdir "$bind"
mount --bind "$mnt" "$bind"
(cd "$mnt"; expect_refusal 'partial release (busy cwd)' release-disk 'could not unmount' --release-disk)
! mountpoint -q "$bind" || exit 1
mountpoint -q "$mnt"
umount "$mnt"
rmdir "$mnt" "$bind" "${bind%/*}"

reset_target
mkswap "$part"
swapon "$part"
expect_refusal 'swap without opt-in' preflight-disk 'used as swap'
expect_release 'active swap'
! grep -F "$part " /proc/swaps || exit 1

reset_target
printf 'throwaway-e2e-key' | cryptsetup luksFormat --batch-mode --key-file=- "$part"
firn --dry-run >/dev/null # closed, ordinary LUKS does not require release
printf 'throwaway-e2e-key' | cryptsetup open --key-file=- "$part" firn-old
udevadm settle
expect_refusal 'open LUKS without opt-in' preflight-disk 'in use'
expect_release 'open unmounted LUKS'
[[ ! -e /dev/mapper/firn-old ]]

reset_target
mkfs.ext4 -q -L SNOSI_INSTALLER_TEST "$part"
udevadm settle
expect_refusal 'installer-medium label' preflight-disk 'installer medium' --release-disk
# The standard Debian guest lacks OpenZFS. Run this row on a ZFS-capable
# guest in qualification; never import an unrelated pool to exercise it.
if command -v zpool >/dev/null && [[ -c /dev/zfs ]]; then
  reset_target
  zpool create -f -m none firn_e2e_old "$part"
  zpool export firn_e2e_old
  udevadm settle
  expect_refusal 'ZFS member' preflight-disk 'Export the pool' --release-disk
  zpool labelclear -f "$part"
else
  echo 'e2e: ZFS member row requires a separate ZFS-capable guest'
fi
# Dry-run only: never attempt a real install to the guest's system disk.
sed 's@disk = "/dev/vdb"@disk = "/dev/vda"@' /tmp/recipe.toml > /tmp/root-disk.toml
if /tmp/firn install "${flags[@]}" --release-disk --dry-run /tmp/root-disk.toml >/tmp/root-disk.log ||
   ! grep -F 'disk this system is running from' /tmp/root-disk.log; then
  echo 'e2e: running system disk was not refused' >&2; exit 1
fi

reset_target
wipefs -a "$part"
pvcreate -ff -y "$part" "$peer"
vgcreate firn_old "$part" "$peer"
udevadm settle
expect_refusal 'idle LVM member without opt-in' preflight-disk 'LVM physical volume'
firn --dry-run --release-disk | grep -F 'Other disks affected: /dev/vdc' >/dev/null
# The only LV is on the OTHER PV; firn must still discover the shared VG.
lvcreate -L 32M -n old firn_old "$peer"
mkfs.ext4 -q /dev/firn_old/old
mnt=$(mktemp -d)
mount -o ro /dev/firn_old/old "$mnt"
udevadm settle
peer_digest=$(sha256sum <"$peer")
expect_release 'active LVM with LV on peer disk'
! mountpoint -q "$mnt" || exit 1
[[ ! -e /dev/firn_old/old && $(sha256sum <"$peer") == "$peer_digest" ]]
rmdir "$mnt"
wipefs -a "$peer"

reset_target
wipefs -a "$part"
# The two devices are marked VM scratch media. No resync or data writes
# to the peer during release: create clean, then reassemble read-only.
mdadm --create /dev/md/firn-old --run --size=98304 --metadata=1.2 --level=1 --raid-devices=2 --assume-clean "$part" "$peer"
mdadm --stop /dev/md/firn-old
udevadm settle
expect_refusal 'idle RAID member without opt-in' preflight-disk 'Linux RAID member signature'
firn --dry-run --release-disk | grep -F 'Other disks affected: /dev/vdc' >/dev/null
mdadm --assemble --run --readonly /dev/md/firn-old "$part" "$peer"
udevadm settle
peer_digest=$(sha256sum <"$peer")
expect_release 'active RAID on two disks'
[[ ! -e /dev/md/firn-old && $(sha256sum <"$peer") == "$peer_digest" ]]

GUEST_DISK_SAFETY
then
  cat "$work/disk-safety.log" >&2
  exit 1
fi
cat "$work/disk-safety.log"

echo "e2e: installing $image under Secure Boot inside the VM"
set +e
gssh "sudo /tmp/firn install --uefi on --secure-boot on --tpm off \
  --confirm /dev/vdb --json-progress /tmp/recipe.toml" \
  >"$work/progress.ndjson" 2>"$work/firn.err"
inst_rc=$?
set -e
if ((inst_rc != 0)); then
  echo "e2e: FAIL — firn install exited $inst_rc inside the guest" >&2
  echo "---- firn.err ----"; tail -25 "$work/firn.err" >&2
  exit 1
fi
grep -q '"event":"done","ok":true' "$work/progress.ndjson" \
  || { echo "e2e: FAIL — no done event in progress stream" >&2; exit 1; }
# Prove firn actually ran the secure-boot steps, not just a plain install
# (step_start events carry the step name; done:ok above means none errored).
grep -q '"event":"step_start"[^}]*"name":"esp-stage"' "$work/progress.ndjson" \
  || { echo "e2e: FAIL — esp-stage step never ran (secure boot not staged)" >&2; exit 1; }
grep -q '"event":"step_start"[^}]*"name":"mok-stage"' "$work/progress.ndjson" \
  || { echo "e2e: FAIL — mok-stage step never ran (MOK not enrolled)" >&2; exit 1; }
echo "e2e: install OK — esp-stage + mok-stage ran; $image on target.raw"

gssh sudo poweroff 2>/dev/null || true
wait "$qemu_pid" 2>/dev/null || true; qemu_pid=""

# --- ESP assertion: loop-mount the target ESP (bootc, host-safe) and confirm
#     firn staged the three-component chain. ---
echo "e2e: asserting the Secure Boot ESP chain on target.raw"
loop=$(losetup --show -Pf "$work/target.raw")
espmnt="$work/espmnt"; mkdir -p "$espmnt"
esp_ok=1
if mount "${loop}p1" "$espmnt" 2>/dev/null; then
  for c in BOOTX64.EFI grubx64.efi mmx64.efi; do
    if [[ -s $espmnt/EFI/BOOT/$c ]]; then echo "e2e: ok   ESP $c staged"; else echo "e2e: FAIL ESP $c missing" >&2; esp_ok=0; fi
  done
  umount "$espmnt"
else
  echo "e2e: FAIL — could not mount target ESP (${loop}p1)" >&2; esp_ok=0
fi
losetup -d "$loop" || true
((esp_ok)) || { echo "e2e: FAIL — ESP chain incomplete ($work)" >&2; exit 1; }

# --- Verify boot: enforced Secure Boot, snosi MOK enrolled host-side. ---
echo "e2e: enrolling snosi MOK into a fresh MS-keys varstore"
cp "$sb_vars" "$work/vars-secure.fd"
guid=$(cat /proc/sys/kernel/random/uuid 2>/dev/null || echo 62688093-79f4-4f5c-8e2b-1a2b3c4d5e6f)
vfw --inplace "$work/vars-secure.fd" --add-mok "$guid" "$mok_cert" \
  || { echo "e2e: FAIL — virt-fw-vars could not enroll the MOK" >&2; exit 1; }
vfw -i "$work/vars-secure.fd" -p 2>&1 | grep -q MokList \
  || { echo "e2e: FAIL — varstore has no MokList after enrollment" >&2; exit 1; }

echo "e2e: booting the INSTALLED disk under ENFORCED Secure Boot (SSH on 2226, up to ${timeout}s)"
sbport=2226
qemu-system-x86_64 \
  -m 4096 -smp 2 -machine q35,accel=kvm -cpu host \
  -drive if=pflash,format=raw,readonly=on,file="$sb_code" \
  -drive if=pflash,format=raw,file="$work/vars-secure.fd" \
  -drive file="$work/target.raw",format=raw,if=virtio \
  -nic "user,model=virtio-net-pci,hostfwd=tcp:127.0.0.1:$sbport-:22" \
  -display none -serial file:"$work/installed-console.log" &
qemu_pid=$!

sshopts=(-i "$work/id_e2e" -p "$sbport" -o StrictHostKeyChecking=no
  -o UserKnownHostsFile=/dev/null -o ConnectTimeout=5 -o BatchMode=yes)
deadline=$((SECONDS + timeout)); up=0
while ((SECONDS < deadline)); do
  ssh "${sshopts[@]}" root@127.0.0.1 true 2>/dev/null && { up=1; break; }
  kill -0 "$qemu_pid" 2>/dev/null || { echo "e2e: installed VM exited early" >&2; break; }
  sleep 5
done
if ((!up)); then
  echo "e2e: FAIL — installed disk never booted under Secure Boot (console: $work/installed-console.log)" >&2
  echo "     A Secure Boot rejection shows as 'Access Denied' in the console log." >&2
  exit 1
fi

fail=0
check() { if [[ $3 == *"$2"* ]]; then echo "e2e: ok   $1 = $3"; else echo "e2e: FAIL $1 = $3 (want $2)" >&2; fail=1; fi; }
check hostname "$hostname" "$(ssh "${sshopts[@]}" root@127.0.0.1 hostname)"
check secureboot enabled "$(ssh "${sshopts[@]}" root@127.0.0.1 'mokutil --sb-state 2>/dev/null || bootctl status 2>/dev/null | grep -i secure')"
check user "uid=1000(e2e)" "$(ssh "${sshopts[@]}" root@127.0.0.1 id e2e)"

ssh "${sshopts[@]}" root@127.0.0.1 poweroff 2>/dev/null || true
wait "$qemu_pid" 2>/dev/null || true; qemu_pid=""

((fail == 0)) || { echo "e2e: FAIL (details above; $work)" >&2; exit 1; }
echo "e2e: PASS — $image installed + booted under ENFORCED Secure Boot, verified over SSH ($work)"
