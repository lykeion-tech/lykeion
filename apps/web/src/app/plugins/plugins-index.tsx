'use client';

import Link from 'next/link';
import { useSearchParams } from 'next/navigation';
import { Suspense, useState } from 'react';
import { ArrowRight, Search } from 'lucide-react';
import PluginIcon from './plugin-icon';
import { filterListings, tabs, type Listing, type Tab } from './listing';

export type IndexProps = {
  tab: Tab;
  items: Listing[];
  featured: Listing[];
  categories: string[];
  counts: Record<Tab, number>;
  updatedAt: string;
  notice?: string;
};

function Row({ item }: { item: Listing }) {
  return <li className="plugin-row">
    <Link className="plugin-row-main" href={item.path}>
      <PluginIcon item={item} size={40}/>
      <span className="plugin-row-text"><span><strong>{item.name}</strong> <span className="plugin-by">by {item.creator}</span></span><small>{item.summary}</small></span>
    </Link>
    <a className="plugin-add" href={item.addHref}>Add</a>
  </li>;
}

export function IndexBody({ tab, items, featured, categories, counts, updatedAt, notice, initialQ = '', initialCategory = '' }: IndexProps & { initialQ?: string; initialCategory?: string }) {
  const [q, setQ] = useState(initialQ);
  const [category, setCategory] = useState(initialCategory);
  const noun = tabs.find((t) => t.id === tab)!.noun;
  const filtering = q.trim() !== '' || category !== '';
  const shown = filterListings(items, q, category);
  const sync = (nextQ: string, nextCategory: string) => {
    const params = new URLSearchParams();
    if (nextQ.trim()) params.set('q', nextQ.trim());
    if (nextCategory) params.set('category', nextCategory);
    const query = params.toString();
    window.history.replaceState(null, '', window.location.pathname + (query ? '?' + query : ''));
  };
  const pick = (next: string) => { setCategory(next); sync(q, next); };
  const groups = categories.map((c) => ({ name: c, rows: items.filter((i) => i.category === c) })).filter((g) => g.rows.length > 0);
  return <div className="plugins wrap">
    <div className="plugins-kicker">LIBRARY <span>|</span> UPDATED <time dateTime={updatedAt}>{updatedAt}</time></div>
    <div className="plugins-head">
      <h1>Plugins</h1>
      <nav className="plugins-tabs" aria-label="Plugin types">{tabs.map((t) =>
        <Link key={t.id} href={t.path} aria-current={t.id === tab ? 'page' : undefined}>{t.label} <span>{counts[t.id]}</span></Link>)}</nav>
    </div>
    <div className="plugins-pills" role="group" aria-label="Category">
      <button type="button" aria-pressed={category === ''} onClick={() => pick('')}>All</button>
      {categories.map((c) => <button type="button" key={c} aria-pressed={category === c} onClick={() => pick(c)}>{c}</button>)}
    </div>
    <label className="plugins-search"><Search size={16} aria-hidden="true"/>
      <input type="search" value={q} placeholder={'Search ' + counts[tab] + ' ' + noun + '…'} aria-label={'Search ' + noun}
        onChange={(e) => { setQ(e.target.value); sync(e.target.value, category); }}/>
      <span className="plugins-count" aria-live="polite">Showing {shown.length} of {items.length}</span>
    </label>
    {!filtering && <section className="plugins-featured" aria-label="Featured"><h2>Featured</h2>
      <ul>{featured.map((item) => <li key={item.slug}><Link href={item.path}>
        <PluginIcon item={item} size={52}/><strong>{item.name}</strong><span className="plugin-by">by {item.creator}</span><p>{item.summary}</p>
      </Link></li>)}</ul></section>}
    {!filtering && groups.map((g) => <section className="plugins-group" key={g.name}>
      <div className="plugins-group-head"><h2>{g.name}</h2>
        {g.rows.length > 6 && <a href={'?category=' + encodeURIComponent(g.name)} onClick={(e) => { e.preventDefault(); pick(g.name); }}>See all {g.rows.length} <ArrowRight size={14} aria-hidden="true"/></a>}</div>
      <ul className="plugins-list">{g.rows.slice(0, 6).map((item) => <Row key={item.slug} item={item}/>)}</ul></section>)}
    {filtering && (shown.length > 0
      ? <ul className="plugins-list plugins-flat">{shown.map((item) => <Row key={item.slug} item={item}/>)}</ul>
      : <p className="plugins-empty">No {noun} match “{q.trim() || category}”.</p>)}
    {notice && <p className="plugins-notice">{notice}</p>}
  </div>;
}

function Filtered(props: IndexProps) {
  const params = useSearchParams();
  const category = params?.get('category') ?? '';
  return <IndexBody {...props} initialQ={params?.get('q') ?? ''} initialCategory={props.categories.includes(category) ? category : ''}/>;
}

export default function PluginsIndex(props: IndexProps) {
  return <Suspense fallback={<IndexBody {...props}/>}><Filtered {...props}/></Suspense>;
}
