import { ref } from 'vue';
import { useQueryClient } from '@tanstack/vue-query';
import { api, ApiError } from '../../api/client';
import { keys } from '../../api/keys';
import type { DecisionItem } from '../../api/types';

// Answers a Decision, in Decisions and on a proof's page alike.
export function useDecide() {
  const client = useQueryClient();
  const busy = ref(false);
  let latest = 0;
  // Answers why it was refused, once what it changed is read again. Callers
  // send nothing while busy.
  async function decide(
    item: DecisionItem,
    option: string,
    guidance?: string,
  ): Promise<Error | undefined> {
    const own = ++latest;
    busy.value = true;
    let failure: Error | undefined;
    try {
      await api('POST', `/api/decisions/${item.id}/decide`, {
        option,
        ...(guidance ? { guidance } : {}),
      });
    } catch (e) {
      failure = e as Error;
    }
    try {
      // An answer about a proof may have been taken though its response was lost.
      if (!failure || isConflict(failure) || (item.proof_title && !isRefusal(failure)))
        await refresh(item);
    } finally {
      // Another answer may have started since a page freed busy for its next proof.
      if (own === latest) busy.value = false;
    }
    return failure;
  }
  function refresh({ workspace_id: ws, card_id: card, proof_title: proof }: DecisionItem) {
    return Promise.all(
      [
        keys.decisionsAll(ws),
        keys.decisionCount(ws),
        ...(proof && card ? [keys.proof(ws, card), keys.proofs(ws), keys.card(ws, card)] : []),
      ].map((queryKey) => client.invalidateQueries({ queryKey })),
    );
  }
  return { busy, decide };
}

// The server said no and changed nothing. A conflict isn't one: this very answer
// may have been taken before.
export const isRefusal = (e: Error) =>
  e instanceof ApiError && e.status >= 400 && e.status < 500 && ![408, 409].includes(e.status);
export const isConflict = (e: Error) => e instanceof ApiError && e.status === 409;
