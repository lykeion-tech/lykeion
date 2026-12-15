import type { RunMessage } from '../../api/types';
import { activitySteps, transcriptBlocks, visibleTranscriptMessages } from '../runs/run-transcript';
import type { ShareEntry } from './api';

// What a shared snapshot keeps of one run attempt, as the run card shows it
// (RunTurn.vue). It is the TypeScript side of the server's share.RunEntries
// and exists only to pin the two together; the dashboard never sends it.
export function runEntries(
  messages: RunMessage[],
  attempt: number,
  joinChunks: boolean,
): ShareEntry[] {
  const shown = visibleTranscriptMessages(messages.filter((m) => m.attempt === attempt)).filter(
    (m) => m.type !== 'thinking',
  );
  const entries: ShareEntry[] = [];
  for (const block of transcriptBlocks(shown, { joinText: joinChunks })) {
    if (block.kind === 'text') {
      const text = block.text.trim();
      if (text) entries.push({ type: 'text', text });
    } else if (block.kind === 'activity') {
      const titles = activitySteps(block.messages)
        .filter((s) => s.tool)
        .map((s) => s.title);
      if (titles.length) entries.push({ type: 'steps', titles });
    }
  }
  return entries;
}
