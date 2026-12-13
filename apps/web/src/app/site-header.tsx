'use client';

import { useEffect, useRef, useState, type MouseEvent, type PointerEvent as ReactPointerEvent } from 'react';
import { AppWindow, ArrowRight, ChevronDown } from 'lucide-react';
import Link from 'next/link';
import { comparisons } from './compare/content';
import { guides } from './guides/content';
import { guideIcons } from './guides/icons';
import { glyphs } from './plugins/icons';
import { pluginNav } from './plugins/nav';
import { formatStars, useStarCount } from './star-count';

type NavRow = { href: string; mark: React.ReactNode; name: string; small: string };

// The Guides, Compare and Plugins dropdowns share this: the open and close, hover delay, Escape and `inert` behaviour
// are one piece of code.
function NavDropdown({ id, label, rows, note, all }: { id: string; label: string; rows: NavRow[]; note: string; all: { href: string; text: string } }) {
  const [open, setOpen] = useState(false);
  const item = useRef<HTMLLIElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);

  useEffect(() => () => clearTimeout(timer.current), []);
  useEffect(() => {
    if (!open) return;
    const outside = (event: Event) => { if (!item.current?.contains(event.target as Node)) setOpen(false); };
    const escape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      if (item.current?.contains(document.activeElement)) trigger.current?.focus();
      setOpen(false);
    };
    document.addEventListener('pointerdown', outside);
    document.addEventListener('focusin', outside);
    document.addEventListener('keydown', escape);
    return () => {
      document.removeEventListener('pointerdown', outside);
      document.removeEventListener('focusin', outside);
      document.removeEventListener('keydown', escape);
    };
  }, [open]);

  // The delays keep the panel from flashing when the pointer only crosses the bar.
  const hover = (next: boolean) => (event: ReactPointerEvent) => {
    if (event.pointerType !== 'mouse') return;
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setOpen(next), next ? 90 : 180);
  };

  // Hovering already opened the panel for a mouse, so a mouse click keeps it open. Touch and keyboard toggle it.
  const click = (event: MouseEvent) => {
    clearTimeout(timer.current);
    const mouse = event.detail > 0 && (event.nativeEvent as PointerEvent).pointerType === 'mouse';
    setOpen(mouse || !open);
  };

  return <li className="site-nav-item" ref={item} data-open={open || undefined} onPointerEnter={hover(true)} onPointerLeave={hover(false)}>
    <button className="site-nav-trigger" type="button" ref={trigger} aria-expanded={open} aria-controls={`site-nav-${id}`} onClick={click}>{label}<ChevronDown size={12} aria-hidden="true"/></button>
    <div className="site-nav-panel" id={`site-nav-${id}`} inert={!open} onClick={event => { if ((event.target as Element).closest('a')) setOpen(false); }}>
      <ul>{rows.map(row => <li key={row.href}><Link className="site-nav-row" href={row.href}><span className="site-nav-mark">{row.mark}</span><span className="site-nav-copy"><strong>{row.name}</strong><small>{row.small}</small></span></Link></li>)}</ul>
      <div className="site-nav-footer"><span>{note}</span><Link href={all.href}>{all.text} <ArrowRight size={14} aria-hidden="true"/></Link></div>
    </div>
  </li>;
}

const guideRows: NavRow[] = Object.entries(guides).map(([slug, guide]) => {
  const Icon = guideIcons[guide.icon];
  return { href: `/guides/${slug}/`, mark: <Icon size={20} aria-hidden="true"/>, name: guide.name, small: guide.kind };
});
const compareRows: NavRow[] = Object.entries(comparisons).map(([slug, comparison]) => ({
  href: `/compare/${slug}/`, mark: <img src={comparison.icon} width="20" height="20" alt=""/>, name: comparison.name, small: 'vs. Lykeion',
}));

const pluginMarks = { ...glyphs, apps: AppWindow };
const pluginRows: NavRow[] = pluginNav.map((row) => {
  const Icon = pluginMarks[row.id];
  return { href: row.href, mark: <Icon size={20} aria-hidden="true"/>, name: row.name, small: row.small };
});

export default function SiteHeader({ cta = '/app/#/signin', starCount }: { cta?: string; starCount?: number | null }) {
  const [stuck, setStuck] = useState(false);
  const built = useStarCount();
  const stars = starCount === undefined ? built : starCount;
  useEffect(() => {
    const sync = () => setStuck(window.scrollY > 8);
    sync();
    window.addEventListener('scroll', sync, { passive: true });
    return () => window.removeEventListener('scroll', sync);
  }, []);
  return <>
    <div className="site-header-backdrop" aria-hidden="true"/>
    <header className="site-header" data-stuck={stuck || undefined}>
      <Link className="brand" href="/" aria-label="Lykeion home"><img src="/lykeion.svg" alt=""/><span>Lykeion</span></Link>
      <nav className="site-nav" aria-label="Primary navigation"><ul className="site-nav-track">
        <NavDropdown id="guides" label="Guides" rows={guideRows} note="Plain answers on AI agents in science." all={{ href: '/guides/', text: 'All guides' }}/>
        <NavDropdown id="compare" label="Compare" rows={compareRows} note="How Lykeion differs from other research tools." all={{ href: '/compare/', text: 'All comparisons' }}/>
        <NavDropdown id="plugins" label="Plugins" rows={pluginRows} note="Everything your agents can use." all={{ href: '/plugins/', text: 'All plugins' }}/>
        <li className="site-nav-link"><Link className="site-nav-trigger" href="/#pricing">Pricing</Link></li>
      </ul></nav>
      <div className="nav-actions"><a className="nav-star" href="https://github.com/lykeion-tech/lykeion" aria-label={stars === null ? 'Star Lykeion on GitHub' : `Star Lykeion on GitHub, ${stars.toLocaleString('en-US')} stars`}><svg viewBox="0 0 32 32" width="20" height="20" fill="currentColor" aria-hidden="true"><path fillRule="evenodd" d="M16 0C7.16 0 0 7.16 0 16C0 23.08 4.58 29.06 10.94 31.18C11.74 31.32 12.04 30.84 12.04 30.42C12.04 30.04 12.02 28.78 12.02 27.44C8 28.18 6.96 26.46 6.64 25.56C6.46 25.1 5.68 23.68 5 23.3C4.44 23 3.64 22.26 4.98 22.24C6.24 22.22 7.14 23.4 7.44 23.88C8.88 26.3 11.18 25.62 12.1 25.2C12.24 24.16 12.66 23.46 13.12 23.06C9.56 22.66 5.84 21.28 5.84 15.16C5.84 13.42 6.46 11.98 7.48 10.86C7.32 10.46 6.76 8.82 7.64 6.62C7.64 6.62 8.98 6.2 12.04 8.26C13.32 7.9 14.68 7.72 16.04 7.72C17.4 7.72 18.76 7.9 20.04 8.26C23.1 6.18 24.44 6.62 24.44 6.62C25.32 8.82 24.76 10.46 24.6 10.86C25.62 11.98 26.24 13.4 26.24 15.16C26.24 21.3 22.5 22.66 18.94 23.06C19.52 23.56 20.02 24.52 20.02 26.02C20.02 28.16 20 29.88 20 30.42C20 30.84 20.3 31.34 21.1 31.18C27.42 29.06 32 23.06 32 16C32 7.16 24.84 0 16 0Z"/></svg>{stars !== null && <span aria-hidden="true">{formatStars(stars)}</span>}</a><a className="nav-download" href="/download/">Download</a><a className="pill primary" href={cta}>Get started</a></div>
    </header>
  </>;
}
