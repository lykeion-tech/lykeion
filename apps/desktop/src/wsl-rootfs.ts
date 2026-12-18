// Canonical's Ubuntu 24.04.5 WSL image; old-releases keeps it once a newer
// point release replaces it on releases.ubuntu.com. About 390 MB.
export const ROOTFS = {
  url: 'https://releases.ubuntu.com/noble/ubuntu-24.04.5-wsl-amd64.wsl',
  fallbackUrl: 'https://old-releases.ubuntu.com/releases/noble/ubuntu-24.04.5-wsl-amd64.wsl',
  sha256: 'bb415d824822c4b878125729af451a5d18fb13d1cf5cbed9a7393ad64ac6039e',
  bytes: 388975696,
};
