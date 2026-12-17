# Koto 1.0 — Test Checklist

**Date:** 16 December 2026  
**Project:** Koto MicroVM Runtime  
**Runtime:** Firecracker 1.19.0-dev  
**Koto version:** 1.0.0  
**Guest init:** 1.0.0  
**Platform:** Ubuntu / Linux x86_64

## 1. System and Environment

- [x] Detect Koto version.
- [x] Detect Firecracker version.
- [x] Detect guest init version.
- [x] Detect configured Linux kernel.
- [x] Verify KVM availability.
- [x] Verify `/dev/kvm` access.
- [x] Verify Firecracker installation.
- [x] Verify jailer installation.
- [x] Verify network bridge.
- [x] Verify IP forwarding.
- [x] Verify required networking tools.
- [x] Verify available disk space.
- [x] Run `koto doctor`.
- [x] Run `koto system status`.

## 2. OCI Image Management

- [x] Detect image versions and metadata.
- [x] Pull Alpine 3.20 from an OCI registry.
- [x] Extract OCI image layers.
- [x] Process filesystem whiteouts.
- [x] Assemble the image root filesystem.
- [x] Convert the root filesystem to SquashFS.
- [x] Embed Koto guest init.
- [x] Generate image SHA256 digest.
- [x] Verify image integrity.
- [x] List available images.
- [x] Inspect image metadata.
- [x] Tag images.
- [x] Export images.
- [x] Save images.
- [x] Display image history.

## 3. Firecracker Integration

- [x] Create a Firecracker microVM.
- [x] Start Firecracker through Koto.
- [x] Configure vCPU.
- [x] Configure guest memory.
- [x] Attach the SquashFS root filesystem.
- [x] Boot the Linux guest kernel.
- [x] Mount the root filesystem read-only.
- [x] Execute `/koto-init` as PID 1.
- [x] Mount the guest configuration drive.
- [x] Start the guest initialization process.
- [x] Start the Koto vsock agent.
- [x] Start a guest shell.
- [x] Execute a guest command.
- [x] Confirm guest command output.

**Confirmed guest output:**
`KOTO_GUEST_BOOTED`

## 4. Guest Runtime and Filesystem

- [x] Boot Alpine 3.20.
- [x] Execute `/bin/sh`.
- [x] Create temporary directories.
- [x] Mount `/tmp` using tmpfs.
- [x] Mount `/run` using tmpfs.
- [x] Mount `/var/tmp` using tmpfs.
- [x] Mount Nginx cache using tmpfs.
- [x] Mount Nginx log directory using tmpfs.
- [x] Run a workload on an immutable SquashFS root filesystem.

## 5. Networking and Port Publishing

- [x] Create the Koto guest network.
- [x] Assign guest IP addresses.
- [x] Configure guest networking.
- [x] Configure nftables port forwarding.
- [x] Publish a host port to a guest port.
- [x] Access a guest service through its guest IP.
- [x] Access a published service through the host LAN IP.
- [x] Verify HTTP response from a BusyBox HTTP server.
- [x] Verify HTTP response from Nginx.
- [x] Confirm an unmapped guest port is not published through the host.

**Confirmed HTTP result:** `200 OK`

**Confirmed Nginx URL:**
`http://172.20.10.3:8080/`

## 6. Persistent Volumes

- [x] Create an ext4 volume.
- [x] Inspect volume metadata.
- [x] Attach a volume to a VM.
- [x] Configure the guest mount destination.
- [x] Attach the volume as a Firecracker drive.
- [x] Mount the ext4 filesystem inside the guest.
- [x] Write files to the mounted volume.
- [x] Read files through Nginx.
- [x] Restart the VM.
- [x] Verify that stored files remain available after restart.

**Confirmed persistent file output:**

`Hello from Koto persistent storage!`

## 7. Nginx Workload

- [x] Pull `docker.io/nginx:latest`.
- [x] Create an Nginx microVM.
- [x] Configure 1 vCPU.
- [x] Configure 256 MiB memory.
- [x] Configure host port `8080` → guest port `80`.
- [x] Configure required tmpfs mounts.
- [x] Start the Nginx entrypoint.
- [x] Start the Nginx server.
- [x] Verify Nginx configuration.
- [x] Attach persistent website storage.
- [x] Serve a custom HTML page.
- [x] Receive HTTP 200 from the host LAN IP.
- [x] Verify website data after VM restart.

## 8. VM Lifecycle

- [x] Create a VM.
- [x] List VMs.
- [x] Inspect a VM.
- [x] Start a VM.
- [x] Stop a VM.
- [x] Restart a VM.
- [x] Execute commands inside a running VM.
- [x] Reject duplicate VM names.
- [x] Record VM state.
- [x] Record VM exit state.
- [x] Remove test VMs.

## 9. Confirmed Test Summary

| Component | Result |
|---|---|
| System checks | PASS |
| OCI image pull | PASS |
| OCI layer extraction | PASS |
| Whiteout processing | PASS |
| SquashFS conversion | PASS |
| SHA256 verification | PASS |
| Image management | PASS |
| Image export and save | PASS |
| Image history | PASS |
| Firecracker integration | PASS |
| Guest initialization | PASS |
| Guest command execution | PASS |
| Vsock agent startup | PASS |
| Guest tmpfs mounts | PASS |
| Host port forwarding | PASS |
| BusyBox HTTP server | PASS |
| Nginx HTTP server | PASS |
| Persistent ext4 volumes | PASS |
| Volume persistence after restart | PASS |
| VM lifecycle operations | PASS |

## 10. Not Yet Confirmed

These items are intentionally excluded from the successful test count.

- [ ] Image diff: added, modified and deleted file comparison.
- [ ] Image save/load round-trip.
- [ ] Boot an image restored through image load.
- [ ] Full vsock RPC acceptance tests for ping, cp-in, cp-out and stats.
- [ ] Multi-VM benchmark after the seccomp fix.
- [ ] Access the published service from a second LAN device.

## 11. Release Evidence

Keep the following evidence with the test results:

- Koto version output.
- `koto doctor` output.
- `koto system status` output.
- Image list and inspect output.
- Image export and save output.
- Firecracker guest boot logs.
- Guest command execution output.
- Network and HTTP test output.
- Volume inspection output.
- VM lifecycle test output.

**Milestone:** Koto has demonstrated OCI image ingestion, conversion to bootable SquashFS, Firecracker execution, host port publishing, and persistent ext4 storage.