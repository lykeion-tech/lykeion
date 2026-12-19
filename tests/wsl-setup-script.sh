#!/bin/sh
# Runs apps/desktop/resources/wsl/setup.sh twice in a throwaway Ubuntu 24.04
# container: the first run must leave a hardened distro, the second proves the
# script is idempotent. Needs Docker and network access.
set -eu
cd "$(dirname "$0")/.."
docker run --rm --label lyk-claude-probe \
  -v "$PWD/apps/desktop/resources/wsl:/w:ro" ubuntu:24.04 sh -c '
    printf "[oobe]\ncommand=/usr/lib/wsl/wsl-setup\n" > /etc/wsl-distribution.conf &&
    sh /w/setup.sh &&
    test ! -e /etc/wsl-distribution.conf &&
    grep -q "enabled=false" /etc/wsl.conf &&
    test "$(cat /etc/lykeion-setup)" = 1 &&
    id lykeion &&
    bwrap --version &&
    node --version | grep -q ^v22 &&
    sh /w/setup.sh'
echo "setup.sh OK"
