import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import HeroVideo from './hero-video';

describe('hero video', () => {
  const html = renderToStaticMarkup(<HeroVideo />);

  it('plays the recorded study muted and looping, with a poster while it loads', () => {
    expect(html).toContain('aria-label="Lykeion dashboard: studies moving through their stages"');
    expect(html).toContain('poster="/demo-videos/hero-study.webp"');
    expect(html).toContain('src="/demo-videos/hero-study.webm" type="video/webm"');
    expect(html).toContain('src="/demo-videos/hero-study.mp4" type="video/mp4"');
    expect(html).toMatch(/<video[^>]*\bmuted\b/);
    expect(html).toMatch(/<video[^>]*\bloop\b/);
    expect(html).toMatch(/<video[^>]*\bplaysInline\b|<video[^>]*\bplaysinline\b/);
    expect(html).toMatch(/<video[^>]*\bautoPlay\b|<video[^>]*\bautoplay\b/);
  });

  it('keeps the hero frame the screenshot demo had', () => {
    expect(html).toMatch(/^<section class="dashboard-shell"/);
    expect(html).toContain('class="dashboard-viewport"');
  });

  it('offers a pause button', () => {
    expect(html).toContain('aria-label="Pause video"');
  });
});
