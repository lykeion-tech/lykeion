# Checks that every PE file a Windows user runs or loads is signed by the publisher with
# a timestamp: the installer, everything inside it (the uninstaller, the NSIS plugins
# unpacked into $PLUGINSDIR, and the app payload) and the unpacked app. Smart App Control
# checks DLLs too, and an Artifact Signing certificate is valid for only a few days, so
# a signature without a timestamp stops verifying soon after the release.
param(
  [Parameter(Mandatory)][string]$Directory,
  [string]$Publisher
)
$ErrorActionPreference = 'Stop'
$Directory = (Resolve-Path -LiteralPath $Directory).Path

$installer = @(Get-ChildItem -LiteralPath $Directory -Filter 'Lykeion-Setup-*.exe' -File)
if ($installer.Count -ne 1) { throw "Expected one installer, found $($installer.Count)" }
$installer = $installer[0]

$sevenZip = (Get-Command 7z -ErrorAction SilentlyContinue).Source
if (-not $sevenZip) { $sevenZip = Join-Path $env:ProgramFiles '7-Zip\7z.exe' }
$extracted = Join-Path ([IO.Path]::GetTempPath()) "lykeion-installer-$([guid]::NewGuid())"

function Expand-Archive7z([string]$Archive, [string]$Destination) {
  & $sevenZip x -y "-o$Destination" $Archive | Out-Null
  if ($LASTEXITCODE) { throw "7-Zip could not extract $Archive" }
}

function Test-PortableExecutable([string]$Path) {
  $stream = [IO.File]::OpenRead($Path)
  try {
    $header = [byte[]]::new(2)
    return $stream.Read($header, 0, 2) -eq 2 -and $header[0] -eq 0x4D -and $header[1] -eq 0x5A
  } finally {
    $stream.Dispose()
  }
}

try {
  Expand-Archive7z $installer.FullName $extracted
  # The app is a 7z archive inside the installer.
  foreach ($payload in @(Get-ChildItem -LiteralPath $extracted -Recurse -File -Filter '*.7z')) {
    Expand-Archive7z $payload.FullName "$($payload.FullName).contents"
  }
  $files = @($installer) +
    @(Get-ChildItem -LiteralPath $extracted -Recurse -File | Where-Object { Test-PortableExecutable $_.FullName }) +
    @(Get-ChildItem -LiteralPath (Join-Path $Directory 'win-unpacked') -Recurse -File |
      Where-Object { Test-PortableExecutable $_.FullName })

  $bad = 0
  foreach ($file in $files) {
    $name = if ($file.FullName.StartsWith($extracted)) {
      "$($installer.Name)!$([IO.Path]::GetRelativePath($extracted, $file.FullName))"
    } else {
      [IO.Path]::GetRelativePath($Directory, $file.FullName)
    }
    $signature = Get-AuthenticodeSignature -LiteralPath $file.FullName
    $signer = if ($signature.SignerCertificate) { $signature.SignerCertificate.GetNameInfo('SimpleName', $false) } else { '' }
    # electron-updater accepts an update only from this exact publisher.
    if ($signature.Status -ne 'Valid' -or $signer -cne $Publisher -or $null -eq $signature.TimeStamperCertificate) {
      $bad++
      $timestamp = if ($signature.TimeStamperCertificate) { 'timestamped' } else { 'no timestamp' }
      Write-Output "::error::$name is not validly signed by the publisher with a timestamp ($($signature.Status), signer '$signer', $timestamp)"
    } else {
      Write-Output "Valid  $name"
    }
  }
  Write-Output "$($files.Count - $bad) of $($files.Count) PE files are signed by the publisher with a timestamp"
  if ($bad) { throw "$bad of $($files.Count) PE files are not validly signed by the publisher with a timestamp" }
} finally {
  Remove-Item -LiteralPath $extracted -Recurse -Force -ErrorAction SilentlyContinue
}
