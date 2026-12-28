// @vitest-environment node
import { readFileSync } from 'node:fs';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import HeroVideo from './hero-video';

describe('hero video', () => {
  const html = renderToStaticMarkup(<HeroVideo />);
  const source = readFileSync(new URL('./hero-video.tsx', import.meta.url), 'utf8');
  const css = readFileSync(new URL('./globals.css', import.meta.url), 'utf8');

  it('plays the recorded study muted and looping, with a poster while it loads', () => {
    expect(html).toContain('aria-label="Lykeion dashboard: studies moving through their stages"');
    expect(html).toContain('poster="/demo-videos/hero-study.webp"');
    expect(html).toContain('src="/demo-videos/hero-study.webm" type="video/webm"');
    expect(html).toContain('src="/demo-videos/hero-study.mp4" type="video/mp4"');
    expect(html).toMatch(/<video[^>]*\bmuted\b/);
    expect(html).toMatch(/<video[^>]*\bloop\b/);
    expect(html).toMatch(/<video[^>]*\bplaysInline\b|<video[^>]*\bplaysinline\b/);
  });

  it('fetches only metadata up front; the poster covers first paint', () => {
    expect(html).toMatch(/<video[^>]*\bpreload="metadata"/);
    expect(html).not.toMatch(/preload="auto"/);
  });

  it('respects reduced motion: no autoplay attribute, starts from the poster, no buttons', () => {
    expect(html).not.toMatch(/<video[^>]*\bautoplay\b/i);
    expect(html).not.toContain('<button');
    expect(source).toContain("'(prefers-reduced-motion: reduce)'");
    expect(source).toMatch(/if \(!motion\.matches\) void v\.play\(\)/);
  });

  it('keeps the hero frame the screenshot demo had', () => {
    expect(html).toMatch(/^<section class="dashboard-shell"/);
    expect(html).toContain('class="dashboard-viewport"');
  });

  it('scales the video to the frame on narrow screens instead of cropping it', () => {
    expect(css).not.toMatch(/\.hero-video\{[^}]*min-width/);
    expect(css.match(/(^|[}\n])\.dashboard-viewport\{/g)).toHaveLength(1);
  });
});
