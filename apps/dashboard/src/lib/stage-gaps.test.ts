import { expect, it } from 'vitest';
import { stageGapNote } from './stage-gaps';

it('asks who works the stages whose built-in Team is off', () => {
  expect(stageGapNote([])).toBe('');
  expect(stageGapNote(['grounding'])).toBe(
    'Choose an agent or Team for Grounding, or leave that stage out.',
  );
  expect(stageGapNote(['grounding', 'hypotheses'])).toBe(
    'Choose an agent or Team for Grounding and Hypotheses, or leave those stages out.',
  );
  expect(stageGapNote(['grounding', 'hypotheses', 'validation'])).toBe(
    'Choose an agent or Team for Grounding, Hypotheses and Validation, or leave those stages out.',
  );
});
