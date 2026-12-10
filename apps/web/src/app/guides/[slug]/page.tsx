import Link from 'next/link';
import { ArrowLeft, ArrowUpRight } from 'lucide-react';
import { notFound } from 'next/navigation';
import { guides, type GuideSlug } from '../content';
import CompareShell from '../../compare/compare-shell';
import { guideGraph, guidePath } from '../structured-data';
import { displayDate } from '../../compare/dates';
import { JsonLdScript } from '../../json-ld';
import '../../compare/comparison.css';
import { pageMetadata } from '../../../seo';

type Props = { params: Promise<{ slug: string }> };
export function generateStaticParams() { return Object.keys(guides).map(slug => ({ slug })); }
export async function generateMetadata({ params }: Props) {
  const { slug } = await params;
  const item = guides[slug as GuideSlug];
  return item ? pageMetadata({ title: item.seoTitle, description: item.seoDescription, path: guidePath(slug as GuideSlug), type: 'article' }) : {};
}
export default async function GuidePage({ params }: Props) {
  const { slug: raw } = await params;
  const slug = raw as GuideSlug;
  const item = guides[slug];
  if (!item) notFound();
  const { table } = item;
  return <CompareShell><JsonLdScript data={guideGraph(slug, item)}/><article className="comparison">
    <Link className="comparison-back" href="/guides/"><ArrowLeft size={14} aria-hidden="true"/> All guides</Link>
    <div className="comparison-kicker">GUIDE <span>|</span> UPDATED <time dateTime={item.modified}>{displayDate(item.modified).toUpperCase()}</time></div>
    <h1>{item.title}</h1>
    <p className="comparison-intro">{item.lede}</p>
    <section><h2>{item.overviewTitle}</h2><p>{item.summary}</p></section>
    {table && <section><h2>{table.title}</h2><div className="comparison-table-wrap"><table><thead><tr>{table.head.map(heading => <th scope="col" key={heading}>{heading}</th>)}</tr></thead><tbody>{table.rows.map(row => <tr key={row[0]}><th scope="row">{row[0]}</th><td>{row[1]}</td><td>{row[2]}</td></tr>)}</tbody></table></div></section>}
    {item.sections.map(([title, ...paragraphs]) => <section key={title}><h2>{title}</h2>{paragraphs.map(paragraph => <p key={paragraph}>{paragraph}</p>)}</section>)}
    <section className="comparison-faq" id="faq"><h2>Frequently asked questions</h2>{item.faq.map(([question, answer]) => <div key={question}><h3>{question}</h3><p>{answer}</p></div>)}</section>
    <section className="comparison-sources"><h2>Related</h2><ul>{item.related.map(([label, target]) => <li key={target}>{target.startsWith('/') ? <Link href={target}>{label}</Link> : <a href={target}>{label}</a>}</li>)}</ul></section>
    <section className="comparison-sources"><h2>Sources</h2><p>Each fact comes from the source listed, checked on the date shown. Features, prices and availability can change.</p><ul>{item.sources.map(source => <li key={source.url}><a href={source.url}>{source.label} <ArrowUpRight size={12} aria-hidden="true"/></a> <span className="comparison-checked">(checked <time dateTime={source.checked}>{source.checked}</time>)</span>: {source.supports}</li>)}</ul><p>More guides: <Link href="/guides/">AI agents in science, explained</Link>.</p></section>
  </article></CompareShell>;
}
