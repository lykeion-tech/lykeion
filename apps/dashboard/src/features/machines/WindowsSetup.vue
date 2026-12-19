<script lang="ts">
import { ref } from 'vue';
import type { DesktopWslBridge } from '../../../../desktop/src/daemon-types';

type Step = Parameters<Parameters<DesktopWslBridge['setup']>[0]>[0];
// Setup belongs to the PC, not to the page: it goes on when the person leaves
// the page and shows its progress when they return.
const running = ref(false);
const step = ref<Step | null>(null);
</script>
<script setup lang="ts">
import { computed, inject, onUnmounted, watch } from 'vue';
import type { WslSetupFailure } from '../../../../desktop/src/daemon-types';
import { daemonSessionKey } from '../../lib/daemon-session';
import { windowsSetupCopy as copy } from './windows-setup-copy';

const props = defineProps<{ accountId?: string }>();
// Whether Lykeion's Linux environment can run agents. Nothing shows then.
const ready = defineModel<boolean>('ready', { default: false });
const bridge = window.lykeionDesktop?.wsl;
const daemon = window.lykeionDesktop?.daemon;
const session = inject(daemonSessionKey, null);
const view = ref<keyof typeof copy.states | null>(null);
const checking = ref(false);
const failure = ref('');
const steps = Object.keys(copy.steps) as Step[];
let visit = 0;

const shown = computed(() => copy.states[view.value ?? 'no-distro']);
// Odd parts are the commands between backticks.
const parts = computed(() => shown.value.text.split('`'));
const sets = computed(() =>
  ['no-distro', 'stale-distro', 'unprotected'].includes(view.value ?? ''),
);

async function check() {
  const own = ++visit;
  checking.value = true;
  failure.value = '';
  const state = await bridge!.state().catch(() => 'no-answer' as const);
  if (own !== visit) return;
  checking.value = false;
  if (state !== 'ready') {
    view.value = state;
    ready.value = false;
    return;
  }
  // Only the daemon can tell that the distro lost its protection. It may not
  // be able to answer yet; its own status reports that.
  const found = await daemon?.refreshPrerequisites().catch(() => null);
  if (own !== visit) return;
  // Ready only once the daemon's answer is in, so the tools never flash first.
  const issue = found?.cliAvailable ? found.sandboxIssue : undefined;
  if (issue === 'wsl_interop' || issue === 'wsl_automount') view.value = 'unprotected';
  else ready.value = true;
}

// Setup restarts Linux, which stops a running daemon. On a new PC the account
// could not be connected before, because there was nowhere to keep it.
async function reconnect(before: Awaited<ReturnType<typeof snapshot>>, accountId?: string) {
  if (!before?.authenticatedUserID) await session?.update(accountId);
  // The machine page shows a daemon that did not start, with its Start button.
  else if (before.status === 'running') await daemon?.start().catch(() => null);
}
const snapshot = async () => daemon?.getSnapshot().catch(() => null);

async function setup() {
  const accountId = props.accountId;
  const before = snapshot();
  running.value = true;
  failure.value = '';
  try {
    await bridge!.setup((value) => (step.value = value));
  } catch (error) {
    const { message, state } = error as WslSetupFailure;
    if (message === 'WSL did not respond') view.value = 'no-answer';
    else if (state && state !== 'ready') view.value = state;
    else failure.value = message;
    return;
  } finally {
    running.value = false;
    step.value = null;
  }
  await check();
  await reconnect(await before, accountId);
}

// A setup started on an earlier visit has no failure to show here; asking for
// the state again shows what is left to do.
const resumed = running.value;
if (resumed) view.value = 'no-distro';
else void check();
const busy = computed(() => running.value || checking.value);
function act() {
  if (busy.value) return;
  void (sets.value ? setup() : check());
}
const stop = watch(running, (now) => {
  if (resumed && !now) {
    stop();
    void check();
  }
});
onUnmounted(() => visit++);
</script>
<template>
  <div v-if="!ready" class="windows-setup">
    <p v-if="!view" role="status">{{ copy.checking }}</p>
    <template v-else>
      <p v-if="failure" class="inline-error" role="alert">{{ failure }}</p>
      <p v-else>
        <template v-for="(part, index) in parts" :key="index"
          ><code v-if="index % 2">{{ part }}</code
          ><template v-else>{{ part }}</template></template
        >
      </p>
      <div v-if="running" class="windows-setup-progress">
        <p role="status">{{ step ? copy.steps[step] : copy.checking }}</p>
        <progress
          :value="step ? steps.indexOf(step) + 1 : 0"
          :max="steps.length"
          aria-label="Setup progress"
        />
      </div>
      <p v-else-if="checking" role="status">{{ copy.checking }}</p>
      <!-- aria-disabled, not disabled: a disabled button drops keyboard focus. -->
      <div class="windows-setup-actions">
        <button type="button" class="button primary" :aria-disabled="busy" @click="act">
          {{ failure ? copy.tryAgain : shown.button }}
        </button>
        <a :href="`${copy.guide.url}#${shown.anchor}`" target="_blank" rel="noopener noreferrer">{{
          copy.guide.label
        }}</a>
      </div>
    </template>
  </div>
</template>
<style scoped>
.windows-setup p {
  margin: 0 0 12px;
  max-width: 72ch;
}
.windows-setup code {
  overflow-wrap: anywhere;
}
.windows-setup-actions [aria-disabled='true'] {
  opacity: 0.5;
  cursor: default;
}
.windows-setup-progress progress {
  display: block;
  width: 100%;
  max-width: 320px;
  margin-bottom: 12px;
  accent-color: var(--primary);
}
.windows-setup-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
}
</style>
