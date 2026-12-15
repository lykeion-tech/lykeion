import { expect, it } from 'vitest';
import { parseMarkdownBlocks, renderMarkdown } from './markdown';

it('links plain DOI references without changing existing links or code', () => {
  const text =
    'DOI:10.3390/math5030039, doi:10.3758/s13423-015-0947-8 and 10.1002/sim.8086. [source](https://example.com) `10.1234/code`';
  for (const html of [
    renderMarkdown(text).html,
    renderMarkdown(text, true, true).html,
    parseMarkdownBlocks(text)
      .map((b) => b.html ?? '')
      .join(''),
  ]) {
    expect(html).toContain('href="https://doi.org/10.3390/math5030039"');
    expect(html).toContain('href="https://doi.org/10.3758/s13423-015-0947-8"');
    expect(html).toContain('href="https://doi.org/10.1002/sim.8086"');
    expect(html).toContain('href="https://example.com"');
    expect(html).toContain(
      '<a href="https://doi.org/10.1234/code" target="_blank" rel="noopener noreferrer"><code>10.1234/code</code></a>',
    );
  }
});

it('links PubMed and arXiv ids, bare-DOI links, and leaves other code and links alone', () => {
  const text =
    'PMID: 31345678 and arXiv:2104.01234v2. [Smith 2020](10.1038/x1) `not a doi` ' +
    '[10.1038/y](https://example.com/z)';
  for (const html of [
    renderMarkdown(text).html,
    renderMarkdown(text, true, true).html,
    parseMarkdownBlocks(text)
      .map((b) => b.html ?? '')
      .join(''),
  ]) {
    expect(html).toContain('href="https://pubmed.ncbi.nlm.nih.gov/31345678/"');
    expect(html).toContain('href="https://arxiv.org/abs/2104.01234v2"');
    expect(html).toContain(
      '<a href="https://doi.org/10.1038/x1" target="_blank" rel="noopener noreferrer">Smith 2020</a>',
    );
    expect(html).not.toContain('](');
    expect(html).toContain('<code>not a doi</code>');
    expect(html).toContain(
      '<a href="https://example.com/z" target="_blank" rel="noopener noreferrer">10.1038/y</a>',
    );
  }
  expect(renderMarkdown('```\n[a](10.1234/b)\n```').html).toContain('[a](10.1234/b)');
});
