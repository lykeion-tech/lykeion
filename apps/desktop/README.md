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

`npm run desktop:package -- win32 x64` builds a per-user NSIS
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

A Windows host needs no Wine. Without signing settings the build is unsigned,
which is fine for testing; Smart App Control blocks unsigned executables and
DLLs, so releases are signed.

### Signing a Windows release

Releases are built and signed by the `Windows release` workflow
(`.github/workflows/windows-release.yml`) on a GitHub `windows-latest` runner,
with Azure Artifact Signing (formerly Trusted Signing). It runs on a pushed
`v*` tag, or by hand:

```sh
gh workflow run windows-release.yml --ref <branch> -f ref=<branch, tag or commit>
```

It needs these repository settings:

| Setting | Kind | Value |
| --- | --- | --- |
| `AZURE_TENANT_ID`, `AZURE_CLIENT_ID`, `AZURE_CLIENT_SECRET` | secrets | The Entra app registration allowed to sign with the certificate profile |
| `WIN_SIGN_ENDPOINT` | variable | The account's regional endpoint, such as `https://weu.codesigning.azure.net/` |
| `WIN_SIGN_ACCOUNT` | variable | The Artifact Signing account name |
| `WIN_SIGN_PROFILE` | variable | The certificate profile name |
| `WIN_SIGN_PUBLISHER` | variable | The certificate's subject CN, exactly |

The workflow passes them to the packaging script as `LYK_WIN_SIGN_ENDPOINT`,
`LYK_WIN_SIGN_ACCOUNT`, `LYK_WIN_SIGN_PROFILE`, `LYK_WIN_SIGN_PUBLISHER` and
the `AZURE_*` variables, and sets `LYK_WIN_SIGN_REQUIRED=1`, so a build without
signing settings fails before it starts. electron-builder signs through the
`TrustedSigning` PowerShell module, which authenticates with the `AZURE_*`
variables; it signs the app, its `.dll` and `.node` files, the uninstaller and
the installer. Only electron-builder receives the Azure credentials, and only
in a win32 build. The intermediate unpacked build, which is discarded, is not
signed. Signing runs only on a Windows host.

The publisher name is written into the app's update configuration:
electron-updater installs an update only when it is signed by that exact
publisher, so `WIN_SIGN_PUBLISHER` must not change between releases without a
transition.

After packaging, the workflow checks with `Get-AuthenticodeSignature` that the
installer and every `.exe`, `.dll` and `.node` file in `win-unpacked` is
validly signed by `WIN_SIGN_PUBLISHER`, and fails otherwise. It writes the
installer's SHA-256 to `Lykeion-Setup-<version>.exe.sha256` and the job
summary, and uploads the installer, its `.blockmap`, `latest.yml` and the
`.sha256` file as a workflow artifact. It publishes nothing: attach those files
to the GitHub release and put the SHA-256 in the release notes. The workflow
has no unsigned path. Locally, `LYK_WIN_ALLOW_UNSIGNED=1` builds unsigned even
when some signing settings are present; the script refuses it together with
`LYK_WIN_SIGN_REQUIRED=1`.
