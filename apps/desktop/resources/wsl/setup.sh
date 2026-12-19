#!/bin/sh
# Sets up the Lykeion WSL distro. Runs as root, piped to `sh -s`; safe to run
# again. It needs no Windows interop, which it turns off. The marker is written
# last, so any failure leaves the distro stale and the desktop retries setup.
set -eu
export DEBIAN_FRONTEND=noninteractive

apt-get update
apt-get install -y bubblewrap fuse2fs ca-certificates curl

if ! node --version 2>/dev/null | grep -q '^v22\.'; then
  curl -fsSL https://deb.nodesource.com/setup_22.x -o /tmp/nodesource_setup.sh
  bash /tmp/nodesource_setup.sh
  rm -f /tmp/nodesource_setup.sh
  apt-get install -y nodejs
fi

id -u lykeion >/dev/null 2>&1 || useradd -m -s /bin/bash lykeion

# The daemon refuses to run unless interop and automount are off.
cat > /etc/wsl.conf <<'CONF'
[user]
default=lykeion

[interop]
enabled=false
appendWindowsPath=false

[automount]
enabled=false
CONF

# Ubuntu's first-run prompt would take over the Lykeion terminal.
rm -f /etc/wsl-distribution.conf

echo 1 > /etc/lykeion-setup
