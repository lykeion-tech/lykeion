import { readFileSync } from 'node:fs';

export const { version } = JSON.parse(
  readFileSync(new URL('../../package.json', import.meta.url), 'utf8'),
) as { version: string };

// "What's new" card titles per release; a bugfix release missing here ships
// without cards, so the dialog never opens.
const cards: Record<string, string[]> = {
  '0.2.3': ['Run on more agents'],
  '0.2.5': ['Run on Hermes Agent'],
  '0.2.6': ['Plans for your lab', 'Jev in the Lab plan'],
  '0.2.7': ['Plugins for your research apps', 'Manage billing in Settings'],
  '0.2.8': ['Share a chat', 'Findings first'],
  '0.2.9': ['Performance improvements and UI refinements'],
  '0.2.10': ['Prove theorems with Lean', 'Check proofs with Lean'],
  '0.2.11': ['Import your agents', 'Choose your built-in agents', 'Write papers faster in Cowrite'],
  '0.2.12': [
    'Choose the model for a study',
    'Run on Grok Build',
    'Share a machine with an API key',
  ],
};
export const releaseCards = cards[version];
