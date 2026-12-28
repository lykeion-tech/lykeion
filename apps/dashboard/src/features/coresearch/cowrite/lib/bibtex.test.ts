import { expect, it } from 'vitest';
import { parseBibtex } from './references-formats';

it('reads an entry as a bibliography manager writes it', () => {
  const { entries, rejected } = parseBibtex(String.raw`
@comment{ignored, by = {everyone}}
@article{muller2020,
  title = {The {DNA} of sleep \& \emph{memory}},
  author = {M{\"u}ller, Anna and Vincent van Gogh and {Plato}},
  journal = "Sleep Medicine", year = 2020, doi = {https://doi.org/10.1000/ABC},
  url = {https://arxiv.org/abs/2001.00001}
}
@inproceedings(lee, title={Naps}, booktitle={Proc. Naps}, year={May 2019})`);
  expect(rejected).toEqual([]);
  expect(entries[0]).toMatchObject({
    key: 'muller2020',
    type: 'journal-article',
    title: 'The DNA of sleep & memory',
    year: 2020,
    venue: 'Sleep Medicine',
    authors: [
      { family: 'Müller', given: 'Anna' },
      { family: 'van Gogh', given: 'Vincent' },
      { family: 'Plato' },
    ],
    ids: { arxiv: '2001.00001' },
  });
  expect(entries[0]!.ids.doi?.toLowerCase()).toBe('10.1000/abc');
  expect(entries[1]).toMatchObject({
    key: 'lee',
    type: 'proceedings-article',
    year: 2019,
    venue: 'Proc. Naps',
    authors: [],
  });
});

it('says which entries it left out and why, and still reads the rest', () => {
  const { entries, rejected } = parseBibtex(`
@misc{a, title={First}}
@misc{a, title={Again}}
@misc{b, year={2020}}
@misc{c, title={Dated}, year={forthcoming}}
@misc{d, title={Last}}
@misc{e, title={Never closed`);
  expect(entries.map((e) => e.key)).toEqual(['a', 'd']);
  expect(rejected.map((r) => [r.entry, r.reason])).toEqual([
    ['a', 'duplicate-in-file'],
    ['b', 'no-title'],
    ['c', 'bad-year'],
    ['@misc{e, title={Never closed', 'unparseable'],
  ]);
});
