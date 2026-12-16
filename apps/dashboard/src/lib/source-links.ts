export type SourceLinkKind = 'DOI' | 'PubMed' | 'arXiv' | 'GEO' | 'SRA' | 'ENA' | 'link';
export interface SourceLink {
  url: string;
  kind: SourceLinkKind;
  label: string;
}

// Drops trailing prose punctuation and a closing bracket the DOI never opened.
export function trimDoi(doi: string) {
  doi = doi.replace(/[.,;:]+$/, '');
  for (const [open, close] of ['()', '[]'] as const) {
    const count = (c: string) => doi.split(c).length - 1;
    while (doi.endsWith(close) && count(close) > count(open)) doi = doi.slice(0, -1);
  }
  return doi;
}

const NCBI = 'https://www.ncbi.nlm.nih.gov';
const rules: [RegExp, SourceLinkKind, (m: string) => string][] = [
  [
    /^(?:doi:\s*|https:\/\/doi\.org\/)?(10\.\d{4,9}\/\S+)$/i,
    'DOI',
    (m) => `https://doi.org/${trimDoi(m)}`,
  ],
  [/^pmid[:\s]\s*(\d+)$/i, 'PubMed', (m) => `https://pubmed.ncbi.nlm.nih.gov/${m}/`],
  [/^arxiv:\s*(\d{4}\.\d{4,5}(?:v\d+)?)$/i, 'arXiv', (m) => `https://arxiv.org/abs/${m}`],
  [/^((?:GSE|GSM|GPL|GDS)\d+)$/, 'GEO', (m) => `${NCBI}/geo/query/acc.cgi?acc=${m}`],
  [/^((?:SRR|SRX|SRP|SRS)\d+)$/, 'SRA', (m) => `${NCBI}/sra/${m}`],
  [/^(PRJNA\d+)$/, 'SRA', (m) => `${NCBI}/bioproject/${m}`],
  [/^((?:ERR|ERX|ERP|PRJEB)\d+)$/, 'ENA', (m) => `https://www.ebi.ac.uk/ena/browser/view/${m}`],
  [/^(https:\/\/\S+)$/i, 'link', (m) => m],
];

export function sourceLink(id: string): SourceLink | null {
  const label = id.trim();
  for (const [re, kind, url] of rules) {
    const m = re.exec(label);
    if (m) return { url: url(m[1]), kind, label };
  }
  return null;
}

export function sourceLinkName(link: SourceLink, title?: string): string {
  return `${title || link.label}, ${link.kind}, opens in a new tab`;
}
