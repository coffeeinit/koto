#!/usr/bin/env bash
# koto installer — checks host, installs deps, Firecracker v1.19.0,
# koto to /usr/local/bin, state in /var/lib/koto, one shared vmlinux.
# Idempotent. Usage: sudo ./install.sh [--yes] [--dry-run] [--uninstall [--purge]]
set -euo pipefail

FC_VERSION="v1.19.0"
# Official release archive sha256 (firecracker-microvm/firecracker v1.19.0,
# *.tgz.sha256.txt published with the release).
FC_SHA256_x86_64="400ed33374acad0ab938d0462bfcc4b86a972ea0ae36c8caaab2cf9dc9df5d4a"
FC_SHA256_aarch64="73ff6d342a3a318c8c233325dbcbc422ee40713ea174d53c190bf76cd2f6d19d"
# Official AWS Firecracker CI guest kernel (spec.ccfc.min bucket).
# One common vmlinux per arch, shared by every VM (hardlinked into jailer
# chroots). Pinned version + sha256; script refuses a mismatched download.
KERNEL_VERSION="6.1.155"
KERNEL_CI="v1.15"
KERNEL_SHA256_x86_64="e20e46d0c36c55c0d1014eb20576171b3f3d922260d9f792017aeff53af3d4f2"
KERNEL_SHA256_aarch64="e3544b10603acbf3db492cb52e000d22ba202cb4b63b9add027565683e11c591"

PREFIX="${PREFIX:-/usr/local/bin}"
KOTO_HOME="${KOTO_HOME:-/var/lib/koto}"
YES=0 DRY=0 UNINSTALL=0 PURGE=0
for a in "$@"; do case "$a" in
  --yes|-y) YES=1;; --dry-run) DRY=1;; --uninstall) UNINSTALL=1;;
  --purge) PURGE=1;; -h|--help) sed -n '2,5p' "$0"; exit 0;;
  *) echo "unknown flag: $a" >&2; exit 2;; esac; done

say() { printf '%s\n' "$*"; }
run() { if [ "$DRY" = 1 ]; then say "DRY-RUN: $*"; else "$@"; fi; }
confirm() { [ "$YES" = 1 ] || [ "$DRY" = 1 ] && return 0
  printf '%s [y/N] ' "$1"; read -r r; case "$r" in y|Y|yes) return 0;; *) return 1;; esac; }
SUDO=""; [ "$(id -u)" != 0 ] && SUDO="sudo"
srun() { if [ "$DRY" = 1 ]; then say "DRY-RUN: $SUDO $*"; else $SUDO "$@"; fi; }

if [ "$UNINSTALL" = 1 ]; then
  confirm "Remove koto/firecracker/jailer from $PREFIX?" || exit 1
  srun rm -f "$PREFIX/koto" "$PREFIX/koto-init" "$PREFIX/firecracker" "$PREFIX/jailer"
  if [ "$PURGE" = 1 ]; then confirm "Delete ALL state in $KOTO_HOME?" && srun rm -rf "$KOTO_HOME"; fi
  say "uninstalled (state preserved unless --purge)"; exit 0
fi

# --- checks -------------------------------------------------------------
[ "$(uname -s)" = Linux ] || { echo "koto needs Linux" >&2; exit 4; }
ARCH="$(uname -m)"; case "$ARCH" in x86_64|aarch64) ;; *) echo "unsupported arch: $ARCH" >&2; exit 4;; esac
say "== host: Linux $ARCH"
if [ -e /dev/kvm ]; then
  [ -r /dev/kvm ] && [ -w /dev/kvm ] && say "ok  /dev/kvm read/write" \
    || say "WARN /dev/kvm exists but not read/write for $(id -un) — add user to kvm group: sudo usermod -aG kvm $(id -un) (re-login)"
else say "WARN /dev/kvm missing — enable VT-x/AMD-V in BIOS / nested virtualisation; VMs will not boot"; fi
grep -Eq 'flags.*\b(vmx|svm)\b' /proc/cpuinfo 2>/dev/null && say "ok  CPU virt flags (vmx/svm)" \
  || say "WARN no vmx/svm CPU flag found"

# --- required tools -----------------------------------------------------
declare -A PKG_APT=( [ip]=iproute2 [nft]=nftables [mkfs.ext4]=e2fsprogs [mksquashfs]=squashfs-tools [git]=git [curl]=curl )
declare -A PKG_DNF=( [ip]=iproute [nft]=nftables [mkfs.ext4]=e2fsprogs [mksquashfs]=squashfs-tools [git]=git [curl]=curl )
declare -A PKG_PAC=( [ip]=iproute2 [nft]=nftables [mkfs.ext4]=e2fsprogs [mksquashfs]=squashfs-tools [git]=git [curl]=curl )
missing=()
for t in ip nft mkfs.ext4 mksquashfs git curl; do
  command -v "$t" >/dev/null && say "ok  $t" || { say "missing  $t"; missing+=("$t"); }
done
if [ "${#missing[@]}" -gt 0 ]; then
  if command -v apt-get >/dev/null; then mgr=apt; pkgs=(); for t in "${missing[@]}"; do pkgs+=("${PKG_APT[$t]}"); done
    confirm "Install with apt: ${pkgs[*]}?" && { srun apt-get update -qq; srun apt-get install -y "${pkgs[@]}"; }
  elif command -v dnf >/dev/null; then pkgs=(); for t in "${missing[@]}"; do pkgs+=("${PKG_DNF[$t]}"); done
    confirm "Install with dnf: ${pkgs[*]}?" && srun dnf install -y "${pkgs[@]}"
  elif command -v pacman >/dev/null; then pkgs=(); for t in "${missing[@]}"; do pkgs+=("${PKG_PAC[$t]}"); done
    confirm "Install with pacman: ${pkgs[*]}?" && srun pacman -Sy --noconfirm "${pkgs[@]}"
  else echo "no apt/dnf/pacman found; install manually: ${missing[*]}" >&2; exit 4; fi
fi

TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT
sha_check() { # file expected
  if [ "$DRY" = 1 ]; then say "DRY-RUN: verify sha256 $1 == $2"; return 0; fi
  echo "$2  $1" | sha256sum -c - >/dev/null || { echo "sha256 MISMATCH: $1" >&2; exit 1; }
  say "ok  sha256 verified: $(basename "$1")"; }
fetch() { # url dest
  if [ "$DRY" = 1 ]; then say "DRY-RUN: curl -fsSL --retry 3 -o $2 $1"; : >"$2"; else curl -fsSL --retry 3 -o "$2" "$1"; fi; }

# --- Firecracker + jailer ------------------------------------------------
if command -v firecracker >/dev/null && firecracker --version 2>/dev/null | grep -q "1\.19\.0" \
   && command -v jailer >/dev/null && jailer --version 2>/dev/null | grep -q "1\.19\.0"; then
  say "ok  firecracker 1.19.0 + jailer 1.19.0 already installed"
else
  eval "fc_sha=\$FC_SHA256_$ARCH"
  tgz="firecracker-$FC_VERSION-$ARCH.tgz"
  fetch "https://github.com/firecracker-microvm/firecracker/releases/download/$FC_VERSION/$tgz" "$TMP/$tgz"
  sha_check "$TMP/$tgz" "$fc_sha"
  if [ "$DRY" = 0 ]; then tar -xzf "$TMP/$tgz" -C "$TMP"
    srun install -m 0755 "$TMP/release-$FC_VERSION-$ARCH/firecracker-$FC_VERSION-$ARCH" "$PREFIX/firecracker"
    srun install -m 0755 "$TMP/release-$FC_VERSION-$ARCH/jailer-$FC_VERSION-$ARCH" "$PREFIX/jailer"
  else say "DRY-RUN: install firecracker+jailer to $PREFIX"; fi
fi

# --- koto binary ----------------------------------------------------------
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
if [ -n "${KOTO_BINARY:-}" ]; then src="$KOTO_BINARY"
elif [ -x "$SCRIPT_DIR/bin/koto" ]; then src="$SCRIPT_DIR/bin/koto"
elif [ -x "$SCRIPT_DIR/koto" ]; then src="$SCRIPT_DIR/koto"
elif command -v go >/dev/null && [ -f "$SCRIPT_DIR/go.mod" ]; then
  say "building koto from source (go build)…"
  [ "$DRY" = 0 ] && (cd "$SCRIPT_DIR" && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$TMP/koto" . \
    && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$TMP/koto-init" ./guest)
  src="$TMP/koto"
else echo "no koto binary found: set KOTO_BINARY, put ./bin/koto here, or install Go to build" >&2; exit 4; fi
srun install -m 0755 "$src" "$PREFIX/koto"
[ -x "$(dirname "$src")/koto-init" ] && srun install -m 0755 "$(dirname "$src")/koto-init" "$PREFIX/koto-init" || true

# --- state layout ---------------------------------------------------------
for d in images vms volumes networks network-groups kernels profiles jailer blobs tmp; do
  srun install -d -m 0700 "$KOTO_HOME/$d"; done
say "ok  state layout $KOTO_HOME (0700)"

# --- one shared vmlinux ----------------------------------------------------
eval "k_sha=\$KERNEL_SHA256_$ARCH"
kdest="$KOTO_HOME/kernels/fc-$KERNEL_VERSION/vmlinux"
if [ -f "$kdest" ] && [ "$DRY" = 0 ] && echo "$k_sha  $kdest" | sha256sum -c - >/dev/null 2>&1; then
  say "ok  vmlinux $KERNEL_VERSION already present (single shared file)"
else
  fetch "https://s3.amazonaws.com/spec.ccfc.min/firecracker-ci/$KERNEL_CI/$ARCH/vmlinux-$KERNEL_VERSION" "$TMP/vmlinux"
  sha_check "$TMP/vmlinux" "$k_sha"
  srun install -d -m 0700 "$KOTO_HOME/kernels/fc-$KERNEL_VERSION"
  srun install -m 0600 "$TMP/vmlinux" "$kdest"
fi
# Register + make default via koto itself (dedup/record/host config).
if [ "$DRY" = 0 ]; then
  KOTO_HOME="$KOTO_HOME" $SUDO env KOTO_HOME="$KOTO_HOME" "$PREFIX/koto" kernel install "fc-$KERNEL_VERSION" --file "$kdest" --version "$KERNEL_VERSION" || true
  KOTO_HOME="$KOTO_HOME" $SUDO env KOTO_HOME="$KOTO_HOME" "$PREFIX/koto" kernel use "fc-$KERNEL_VERSION" || true
else say "DRY-RUN: koto kernel install fc-$KERNEL_VERSION + kernel use"; fi

# --- doctor ----------------------------------------------------------------
say "== koto doctor"
if [ "$DRY" = 1 ]; then say "DRY-RUN: $PREFIX/koto doctor"; exit 0; fi
$SUDO env KOTO_HOME="$KOTO_HOME" "$PREFIX/koto" doctor || {
  echo "doctor reported problems above (exit $?) — fix and re-run; install is idempotent" >&2; exit 4; }
say "done: koto + firecracker $FC_VERSION + vmlinux $KERNEL_VERSION in $KOTO_HOME"
