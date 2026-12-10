import { expect, it } from 'vitest';
import { CHANGE, HOLD, LINGER, advance, createWord, hover, type Word } from './wordmark';

function run(word: Word, from: number, ms: number) {
  let busy = true;
  for (let now = from; now <= from + ms; now += 16) busy = advance(word, now, 16, false);
  return busy;
}
function sweep(word: Word) {
  word.letters.forEach((_, i) => hover(word, i, 0));
  hover(word, null, 0);
}

it('turns the hovered letter Greek and returns it after the linger', () => {
  const word = createWord(7);
  hover(word, 2, 0);
  run(word, 0, LINGER * 2);
  expect(word.letters.map(letter => letter.t)).toEqual([0, 0, 1, 0, 0, 0, 0]);
  hover(word, null, 7000);
  run(word, 7000, LINGER - 100);
  expect(word.letters[2].t).toBe(1);
  expect(run(word, 7000 + LINGER, CHANGE + 100)).toBe(false);
  expect(word.letters[2].t).toBe(0);
});

it('completes when every letter is Greek, then rests without completing again', () => {
  const word = createWord(7);
  sweep(word);
  run(word, 0, CHANGE + 100);
  expect(word.completeAt).not.toBeNull();
  run(word, CHANGE + 100, HOLD - 200);
  expect(word.blue).toBe(1);
  expect(word.letters.every(letter => letter.t === 1)).toBe(true);
  expect(run(word, CHANGE + HOLD - 100, 3000)).toBe(false);
  expect(word).toMatchObject({ completeAt: null, blue: 0 });
  expect(word.letters.every(letter => letter.t === 0)).toBe(true);
});

it('keeps the ending open while the line is held', () => {
  const word = createWord(7);
  sweep(word);
  run(word, 0, CHANGE + 100);
  word.held = true;
  run(word, CHANGE + 100, HOLD * 3);
  expect(word.completeAt).not.toBeNull();
  word.held = false;
  expect(run(word, HOLD * 4, 3000)).toBe(false);
  expect(word.completeAt).toBeNull();
});

it('swaps at once when motion is reduced', () => {
  const word = createWord(7);
  hover(word, 0, 0);
  advance(word, 16, 16, true);
  expect(word.letters[0].t).toBe(1);
});
