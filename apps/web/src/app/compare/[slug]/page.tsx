import Link from 'next/link';
import { ArrowLeft, ArrowUpRight } from 'lucide-react';
import { notFound } from 'next/navigation';
import { comparisons, type ComparisonSlug } from '../content';
import CompareShell from '../compare-shell';
import { comparePath, comparisonGraph } from '../structured-data';
import { displayDate } from '../dates';
import { JsonLdScript } from '../../json-ld';
import '../comparison.css';
import { pageMetadata } from '../../../seo';

type Props = { params: Promise<{ slug: string }> };
export function generateStaticParams() { return Object.keys(comparisons).map(slug => ({ slug })); }
export async function generateMetadata({ params }: Props) {
  const { slug } = await params;
  const item = comparisons[slug as ComparisonSlug];
  return item ? pageMetadata({ title: item.title, description: item.intro, path: comparePath(slug as ComparisonSlug), type: 'article' }) : {};
}
export default async function ComparisonPage({ params }: Props) {
  const { slug: raw } = await params;
  const slug = raw as ComparisonSlug;
  const item = comparisons[slug];
  if (!item) notFound();
  return <CompareShell><JsonLdScript data={comparisonGraph(slug, item)}/><article className="comparison">
    <Link className="comparison-back" href="/compare/"><ArrowLeft size={14} aria-hidden="true"/> All comparisons</Link>
    <div className="comparison-kicker">COMPARISON <span>|</span> UPDATED <time dateTime={item.modified}>{displayDate(item.modified).toUpperCase()}</time></div>
    <h1>{item.title}</h1>
    <p className="comparison-intro">{item.lede}</p>
    <p className="comparison-dates">First published <time dateTime={item.published}>{displayDate(item.published)}</time>. Last updated <time dateTime={item.modified}>{displayDate(item.modified)}</time>.</p>
    <div className={`comparison-art comparison-art-${slug}`} aria-label={`${item.name} and Lykeion`}><div className="comparison-mark"><img src={item.icon} alt=""/><span>{item.name}</span></div><span className="comparison-versus">vs.</span><div className="comparison-mark"><img src="/lykeion.svg" alt=""/><span>Lykeion</span></div></div>
    <section><h2>{item.overviewTitle}</h2><p>{item.summary}</p></section>
    <section><h2>{item.tableTitle}</h2><div className="comparison-table-wrap"><table><caption>{item.name}{item.maker === item.name ? '' : ` (${item.maker})`} and Lykeion. Checked {displayDate(item.sources[0].checked)}; sources are listed below.</caption><thead><tr><th scope="col"> </th><th scope="col">{item.name}</th><th scope="col">Lykeion</th></tr></thead><tbody>{item.rows.map(row => <tr key={row[0]}><th scope="row">{row[0]}</th><td>{row[1]}</td><td>{row[2]}</td></tr>)}</tbody></table></div></section>
    {item.sections.map(([title, ...paragraphs]) => <section key={title}><h2>{title}</h2>{paragraphs.map(paragraph => <p key={paragraph}>{paragraph}</p>)}</section>)}
    <section className="comparison-faq" id="faq"><h2>Frequently asked questions</h2>{item.faq.map(([question, answer]) => <div key={question}><h3>{question}</h3><p>{answer}</p></div>)}</section>
    <section className="comparison-sources"><h2>Sources</h2><p>Each fact about {item.name} comes from its maker’s own page or repository, checked on the date shown. Features, prices and availability can change.</p><ul>{item.sources.map(source => <li key={source.url}><a href={source.url}>{source.label} <ArrowUpRight size={12} aria-hidden="true"/></a> <span className="comparison-checked">(checked <time dateTime={source.checked}>{source.checked}</time>)</span>: {source.supports}</li>)}</ul><p>More comparisons: <Link href="/compare/">how to choose an AI research tool</Link>.</p></section>
  </article></CompareShell>;
}
