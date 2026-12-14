<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { useQueryClient } from '@tanstack/vue-query';
import { api, ApiError } from '../../../api/client';
import { keys } from '../../../api/keys';
import { useMembers, usePlan, useWorkspaces } from '../../../api/queries';
import { workspaceId } from '../../../api/session';
import type { Plan } from '../../../api/types';
import Modal from '../../../ui/Modal.vue';

type Period = 'month' | 'year';
// US dollars a month. A year costs ten months.
const prices = { group: 39, lab: 79 };
const names = { researcher: 'Researcher', group: 'Group', lab: 'Lab', enterprise: 'Enterprise' };
const offers = [
  { id: 'group', people: 'Up to 5 people' },
  { id: 'lab', people: 'Up to 10 people' },
] as const;

const route = useRoute();
const router = useRouter();
const client = useQueryClient();
const query = usePlan();
const workspaces = useWorkspaces();
const plan = computed(() => (query.data.value?.on ? query.data.value : undefined));
const owner = computed(
  () => workspaces.data.value?.find((w) => w.id === workspaceId.value)?.role === 'owner',
);
const period = ref<Period>('month');
const chosen = computed(() => offers.find((o) => o.id === route.query.plan)?.id);
const busy = ref(false);
const error = ref('');
const note = ref('');
const link = ref('');
const asking = ref(false);
let visit = 0;
let request: { plan: string; period: Period; request_key: string } | undefined;

watch(
  () => route.query.period,
  (value) => {
    if (value === 'month' || value === 'year') period.value = value;
  },
  { immediate: true },
);
watch(
  workspaceId,
  () => {
    visit++;
    request = undefined;
    busy.value = asking.value = false;
    error.value = note.value = link.value = '';
  },
  { flush: 'sync' },
);
onUnmounted(() => visit++);

const buttons: Record<string, HTMLElement> = {};
const keep = (id: string) => (el: unknown) => {
  if (el) buttons[id] = el as HTMLElement;
};
const offered = computed(() => owner.value && plan.value?.plan === 'researcher');
watch(
  [chosen, offered],
  async ([id, shown]) => {
    if (!id || !shown) return;
    await nextTick();
    buttons[id]?.focus();
  },
  { immediate: true },
);

// Runs one request to Stripe's side of the server for the workspace shown.
async function act(
  action: string,
  body?: object,
  method = 'POST',
): Promise<{ url?: string } | undefined> {
  if (busy.value) return;
  const workspace = workspaceId.value;
  const started = visit;
  busy.value = true;
  error.value = note.value = link.value = '';
  try {
    const answer = await api<{ url?: string }>(
      method,
      `/api/workspaces/${workspace}/plan/${action}`,
      body,
    );
    return started === visit ? answer : undefined;
  } catch (e) {
    if (started !== visit) return;
    error.value = (e as Error).message;
    // Without a clear refusal the purchase may exist, so the next click asks for the same one.
    if (e instanceof ApiError && e.status < 500) {
      request = undefined;
      void client.invalidateQueries({ queryKey: keys.plan(workspace) });
    }
  } finally {
    if (started === visit) busy.value = false;
  }
}
function follow(url: string | undefined) {
  if (!url) return;
  if (!url.startsWith('https://')) {
    error.value = "Stripe's page could not be opened. Try again.";
    return;
  }
  if (window.lykeionDesktop) {
    link.value = url;
    request = undefined;
  } else window.location.assign(url);
}
async function buy(id: string) {
  if (request?.plan !== id || request.period !== period.value)
    request = { plan: id, period: period.value, request_key: crypto.randomUUID() };
  follow((await act('checkout', request))?.url);
}
// Opens Stripe's billing page at one step; without a step, its home page lists the invoices.
async function manage(flow?: 'plan' | 'payment' | 'cancel') {
  follow((await act('portal', flow && { flow }))?.url);
}

async function setJev(on: boolean) {
  asking.value = false;
  const workspace = workspaceId.value;
  const fresh = (await act('jev', { on }, 'PUT')) as Plan | undefined;
  if (fresh) client.setQueryData(keys.plan(workspace), fresh);
}

// Coming back from paying: ask Stripe once instead of waiting for its notification.
watch(
  () => owner.value && route.query.checkout === 'done',
  async (back) => {
    if (!back) return;
    const workspace = workspaceId.value;
    const { checkout: _, ...rest } = route.query;
    const fresh = (await act('refresh')) as Plan | undefined;
    if (fresh) {
      client.setQueryData(keys.plan(workspace), fresh);
      if (fresh.plan === 'researcher')
        note.value =
          'Stripe has not confirmed the payment yet. This page changes as soon as it does.';
    }
    if (route.query.checkout) void router.replace({ path: route.path, query: rest });
  },
  { immediate: true },
);

const amount = (id: 'group' | 'lab', per: Period) =>
  per === 'year' ? `$${prices[id] * 10} a year` : `$${prices[id]} a month`;
const people = computed(() => {
  const p = plan.value;
  if (!p) return '';
  const invited = p.pending ? `, ${p.pending} invited` : '';
  return `${p.members} of ${p.seats} ${p.seats === 1 ? 'person' : 'people'}${invited}`;
});
const until = computed(() => {
  const at = plan.value?.cancel_at ?? plan.value?.period_end;
  if (!at) return '';
  return ` · ${plan.value?.cancel_at ? 'ends' : 'renews'} ${day(at)}`;
});
const apple = computed(() => plan.value?.seller === 'apple');
const members = useMembers();
const owners = computed(() =>
  (members.data.value ?? [])
    .filter((m) => m.role === 'owner')
    .map((m) => m.name || m.email)
    .join(', '),
);
const day = (at: string) =>
  new Date(at).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', year: 'numeric' });
const paid = computed(() => {
  const id = plan.value?.plan;
  return id === 'group' || id === 'lab' ? id : undefined;
});
</script>
<template>
  <section aria-label="Billing">
    <p v-if="error" class="inline-error" role="alert">{{ error }}</p>
    <p v-if="note" class="plan-note" role="status">{{ note }}</p>
    <p v-if="query.isError.value" class="inline-error" role="alert">
      Could not load the plan: {{ query.error.value?.message }}
      <button type="button" class="text-button" @click="query.refetch()">Retry</button>
    </p>
    <p v-else-if="!plan" class="plan-note" role="status">Loading…</p>
    <template v-else>
      <div class="setting-box">
        <div class="setting-row">
          <span
            >{{ names[plan.plan]
            }}<template v-if="owner && apple && paid"> · Billed by Apple</template
            ><template v-else-if="owner && paid && plan.period">
              · {{ amount(paid, plan.period) }}</template
            ><small>{{ people }}{{ owner ? until : '' }}</small></span
          >
          <a
            v-if="owner && apple && paid"
            class="button"
            href="https://apps.apple.com/account/subscriptions"
            target="_blank"
            rel="noopener noreferrer"
            >Manage with Apple</a
          >
          <button
            v-else-if="owner && paid"
            type="button"
            class="button"
            :disabled="busy"
            @click="manage('plan')"
          >
            Adjust plan
          </button>
          <a
            v-else-if="owner && plan.plan === 'enterprise'"
            class="button"
            href="https://app.lykeion.tech/contact-sales/"
            target="_blank"
            rel="noopener noreferrer"
            >Contact us</a
          >
        </div>
        <div v-if="plan.jev.available" class="setting-row">
          <span
            >Jev<small id="plan-jev">Reviews your lab's studies without a TypeSafe key.</small
            ><small v-if="plan.jev.on && plan.jev.used !== undefined"
              >{{ plan.jev.used.toLocaleString('en-US') }} of
              {{ plan.jev.limit?.toLocaleString('en-US') }} requests used this month</small
            ></span
          >
          <button
            v-if="owner"
            type="button"
            class="jev-switch"
            role="switch"
            aria-label="Jev"
            aria-describedby="plan-jev"
            :aria-checked="plan.jev.on"
            @click="plan.jev.on ? setJev(false) : (asking = true)"
          >
            <span />
          </button>
          <span v-else class="jev-state">{{ plan.jev.on ? 'On' : 'Off' }}</span>
        </div>
        <div v-if="link" class="setting-row">
          <span>Stripe's page opens in your browser.</span>
          <a class="button primary" :href="link" target="_blank" rel="noopener noreferrer"
            >Continue to Stripe</a
          >
        </div>
      </div>
      <p v-if="!owner" class="plan-note">
        Only owners can change the plan<template v-if="owners">: {{ owners }}</template
        >.
      </p>
      <template v-if="owner && paid && !apple">
        <h3 class="plan-heading">Payment</h3>
        <div class="setting-box">
          <div class="setting-row">
            <span
              >Payment method<small>The card and billing address used for renewals.</small></span
            >
            <button type="button" class="button" :disabled="busy" @click="manage('payment')">
              Update
            </button>
          </div>
          <div class="setting-row">
            <span>Invoices<small>Download past invoices and receipts.</small></span>
            <button type="button" class="button" :disabled="busy" @click="manage()">
              View invoices
            </button>
          </div>
        </div>
        <template v-if="!plan.cancel_at">
          <h3 class="plan-heading">Cancellation</h3>
          <div class="setting-box">
            <div class="setting-row">
              <span
                >Cancel plan<small
                  >The workspace keeps {{ names[paid] }}
                  {{
                    plan.period_end
                      ? `until ${day(plan.period_end)}`
                      : 'until the paid period ends'
                  }}, then moves to Researcher.</small
                ></span
              >
              <button
                type="button"
                class="button danger-text"
                aria-label="Cancel plan"
                :disabled="busy"
                @click="manage('cancel')"
              >
                Cancel
              </button>
            </div>
          </div>
        </template>
      </template>
      <template v-if="offered">
        <fieldset class="plan-period">
          <legend>Billing period</legend>
          <label
            ><input
              type="radio"
              name="plan-period"
              value="month"
              :checked="period === 'month'"
              @change="period = 'month'"
            />Monthly</label
          >
          <label
            ><input
              type="radio"
              name="plan-period"
              value="year"
              :checked="period === 'year'"
              @change="period = 'year'"
            />Yearly <span>2 months free</span></label
          >
        </fieldset>
        <div class="plan-offers">
          <div
            v-for="offer in offers"
            :key="offer.id"
            class="plan-offer"
            :class="{ chosen: chosen === offer.id }"
          >
            <h4>{{ names[offer.id] }}</h4>
            <p class="plan-price">{{ amount(offer.id, period) }}</p>
            <p>
              {{
                period === 'year'
                  ? `$${prices[offer.id] * 2} less than paying monthly`
                  : `or ${amount(offer.id, 'year')}`
              }}
            </p>
            <p>{{ offer.people }}</p>
            <button
              :ref="keep(offer.id)"
              type="button"
              class="button primary"
              :aria-label="`Get ${names[offer.id]}, billed ${period}ly`"
              :disabled="busy"
              @click="buy(offer.id)"
            >
              Get {{ names[offer.id] }}
            </button>
          </div>
        </div>
        <p class="plan-note">One price for the whole workspace. Excluding tax.</p>
      </template>
    </template>
    <Modal v-if="asking" class="jev-modal" title="Turn on Jev?" @close="asking = false">
      <div class="jev-dialog">
        <h2>Turn on Jev?</h2>
        <p>
          Jev will review every study in this workspace whose owner has no TypeSafe key. The study's
          content, including attached images, is sent to TypeSafe AI, Inc. in the United States,
          under Lykeion's key. You can turn it off at any time.
        </p>
        <footer>
          <button type="button" class="button" @click="asking = false">Cancel</button>
          <button type="button" class="button primary" @click="setJev(true)">Turn on</button>
        </footer>
      </div>
    </Modal>
  </section>
</template>
<style scoped>
.setting-box,
.plan-offer {
  background: var(--input);
  border: 1px solid var(--border);
  border-radius: 12px;
}
.setting-row {
  min-height: 64px;
  padding: 14px 16px;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px 20px;
  font-size: 14px;
}
.setting-row + .setting-row {
  border-top: 1px solid var(--border);
}
.setting-row > span {
  flex: 1 1 200px;
}
.setting-row small {
  display: block;
  margin-top: 4px;
  color: var(--muted);
  font-size: 13px;
  line-height: 18px;
}
.setting-row > .jev-state {
  flex: none;
  color: var(--muted);
}
.jev-switch {
  flex: none;
  width: 32px;
  height: 20px;
  padding: 2px;
  border-radius: 10px;
  border: 1px solid var(--muted);
  background: var(--input);
  color: var(--muted);
  cursor: pointer;
}
.jev-switch span {
  display: block;
  height: 14px;
  width: 14px;
  border-radius: 50%;
  background: currentColor;
}
.jev-switch[aria-checked='true'] {
  background: var(--text);
  color: var(--surface);
  border-color: var(--text);
}
.jev-switch[aria-checked='true'] span {
  margin-left: auto;
}
.jev-modal {
  width: 460px;
}
.jev-dialog {
  padding: 20px;
}
.jev-dialog h2 {
  margin: 0;
  font-size: 18px;
  font-weight: 600;
}
.jev-dialog p {
  margin: 12px 0 20px;
  font-size: 14px;
  line-height: 22px;
  color: var(--muted);
}
.jev-dialog footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
.plan-period {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 20px;
  margin: 32px 2px 12px;
  padding: 0;
  border: 0;
  font-size: 14px;
}
.plan-period legend {
  float: left;
  margin-right: 20px;
  font-weight: 600;
}
.plan-period label {
  display: flex;
  align-items: center;
  gap: 6px;
}
.plan-period label span {
  color: var(--muted);
  font-size: 13px;
}
.plan-offers {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(220px, 100%), 1fr));
  gap: 12px;
}
.plan-offer {
  padding: 16px;
  font-size: 13px;
  line-height: 20px;
  color: var(--muted);
}
.plan-offer.chosen {
  border-color: var(--primary);
}
.plan-offer h4 {
  margin: 0;
  font-size: 14px;
  font-weight: 600;
  color: var(--text);
}
.plan-offer .plan-price {
  margin: 4px 0 0;
  font-size: 20px;
  line-height: 28px;
  color: var(--text);
}
.plan-offer p {
  margin: 0;
}
.plan-offer .button {
  margin-top: 16px;
}
.plan-heading {
  margin: 32px 2px 12px;
  font-size: 14px;
  font-weight: 600;
  line-height: 20px;
}
.danger-text {
  color: var(--error-text);
}
.plan-note {
  margin: 12px 2px;
  font-size: 13px;
  line-height: 20px;
  color: var(--muted);
}
</style>
