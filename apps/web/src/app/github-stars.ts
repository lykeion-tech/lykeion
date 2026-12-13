const REPO_API = 'https://api.github.com/repos/lykeion-tech/lykeion';

// Runs during the build only, once per build thanks to force-cache (the root layout is a server component), so the count is baked into the static HTML.
// A failure, timeout, rate limit or malformed value gives null, never 0. GITHUB_TOKEN, when set, lifts the rate limit.
export async function fetchStarCount(): Promise<number | null> {
  try {
    const token = process.env.GITHUB_TOKEN;
    const response = await fetch(REPO_API, {
      headers: { Accept: 'application/vnd.github+json', ...(token ? { Authorization: `Bearer ${token}` } : {}) },
      cache: 'force-cache',
      signal: AbortSignal.timeout(5000),
    });
    if (!response.ok) return null;
    const { stargazers_count: count } = await response.json() as { stargazers_count?: unknown };
    return typeof count === 'number' && Number.isInteger(count) && count > 0 ? count : null;
  } catch {
    return null;
  }
}
