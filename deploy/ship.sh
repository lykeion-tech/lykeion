#!/bin/sh
# Ship a commit to the VPS and rebuild the stack there.
# Usage: LYK_DEPLOY_HOST=deploy@<ip> deploy/ship.sh [ref]
# The VPS keeps its secrets in ~/lykeion/.env; the source is replaced each time.
# A dropped connection resumes the upload and never stops the build, which logs to ~/lykeion/deploy.log.
set -eu
host=${LYK_DEPLOY_HOST:?set LYK_DEPLOY_HOST=deploy@<ip>}
ref=${1:-HEAD}
opts='-o ConnectTimeout=15 -o ServerAliveInterval=10 -o ServerAliveCountMax=3'
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 130' INT TERM

# shellcheck disable=SC2086
ssh $opts "$host" '
  test -f ~/lykeion/.env || { echo "missing ~/lykeion/.env" >&2; exit 1; }
  flock -n ~/lykeion/deploy.lock true || { echo "another deploy is running; see ~/lykeion/deploy.log" >&2; exit 1; }
'
git archive --format=tar.gz -o "$tmp/src.tgz" "$ref"
sum=$({ sha256sum "$tmp/src.tgz" 2>/dev/null || shasum -a 256 "$tmp/src.tgz"; } | cut -d' ' -f1)

# Named by checksum, so another deploy never overwrites this archive.
try=1
until rsync --partial -e "ssh $opts" "$tmp/src.tgz" "$host:lykeion/upload.$sum.tgz"; do
  [ "$try" -lt 10 ] || { echo "upload failed $try times; nothing was deployed" >&2; exit 1; }
  try=$((try + 1))
  echo "upload interrupted, resuming (try $try)" >&2
  sleep 3
done

# The build runs in the background and holds the lock (fd 9) until it ends.
# shellcheck disable=SC2086
ssh $opts "$host" "sum=$sum bash -s" <<'REMOTE'
set -eu
cd ~/lykeion
exec 9>deploy.lock
flock -n 9 || { echo "another deploy is running; see ~/lykeion/deploy.log" >&2; exit 1; }
: >deploy.log
(
  trap '' HUP
  trap 'echo "EXIT=$?"' EXIT
  echo "$sum  upload.$sum.tgz" | sha256sum -c
  rm -rf src.new && mkdir src.new
  tar -xz -C src.new -f "upload.$sum.tgz"
  rm -rf src && mv src.new src
  rm -f "upload.$sum.tgz"
  find . -maxdepth 1 -name 'upload.*.tgz' -mtime +0 -delete # left by abandoned deploys
  cd src/deploy
  docker compose --env-file ~/lykeion/.env up -d --build --remove-orphans
  docker compose --env-file ~/lykeion/.env --profile backup build -q backup
  docker image prune -f >/dev/null
  docker compose --env-file ~/lykeion/.env ps
) >deploy.log 2>&1 </dev/null &
REMOTE

# Follow the log: 0 = build ended, 75 = still running, 255 = connection lost.
seen=0
while :; do
  code=0
  # shellcheck disable=SC2086
  ssh $opts "$host" "cd ~/lykeion || exit 1; code=75; flock -n deploy.lock true && code=0; tail -c +$((seen + 1)) deploy.log || exit 1; exit \$code" >"$tmp/out" || code=$?
  case $code in
    0 | 75)
      cat "$tmp/out"
      cat "$tmp/out" >>"$tmp/log"
      seen=$(($(wc -c <"$tmp/log")))
      ;;
    255) echo "connection lost; the build continues on the server, reconnecting" >&2 ;;
    *) echo "cannot read ~/lykeion/deploy.log on the server" >&2; exit 1 ;;
  esac
  [ "$code" -ne 0 ] || break
  sleep 3
done
[ "$(tail -n 1 "$tmp/log")" = EXIT=0 ] || { echo "deploy failed; see ~/lykeion/deploy.log on the server" >&2; exit 1; }
