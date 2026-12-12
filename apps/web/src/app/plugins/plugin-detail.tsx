import Link from 'next/link';
import { ArrowLeft, ArrowUpRight } from 'lucide-react';
import PluginsShell from './plugins-shell';
import PluginIcon from './plugin-icon';
import { JsonLdScript } from '../json-ld';
import { detailGraph } from './structured-data';
import {
  accessText, connectSteps, connectionText, connectorName, findListing, getApp, getConnector, getSkill, getTeam,
  relatedApps, serverLine, skillsAttribution, tabs, type Listing, type Tab,
} from './content';
import './plugins.css';

function Meta({ rows }: { rows: [string, React.ReactNode][] }) {
  return <dl className="plugin-meta">{rows.map(([k, v]) => <div key={k}><dt>{k}</dt><dd>{v}</dd></div>)}</dl>;
}

function Header({ item, line, tagline, docs }: { item: Listing; line: string; tagline: string; docs?: { name: string; url: string } }) {
  return <header className="plugin-header">
    <PluginIcon item={item} size={72}/>
    <div>
      <h1>{item.name}</h1>
      <p className="plugin-line">{line}</p>
      <p className="plugin-tagline">{tagline}</p>
      <div className="plugin-actions">
        <a className="pill primary" href={item.addHref}>{item.ctaLabel}</a>
        {docs && <a className="plugin-docs" href={docs.url} rel="noopener noreferrer">{docs.name} docs <ArrowUpRight size={13} aria-hidden="true"/></a>}
      </div>
    </div>
  </header>;
}

function Lists({ title, items }: { title: string; items: string[] }) {
  return <section className="plugin-card"><h3>{title}</h3><ul>{items.map((i) => <li key={i}>{i}</li>)}</ul></section>;
}

function Body({ tab, slug }: { tab: Tab; slug: string }) {
  const item = findListing(tab, slug)!;
  if (tab === 'apps') {
    const app = getApp(slug)!;
    const how = connectSteps(app);
    const server = serverLine(app);
    const related = relatedApps(app);
    return <>
      <Header item={item} line={'by ' + app.creator.name + ' · ' + connectionText(app)} tagline={app.tagline} docs={{ name: app.name, url: app.policyLinks.docs }}/>
      <div className="plugin-columns"><div>
        <section><h2>Overview</h2><p>{app.description}</p></section>
        <div className="plugin-pair"><Lists title="What agents can do" items={app.capabilities}/><Lists title="Boundaries" items={app.boundaries}/></div>
        <section><h2>Example prompts</h2><ul className="plugin-prompts">{app.examplePrompts.map((p) => <li key={p}>{p}</li>)}</ul></section>
        <section><h2>How to connect</h2><ol className="plugin-steps">{how.steps.map((s) => <li key={s}>{s}</li>)}</ol>
          {how.note && <p className="plugin-note">{how.note}</p>}
          {how.link && <p><Link href={how.link}>Read the {app.name} guide</Link></p>}</section>
      </div>
      <aside className="plugin-side"><Meta rows={[
        ['Category', item.category],
        ['Connection', connectionText(app)],
        ...(server ? [[server.label, <code key="s">{server.value}</code>] as [string, React.ReactNode]] : []),
        ['Vendor', <span key="v" className="plugin-links"><a href={app.policyLinks.website}>Website</a> <a href={app.policyLinks.privacy}>Privacy policy</a> <a href={app.policyLinks.terms}>Terms</a></span>],
        ...(related.length ? [['Related', <span key="r" className="plugin-links">{related.map((r) => <Link key={r.slug} href={r.path}>{r.name}</Link>)}</span>] as [string, React.ReactNode]] : []),
      ]}/></aside></div>
    </>;
  }
  if (tab === 'teams') {
    const team = getTeam(slug)!;
    return <>
      <Header item={item} line={'by Lykeion · ' + item.category + ' stage'} tagline={item.summary}/>
      <div className="plugin-columns"><div>
        <section><h2>Overview</h2><p>{team.description}</p></section>
        <section><h2>Members</h2><ul className="plugin-members">{team.members.map((m) => <li key={m.name}><strong>{m.name}</strong><span>{m.role}</span>{m.skills.length > 0 && <small>Skills: {m.skills.join(', ')}</small>}</li>)}</ul></section>
        {team.criteria.length > 0 && <Lists title="Criteria" items={team.criteria}/>}
      </div><aside className="plugin-side"><Meta rows={[['Stage', item.category], ['Members', String(team.members.length)]]}/></aside></div>
    </>;
  }
  if (tab === 'skills') {
    const skill = getSkill(slug)!;
    return <>
      <Header item={item} line={'by K-Dense · ' + skill.domain} tagline={item.summary}/>
      <div className="plugin-columns"><div>
        <section><h2>Overview</h2><p>{skill.description}</p></section>
        <section><h2>What the skill covers</h2><ul>{skill.sections.map((s) => <li key={s}>{s}</li>)}</ul></section>
        <section className="plugin-attribution"><h2>From the K-Dense scientific skills collection</h2><p>{skillsAttribution}</p></section>
      </div><aside className="plugin-side"><Meta rows={[['Domain', skill.domain], ['Licence', skill.licence]]}/></aside></div>
    </>;
  }
  const connector = getConnector(slug)!;
  return <>
    <Header item={item} line={'by ' + connector.host + ' · ' + connector.domain} tagline={connector.purpose}/>
    <div className="plugin-columns"><div>
      <section><h2>Purpose</h2><p>{connector.purpose}</p></section>
      <section><h2>Access</h2><p>{accessText(connector)}. Agents reach {connectorName(connector.slug)} through the server’s guarded connector, and every call is recorded in the study’s Activity.</p></section>
    </div><aside className="plugin-side"><Meta rows={[['Domain', connector.domain], ['Access', accessText(connector)], ['Source host', <code key="h">{connector.host}</code>], ['Terms', <a key="t" href={connector.terms}>Terms of use</a>]]}/></aside></div>
  </>;
}

export default function PluginDetail({ tab, slug }: { tab: Tab; slug: string }) {
  const item = findListing(tab, slug)!;
  const tabInfo = tabs.find((t) => t.id === tab)!;
  return <PluginsShell><JsonLdScript data={detailGraph(item)}/>
    <article className="plugins wrap plugin-detail">
      <nav className="plugin-crumbs" aria-label="Breadcrumb"><Link href="/plugins/"><ArrowLeft size={13} aria-hidden="true"/> Plugins</Link> / {tab !== 'teams' && <><Link href={tabInfo.path}>{tabInfo.label}</Link> / </>}<span>{item.name}</span></nav>
      <Body tab={tab} slug={slug}/>
    </article></PluginsShell>;
}
