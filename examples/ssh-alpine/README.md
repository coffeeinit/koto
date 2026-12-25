# ssh-alpine

Guest `/sbin/init` runs sshd. Bare VM: no `koto exec`/`koto cp`,
SSH/SCP yourself to the guest IP (`koto ps` shows it), default user
root, change user/key in the image/sshd config if wanted:

    ssh -i ~/.ssh/id_ed25519 root@<vm-ip>
    scp -i ~/.ssh/id_ed25519 ./file root@<vm-ip>:/root/file

stats/top/health/debug are host-side. No guest agent/daemon.
Host keys generate at guest boot (`ssh-keygen -A` in `/sbin/init`).
