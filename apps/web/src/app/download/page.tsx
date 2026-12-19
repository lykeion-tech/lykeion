'use client';

import Link from 'next/link';
import SiteFooter from '../site-footer';
import SiteHeader from '../site-header';
import RemoteCLI from './remote-cli';
import { ArrowUpRight, Download, Monitor } from 'lucide-react';
import { downloads } from './platform';
import { useDownloadPlatform, useLatestRelease } from './hooks';
import './download.css';
import { releasesUrl as release } from './release';

export default function DownloadPage() {
  const latest = useLatestRelease();
  const current = useDownloadPlatform();
  // Until a release carries the installer, the page shows no Windows heading or row.
  const available = downloads.filter(item => item.id !== 'win-x64' || latest?.files['win-x64']?.['.exe']);
  const recommended = available.find(item => item.id === current);
  return <>
    <SiteHeader/>
    <main className="download-page"><section className="download-hero"><div className="download-wrap download-grid"><div className="download-intro"><span className="download-kicker">DESKTOP APP</span><h1>{recommended ? `Download Lykeion for ${recommended.name}` : 'Download Lykeion'}</h1><p>The desktop app comes with the agent daemon, so a supported agent CLI such as Claude Code, Codex or OpenCode on this computer can connect to your lab.</p><a className="pill primary download-main-action" href={recommended ? (latest?.files[recommended.id]?.[recommended.formats[0]] ?? release) : '#all-downloads'}><Download size={16} aria-hidden="true"/>{recommended ? `Download for ${recommended.name}` : 'Choose your download'}</a><div className="download-release">{latest && <>{latest.tag} <span>·</span> Released {new Date(latest.date).toLocaleDateString('en-US', { year: 'numeric', month: 'short', day: 'numeric', timeZone: 'UTC' })} <span>·</span></>} <a href={latest ? `${release}/tag/${latest.tag}` : release}>What’s new <ArrowUpRight size={12} aria-hidden="true"/></a></div>{current === 'win-x64' && latest?.files['win-x64']?.['.exe'] && <p className="download-note">Windows may warn that this new app is unrecognized: choose More info, check the publisher, then Run anyway. <Link href="/docs/windows-setup/#install">How to check</Link></p>}</div><div className="download-list" id="all-downloads"><div className="download-list-head"><strong>All downloads</strong><a href={release}>All releases <ArrowUpRight size={12} aria-hidden="true"/></a></div>{available.map(item => <div className={`download-row${current === item.id ? ' current' : ''}`} key={item.id}><div className="download-row-name"><Monitor size={16} aria-hidden="true"/><span>{item.name}</span>{current === item.id && <small>This computer</small>}</div><div className="download-formats">{item.formats.map(format => latest?.files[item.id]?.[format] ? <a href={latest.files[item.id]![format]} key={format} aria-label={`${item.name} ${format}`}>{format}</a> : null)}</div></div>)}</div></div></section><RemoteCLI/></main>
    <SiteFooter/>
  </>;
}
