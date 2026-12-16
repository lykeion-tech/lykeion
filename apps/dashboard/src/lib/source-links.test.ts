import { expect, it } from 'vitest';
import { sourceLink, sourceLinkName } from './source-links';

const doi = ['DOI', 'https://doi.org/10.1038/x'];
it.each([
  ['doi:10.1038/x', ...doi],
  ['DOI: 10.1038/x', ...doi],
  ['https://doi.org/10.1038/x', ...doi],
  [' 10.1038/x ', ...doi],
  ['10.1038/x.', ...doi],
  ['doi:10.1038/x,', ...doi],
  ['10.1002/(SICI)1097', 'DOI', 'https://doi.org/10.1002/(SICI)1097'],
  ['pmid:31345678', 'PubMed', 'https://pubmed.ncbi.nlm.nih.gov/31345678/'],
  ['PMID 31345678', 'PubMed', 'https://pubmed.ncbi.nlm.nih.gov/31345678/'],
  ['arxiv:2104.01234v2', 'arXiv', 'https://arxiv.org/abs/2104.01234v2'],
  ['arXiv:2104.01234', 'arXiv', 'https://arxiv.org/abs/2104.01234'],
  ['GSE12345', 'GEO', 'https://www.ncbi.nlm.nih.gov/geo/query/acc.cgi?acc=GSE12345'],
  ['SRR123', 'SRA', 'https://www.ncbi.nlm.nih.gov/sra/SRR123'],
  ['PRJNA1', 'SRA', 'https://www.ncbi.nlm.nih.gov/bioproject/PRJNA1'],
  ['ERR9', 'ENA', 'https://www.ebi.ac.uk/ena/browser/view/ERR9'],
  ['https://example.org/data', 'link', 'https://example.org/data'],
])('links %s', (input, kind, url) => {
  expect(sourceLink(input)).toMatchObject({ kind, url });
});

it.each(['notGSE123x', 'GSE12x', 'data.csv', 'fit.json', '', 'http://example.org'])(
  'does not link %j',
  (input) => {
    expect(sourceLink(input)).toBeNull();
  },
);

it('names the link for assistive technology', () => {
  const link = sourceLink('pmid:1')!;
  expect(sourceLinkName(link, 'A title')).toBe('A title, PubMed, opens in a new tab');
  expect(sourceLinkName(link)).toBe('pmid:1, PubMed, opens in a new tab');
});
