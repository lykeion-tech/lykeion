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
`v*` tag, or by hand on a tag or `main`:

```sh
gh workflow run windows-release.yml --ref v<version>
```

The job runs in the `windows-signing` GitHub Environment, which deploys only to
`v*` tags and `main`. The job builds the ref it runs on and takes no ref input,
so the signing secrets never reach code from another branch.

| Setting | Where | Value |
| --- | --- | --- |
| `AZURE_TENANT_ID`, `AZURE_CLIENT_ID`, `AZURE_CLIENT_SECRET` | secrets of the `windows-signing` environment | The Entra app registration allowed to sign with the certificate profile |
| `WIN_SIGN_ENDPOINT` | repository variable | The account's regional endpoint, such as `https://weu.codesigning.azure.net/` |
| `WIN_SIGN_ACCOUNT` | repository variable | The Artifact Signing account name |
| `WIN_SIGN_PROFILE` | repository variable | The certificate profile name |
| `WIN_SIGN_PUBLISHER` | repository variable | The certificate's subject CN, exactly |

The workflow passes them to the packaging script as `LYK_WIN_SIGN_ENDPOINT`,
`LYK_WIN_SIGN_ACCOUNT`, `LYK_WIN_SIGN_PROFILE`, `LYK_WIN_SIGN_PUBLISHER` and
the `AZURE_*` variables, and sets `LYK_WIN_SIGN_REQUIRED=1`, so a build without
complete signing settings fails before it starts. Signing runs only on a
Windows host, through the `TrustedSigning` PowerShell module, which
authenticates with the `AZURE_*` variables. The packaging script builds its
lock helper without them; the helper passes them to the locked build, where
only electron-builder and the NSIS plugin signing receive them.

- electron-builder signs the app, its `.dll` and `.node` files, `elevate.exe`,
  the uninstaller and the installer. The intermediate unpacked build, which is
  discarded, is not signed.
- electron-builder doesn't sign the NSIS plugin DLLs that the installer unpacks
  into `$PLUGINSDIR`. The script copies both NSIS bundles, signs their
  `x86-unicode` plugins with the same `Invoke-TrustedSigning` settings, checks
  each signature, and points makensis at the copies through
  `ELECTRON_BUILDER_NSIS_DIR` and `ELECTRON_BUILDER_NSIS_RESOURCES_DIR`.
- Every signature is timestamped by `http://timestamp.acs.microsoft.com`.
  Artifact Signing certificates last only a few days; a timestamp keeps the
  signature valid after the certificate expires.

The publisher name is written into the app's update configuration:
electron-updater installs an update only when it is signed by that exact
publisher, so `WIN_SIGN_PUBLISHER` must not change between releases without a
transition.

After packaging, `scripts/windows-signature-check.ps1` extracts the installer
and the app archive inside it with 7-Zip. It finds every PE file there and in
`win-unpacked` by its `MZ` header, whatever its extension, and fails the job,
naming each file, unless `Get-AuthenticodeSignature` reports it `Valid`,
signed by `WIN_SIGN_PUBLISHER`, with a timestamp. The workflow then writes the
installer's SHA-256 to `Lykeion-Setup-<version>.exe.sha256` and the job
summary, and uploads the installer, its `.blockmap`, `latest.yml` and the
`.sha256` file as a workflow artifact. It publishes nothing: attach those files
to the GitHub release and put the SHA-256 in the release notes.

The workflow has no unsigned path. Locally, `LYK_WIN_ALLOW_UNSIGNED=1` builds
unsigned even when some signing settings are present; the script refuses it
together with `LYK_WIN_SIGN_REQUIRED=1`.
