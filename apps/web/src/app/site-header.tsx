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
      <div className="nav-actions"><a className="nav-star" href="https://github.com/lykeion-tech/lykeion" aria-label={stars === null ? 'Star Lykeion on GitHub' : `Star Lykeion on GitHub, ${stars.toLocaleString('en-US')} stars`}><span aria-hidden="true">★ Star{stars !== null && ` · ${formatStars(stars)}`}</span></a><a className="nav-download" href="/download/">Download</a><a className="pill primary" href={cta}>Get started</a></div>
    </header>
  </>;
}
