# Lykeion Desktop server configuration

Standard desktop builds connect to the hosted Lykeion service at
`https://app.lykeion.tech` by default. A release may specify a different hosted
address. To connect to a self-hosted server, create a UTF-8 JSON file at:

- macOS and Linux: `~/.lyk/desktop.json`
- Windows: `%USERPROFILE%\.lyk\desktop.json`

For example:

```json
{
  "schemaVersion": 1,
  "apiUrl": "https://your-server.example"
}
```

Use the server origin: scheme, hostname and optional port. Remote servers must
use HTTPS. HTTP is accepted only for `localhost`, `127.0.0.1` or `[::1]` on
the same computer, such as `http://localhost:8080`. Do not include credentials,
a path, query string or fragment. Quit and reopen Lykeion after changing the
file. Removing the file restores the hosted default; an invalid or unreadable
file stops startup instead of connecting to a different server.

## Building the Windows installer

`npm run desktop:package -- win32 x64` builds an unsigned, per-user NSIS
installer (`Lykeion-Setup-<version>.exe`), its `.blockmap` and `latest.yml`
under `dist/desktop-release/<commit>/win32-x64/`. The bundled `bin/lyk` is the
linux/amd64 daemon, which runs inside the "Lykeion" WSL2 distro. Windows on
Arm is not packaged.

electron-builder runs the 32-bit NSIS installer under Wine to extract its
uninstaller, so a non-Windows host needs a working Wine. On an Apple silicon
Mac, build from a `git clone --no-hardlinks` copy of a clean commit in the
Linux builder image, which runs the x86 Wine and `makensis` through Docker's
amd64 emulation:

```sh
cat > /tmp/win-build.sh <<'SH'
set -e
dpkg --add-architecture amd64; dpkg --add-architecture i386
apt-get update -qq
DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends \
  wine:amd64 wine64:amd64 wine32:i386 libc6:amd64 libstdc++6:amd64 zlib1g:amd64
git config --global --add safe.directory /src
git config --global --add safe.directory /src/.git
cd /src && npm run desktop:package -- win32 x64
SH
docker run --rm -v "$PWD":/src -v /tmp/win-build.sh:/build.sh:ro \
  lykeion-v017-builder:fd4d3e0d bash /build.sh
```

A Windows host needs no Wine, but the packaging script has not been run on
one yet: it starts `npm` without a shell, which Windows resolves only as
`npm.cmd`.
