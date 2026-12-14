import Link from 'next/link';
import { ArrowLeft, ArrowUpRight } from 'lucide-react';
import { compareIndex, comparisons, toolFacts, type ComparisonSlug } from './content';
import CompareShell from './compare-shell';
import { comparePath, compareIndexGraph } from './structured-data';
import { displayDate } from './dates';
import { JsonLdScript } from '../json-ld';
import './comparison.css';
import { pageMetadata } from '../../seo';

export const metadata = pageMetadata({ title: compareIndex.seoTitle, description: compareIndex.seoDescription, path: '/compare/' });

const slugs = Object.keys(comparisons) as ComparisonSlug[];

export default function CompareIndex() {
  return <CompareShell><JsonLdScript data={compareIndexGraph()}/><article className="comparison">
    <Link className="comparison-back" href="/"><ArrowLeft size={14} aria-hidden="true"/> Back</Link>
    <div className="comparison-kicker">COMPARISONS <span>|</span> UPDATED <time dateTime={compareIndex.modified}>{displayDate(compareIndex.modified).toUpperCase()}</time></div>
    <h1>Compare AI research tools.</h1>
    <p className="comparison-intro">AI research tools do different jobs: some search and screen the literature, some are analysis benches for one researcher, and some coordinate a whole team’s agents. Lykeion is an open-source (AGPL-3.0), self-hostable lab where agents carry studies through review gates. Here is where it fits next to the tools people compare it with.</p>
    <section><h2>How to choose.</h2><div className="comparison-table-wrap"><table><thead><tr><th scope="col">If you need</th><th scope="col">Look at</th><th scope="col">Comparison</th></tr></thead><tbody>{compareIndex.choose.map(([need, tool, slug]) => <tr key={tool}><th scope="row">{need}</th><td>{tool}</td><td>{slug ? <Link href={comparePath(slug)}>{tool} vs. Lykeion</Link> : <a href="https://github.com/lykeion-tech/lykeion">Lykeion on GitHub</a>}</td></tr>)}</tbody></table></div></section>
    <section className="comparison-list" id="lab-software"><h2>{compareIndex.labSoftware.title}</h2><p>{compareIndex.labSoftware.text}</p><ul>{compareIndex.labSoftware.slugs.map(slug => <li key={slug}><Link href={comparePath(slug)}>{comparisons[slug].name} vs. Lykeion <ArrowUpRight size={12} aria-hidden="true"/></Link><p>{comparisons[slug].intro}</p></li>)}</ul></section>
    <section><h2>The tools at a glance.</h2><div className="comparison-table-wrap"><table><thead><tr><th scope="col">Tool</th><th scope="col">Licence</th><th scope="col">Where it runs</th></tr></thead><tbody><tr><th scope="row">Lykeion</th><td>{toolFacts.lykeion.licence}</td><td>{toolFacts.lykeion.hosting}</td></tr>{slugs.map(slug => <tr key={slug}><th scope="row"><Link href={comparePath(slug)}>{comparisons[slug].name}</Link>{comparisons[slug].maker !== comparisons[slug].name && <span className="comparison-maker">by {comparisons[slug].maker}</span>}</th><td>{toolFacts[slug].licence}</td><td>{toolFacts[slug].hosting}</td></tr>)}</tbody></table></div><p>Each comparison page lists its sources, with the date each was checked.</p></section>
    <section className="comparison-list"><h2>All comparisons.</h2><ul>{slugs.map(slug => <li key={slug}><Link href={comparePath(slug)}>{comparisons[slug].name} vs. Lykeion <ArrowUpRight size={12} aria-hidden="true"/></Link><p>{comparisons[slug].intro}</p></li>)}</ul></section>
  </article></CompareShell>;
}
