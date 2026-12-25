#!/usr/bin/env bash
# Bake own guest vmlinux for Firecracker. Usage: build-vmlinux.sh [kernel-version] [out]
set -euo pipefail
VER="${1:-6.1.155}"; OUT="${2:-/var/koto/vmlinux}"; WORK="${KOTO_KERNEL_WORK:-$HOME/.cache/koto-kernel}"
mkdir -p "$WORK" "$(dirname "$OUT")"; cd "$WORK"
[ -d "linux-$VER" ] || { curl -fsSL "https://cdn.kernel.org/pub/linux/kernel/v6.x/linux-$VER.tar.xz" | tar -xJ; }
cd "linux-$VER"
# Firecracker guest base: virtio blk/net/vsock/balloon/rng, ext4/squashfs, serial, PVH
make defconfig >/dev/null
scripts/config --enable PVH --enable VIRTIO --enable VIRTIO_PCI --enable VIRTIO_BLK --enable VIRTIO_NET \
 --enable VSOCKETS --enable VIRTIO_VSOCKETS --enable VIRTIO_BALLOON --enable HW_RANDOM_VIRTIO \
 --enable EXT4_FS --enable SQUASHFS --enable SQUASHFS_ZSTD --enable SERIAL_8250_CONSOLE \
 --enable DEVTMPFS --enable DEVTMPFS_MOUNT --disable USB --disable SOUND --disable DRM --disable WLAN --disable MODULES
make olddefconfig >/dev/null
make -j"$(nproc)" vmlinux
install -m0644 vmlinux "$OUT"; ls -lh "$OUT"; echo "kernel: $OUT (set boot-source.kernel_image_path in firecracker.yml)"
