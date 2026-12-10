import Link from 'next/link';
import { ArrowLeft, ArrowUpRight } from 'lucide-react';
import { guides, guidesIndex, type GuideSlug } from './content';
import CompareShell from '../compare/compare-shell';
import { guidePath, guidesIndexGraph } from './structured-data';
import { displayDate } from '../compare/dates';
import { JsonLdScript } from '../json-ld';
import '../compare/comparison.css';
import { pageMetadata } from '../../seo';

export const metadata = pageMetadata({ title: guidesIndex.seoTitle, description: guidesIndex.seoDescription, path: '/guides/' });

const slugs = Object.keys(guides) as GuideSlug[];

export default function GuidesIndex() {
  return <CompareShell><JsonLdScript data={guidesIndexGraph()}/><article className="comparison">
    <Link className="comparison-back" href="/"><ArrowLeft size={14} aria-hidden="true"/> Back</Link>
    <div className="comparison-kicker">GUIDES <span>|</span> UPDATED <time dateTime={guidesIndex.modified}>{displayDate(guidesIndex.modified).toUpperCase()}</time></div>
    <h1>{guidesIndex.h1}</h1>
    <p className="comparison-intro">{guidesIndex.lede}</p>
    <section><h2>{guidesIndex.chooseTitle}</h2><div className="comparison-table-wrap"><table><thead><tr><th scope="col">If you want to know</th><th scope="col">Read</th><th scope="col">Guide</th></tr></thead><tbody>{guidesIndex.choose.map(([need, read, slug]) => <tr key={slug}><th scope="row">{need}</th><td>{read}</td><td><Link href={guidePath(slug)}>{guides[slug].title}</Link></td></tr>)}</tbody></table></div></section>
    <section><h2>The guides at a glance.</h2><div className="comparison-table-wrap"><table><thead><tr><th scope="col">Guide</th><th scope="col">Type</th><th scope="col">The question it answers</th></tr></thead><tbody>{slugs.map(slug => <tr key={slug}><th scope="row"><Link href={guidePath(slug)}>{guides[slug].title}</Link></th><td>{guides[slug].kind}</td><td>{guides[slug].question}</td></tr>)}</tbody></table></div></section>
    <section className="comparison-list"><h2>All guides.</h2><ul>{slugs.map(slug => <li key={slug}><Link href={guidePath(slug)}>{guides[slug].title} <ArrowUpRight size={12} aria-hidden="true"/></Link><p>{guides[slug].intro}</p></li>)}</ul></section>
  </article></CompareShell>;
}
