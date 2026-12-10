// Timing for the footer wordmark: which letters are Greek, and for how long. No DOM, so it can be tested.
export const CHANGE = 620;
export const LINGER = 3200;
export const HOLD = 4200;

type Letter = { t: number; to: 0 | 1; hot: boolean; until: number };
export type Word = { letters: Letter[]; completeAt: number | null; held: boolean; blue: number };

export function createWord(count: number): Word {
  return { letters: Array.from({ length: count }, () => ({ t: 0, to: 0, hot: false, until: 0 })), completeAt: null, held: false, blue: 0 };
}

const towards = (value: number, target: number, step: number) => value < target ? Math.min(target, value + step) : Math.max(target, value - step);

export function hover(word: Word, index: number | null, now: number) {
  word.letters.forEach((letter, i) => {
    if (i === index) { letter.to = 1; letter.hot = true; }
    else if (letter.hot) { letter.hot = false; letter.until = now + LINGER; }
  });
}

/** Moves the word on by `dt` milliseconds. Returns whether another frame is needed. */
export function advance(word: Word, now: number, dt: number, instant: boolean) {
  const { letters } = word;
  if (word.completeAt === null && letters.every(letter => letter.to === 1 && letter.t === 1)) word.completeAt = now;
  if (word.completeAt !== null && now - word.completeAt > HOLD && !word.held && !letters.some(letter => letter.hot)) {
    word.completeAt = null;
    letters.forEach((letter, i) => { letter.until = now + i * 90; });
    // The first letter leaves in this frame, or the next one would find seven Greek letters and complete again.
    letters[0].to = 0;
  }
  for (const letter of letters) {
    if (letter.to === 1 && !letter.hot && word.completeAt === null && now > letter.until) letter.to = 0;
    letter.t = towards(letter.t, letter.to, instant ? 1 : dt / CHANGE);
  }
  word.blue = towards(word.blue, word.completeAt === null ? 0 : 1, instant ? 1 : dt / 700);
  return word.blue > 0 || letters.some(letter => letter.t > 0 || letter.to === 1);
}
