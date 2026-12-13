import { useEffect, useState } from 'react';

const REPO_API = 'https://api.github.com/repos/lykeion-tech/lykeion';

export const formatStars = (count: number) => count >= 1000 ? `${(count / 1000).toFixed(count >= 10000 ? 0 : 1).replace(/\.0$/, '')}k` : String(count);

// One request per page load, shared by every header that mounts. A failed, rate-limited or malformed response
// resolves to null, so the button shows a plain "Star" label instead of 0.
let request: Promise<number | null> | undefined;
const fetchStars = () => request ??= fetch(REPO_API, { headers: { Accept: 'application/vnd.github+json' } })
  .then(response => response.ok ? response.json() as Promise<{ stargazers_count?: unknown }> : null)
  .then(repo => typeof repo?.stargazers_count === 'number' && Number.isInteger(repo.stargazers_count) && repo.stargazers_count > 0 ? repo.stargazers_count : null)
  .catch(() => null);

export function useStarCount() {
  const [count, setCount] = useState<number | null>(null);
  useEffect(() => {
    let live = true;
    void fetchStars().then(stars => { if (live) setCount(stars); });
    return () => { live = false; };
  }, []);
  return count;
}
