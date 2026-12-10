'use client';

import { useEffect, useState, useSyncExternalStore } from 'react';
import { detectOS, downloadPlatform, type DownloadPlatform } from './platform';
import { parseRelease, releaseApi } from './release';

type ClientHints = { platform?: string; getHighEntropyValues?: (hints: string[]) => Promise<{ platform?: string; architecture?: string; bitness?: string }> };

export function useLatestRelease() {
  const [latest, setLatest] = useState<ReturnType<typeof parseRelease>>(null);
  useEffect(() => {
    const controller = new AbortController();
    fetch(releaseApi, { signal: controller.signal }).then(response => {
      if (!response.ok) throw new Error('Release unavailable');
      return response.json();
    }).then(data => setLatest(parseRelease(data))).catch(() => {});
    return () => controller.abort();
  }, []);
  return latest;
}

export function useDownloadPlatform() {
  const [current, setCurrent] = useState<DownloadPlatform | null>(null);
  useEffect(() => {
    const hints = (navigator as Navigator & { userAgentData?: ClientHints }).userAgentData;
    if (hints?.getHighEntropyValues) {
      void hints.getHighEntropyValues(['architecture', 'bitness']).then(info => {
        if (info.bitness !== '64') return;
        setCurrent(downloadPlatform(info.platform || hints.platform || '', info.architecture || ''));
      }).catch(() => {});
    } else if (/Linux/i.test(navigator.userAgent) && !/Android/i.test(navigator.userAgent)) {
      const cpu = navigator.userAgent.match(/\b(x86_64|aarch64)\b/i)?.[0] || '';
      void Promise.resolve().then(() => setCurrent(downloadPlatform('linux', cpu)));
    }
  }, []);
  return current;
}

const noChanges = () => () => {};

export function useDesktopOS() {
  return useSyncExternalStore(noChanges, () => detectOS(navigator.userAgent, navigator.maxTouchPoints), () => null);
}
