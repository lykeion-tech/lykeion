'use client';

import { useEffect, useRef, useState, type MouseEvent, type PointerEvent as ReactPointerEvent } from 'react';
import { ArrowRight, ChevronDown } from 'lucide-react';
import Link from 'next/link';
import { comparisons } from './compare/content';

// Guides and Plugins are labels only until their pages exist.
function CompareTab() {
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
    <button className="site-nav-trigger" type="button" ref={trigger} aria-expanded={open} aria-controls="site-nav-compare" onClick={click}>Compare<ChevronDown size={12} aria-hidden="true"/></button>
    <div className="site-nav-panel" id="site-nav-compare" inert={!open} onClick={event => { if ((event.target as Element).closest('a')) setOpen(false); }}>
      <ul>{Object.entries(comparisons).map(([slug, comparison]) => <li key={slug}><Link className="site-nav-row" href={`/compare/${slug}/`}><span className="site-nav-mark"><img src={comparison.icon} width="20" height="20" alt=""/></span><span className="site-nav-copy"><strong>{comparison.name}</strong><small>vs. Lykeion</small></span></Link></li>)}</ul>
      <div className="site-nav-footer"><span>How Lykeion differs from other research tools.</span><Link href="/compare/">All comparisons <ArrowRight size={14} aria-hidden="true"/></Link></div>
    </div>
  </li>;
}

export default function SiteHeader({ cta = '/app/#/signin' }: { cta?: string }) {
  const [stuck, setStuck] = useState(false);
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
        <li className="site-nav-static">Guides</li>
        <CompareTab/>
        <li className="site-nav-static">Plugins</li>
        <li className="site-nav-link"><Link className="site-nav-trigger" href="/#pricing">Pricing</Link></li>
      </ul></nav>
      <div className="nav-actions"><a className="nav-github" href="https://github.com/lykeion-tech/lykeion" aria-label="Lykeion on GitHub"><img src="/github.svg" width="28" height="28" alt=""/></a><a className="nav-download" href="/download/">Download</a><a className="pill primary" href={cta}>Get started</a></div>
    </header>
  </>;
}
