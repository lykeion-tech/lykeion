<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { ApiError } from '../../../../api/client';
import { useLibraryMutations, useWorkspaceMCPServers } from '../../../../api/library';
import { errorCode, usePluginMutations, usePlugins } from '../../../../api/plugins';
import { useWorkspaces } from '../../../../api/queries';
import { workspaceId } from '../../../../api/session';
import { notify } from '../../../../state/notice';
import Icon from '../../../../ui/Icon.vue';
import Modal from '../../../../ui/Modal.vue';
import {
  authText,
  findPluginApp,
  isGoogleApp,
  isManager,
  messageFor,
  missingFieldText,
  tenantHint,
  otherUnconnectedGoogleApps,
  pluginPath,
  pluginsPath,
  runsText,
  serverText,
  statusOf,
  statusText,
  storageNote,
  validTenant,
} from './plugins-model';

const props = defineProps<{ slug: string }>();
const route = useRoute();
const router = useRouter();
const plugins = usePlugins();
const workspaces = useWorkspaces();
const servers = useWorkspaceMCPServers();
const mutations = usePluginMutations();
const library = useLibraryMutations();

const app = computed(() => findPluginApp(props.slug));
const state = computed(() => plugins.data.value?.plugins.find((p) => p.slug === props.slug));
const status = computed(() => (app.value ? statusOf(app.value, state.value) : 'not_connected'));
const manager = computed(() =>
  isManager(workspaces.data.value?.find((w) => w.id === workspaceId.value)?.role),
);
const kind = computed(() => app.value?.connection.kind);
const connection = computed(() => app.value?.connection);
const oauth = computed(() => (connection.value?.kind === 'oauth' ? connection.value : null));
const keyed = computed(() =>
  connection.value?.kind === 'key'
    ? connection.value.fields.map((f) => ({
        id: f.id,
        label: f.label,
        hint: f.hint,
        docsUrl: f.docsUrl,
        optional: !!f.optional,
      }))
    : connection.value?.kind === 'local'
      ? connection.value.secretFields.map((f) => ({
          id: f.id,
          label: f.label,
          hint: f.hint,
          docsUrl: f.docsUrl,
          optional: false,
        }))
      : [],
);
const credentials = computed(() => kind.value === 'key' || kind.value === 'local');
const requirements = computed(() =>
  connection.value?.kind === 'oauth' || connection.value?.kind === 'local'
    ? (connection.value.requirements ?? [])
    : [],
);
const saved = computed(() => new Set(state.value?.saved_fields ?? []));
const googleBlocked = computed(
  () => oauth.value?.client === 'google' && plugins.data.value?.google_configured === false,
);
const needsTenant = computed(() => !!oauth.value?.tenant);
const server = computed(() => servers.data.value?.find((s) => s.plugin_slug === props.slug));

const fields = reactive<Record<string, string>>({});
const tenant = ref('');
const busy = ref(false);
const error = ref('');
const confirming = ref(false);
const filled = computed(() =>
  Object.fromEntries(Object.entries(fields).filter(([, v]) => v.trim() !== '')),
);
const tenantOk = computed(() => !needsTenant.value || validTenant(tenant.value));
// A required field must be typed now, or already saved: on first connect nothing is saved, so every
// required field is needed, while a connected plugin keeps a saved field that is left blank.
const missingRequired = computed(() =>
  keyed.value.some(
    (f) => !f.optional && !saved.value.has(f.id) && (fields[f.id] ?? '').trim() === '',
  ),
);
const noToken = computed(
  () =>
    status.value === 'not_connected' &&
    keyed.value.length > 0 &&
    keyed.value.every((f) => f.optional),
);

// The saved tenant is not a secret: prefill it so Reconnect works, and let a manager change it.
watch(
  () => state.value?.tenant,
  (saved) => {
    if (saved && !tenant.value) tenant.value = saved;
  },
  { immediate: true },
);
const justConnected = ref(false);
watch(
  () => props.slug,
  () => {
    justConnected.value = false;
  },
);
// Coming back from the vendor's sign-in: ?connected=1 is announced once and dropped; ?error=<code> stays on screen.
watch(
  () => route.query.connected,
  (value) => {
    if (value !== '1') return;
    justConnected.value = true;
    notify(`${app.value?.name ?? 'Plugin'} connected.`);
    void router.replace({ query: { ...route.query, connected: undefined } });
  },
  { immediate: true },
);
const states = computed(() => new Map((plugins.data.value?.plugins ?? []).map((p) => [p.slug, p])));
const nextGoogleApps = computed(() =>
  justConnected.value &&
  manager.value &&
  app.value &&
  isGoogleApp(app.value) &&
  !googleBlocked.value
    ? otherUnconnectedGoogleApps(app.value.slug, states.value)
    : [],
);
const returned = computed(() =>
  app.value && typeof route.query.error === 'string' && route.query.error
    ? messageFor(app.value, route.query.error)
    : '',
);
// A typed tenant that is not just the label is explained inline; an empty field shows nothing.
const tenantError = computed(() =>
  needsTenant.value && manager.value ? tenantHint(tenant.value) : '',
);
const shownError = computed(() => error.value || tenantError.value || returned.value);

const fail = (e: unknown) => {
  if (!app.value) {
    error.value = '';
    return;
  }
  const code = errorCode(e);
  error.value =
    code === 'missing_field'
      ? missingFieldText(keyed.value, e instanceof ApiError ? e.body.field : undefined)
      : messageFor(app.value, code, e instanceof ApiError ? e.status : 0);
};
const isHttps = (url: string) => {
  try {
    return new URL(url).protocol === 'https:';
  } catch {
    return false;
  }
};
async function connect() {
  const a = app.value;
  if (!a || busy.value) return;
  error.value = '';
  if (!tenantOk.value) {
    error.value = messageFor(a, 'invalid_tenant');
    return;
  }
  busy.value = true;
  try {
    const { authorize_url } = await mutations.startOAuth(
      a.slug,
      needsTenant.value ? tenant.value : undefined,
    );
    // Leave only for an https authorize URL: never javascript:, data: or plain http.
    if (!isHttps(authorize_url)) {
      error.value = messageFor(a, '');
      busy.value = false;
      return;
    }
    window.location.href = authorize_url;
  } catch (e) {
    fail(e);
    busy.value = false;
  }
}
async function save() {
  const a = app.value;
  if (!a || busy.value) return;
  error.value = '';
  busy.value = true;
  const wasConnected = status.value !== 'not_connected';
  try {
    await mutations.saveCredentials(a.slug, {
      expected_revision: state.value?.revision ?? 0,
      fields: filled.value,
    });
    for (const k of Object.keys(fields)) delete fields[k];
    notify(wasConnected ? `${a.name} saved.` : `${a.name} connected.`);
  } catch (e) {
    fail(e);
  } finally {
    busy.value = false;
  }
}
async function disconnect() {
  const a = app.value;
  if (!a || busy.value) return;
  error.value = '';
  busy.value = true;
  // Close the confirmation now: the lists are read again after the DELETE,
  // and the page should not keep asking while that happens.
  confirming.value = false;
  try {
    await mutations.disconnect(a.slug, state.value?.revision ?? 0);
    notify(`${a.name} disconnected.`);
  } catch (e) {
    fail(e);
  } finally {
    busy.value = false;
  }
}
async function toggleAvailability() {
  const s = server.value;
  if (!s || busy.value) return;
  error.value = '';
  busy.value = true;
  try {
    await library.setAvailability('mcp', s.id, {
      revision: s.policy_revision,
      enabled: !s.policy_enabled,
    });
  } catch (e) {
    fail(e);
  } finally {
    busy.value = false;
  }
}
const day = (iso: string) =>
  new Date(iso).toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' });
const iconSrc = (icon: string) => `${import.meta.env.BASE_URL}${icon.replace(/^\//, '')}`;
</script>
<template>
  <section v-if="app" class="plugin" :data-app="app.slug">
    <RouterLink class="back" :to="pluginsPath"
      ><Icon name="back" :size="14" />Back to Plugins</RouterLink
    >
    <header class="head">
      <img class="icon" :src="iconSrc(app.icon)" alt="" width="52" height="52" />
      <div class="title">
        <h2>{{ app.name }}</h2>
        <span class="status" :data-status="status"
          ><i class="dot" aria-hidden="true" />{{ statusText(status) }}</span
        >
        <p class="tagline">{{ app.tagline }}</p>
      </div>
      <div class="actions">
        <a class="button" :href="app.policyLinks.docs" target="_blank" rel="noopener noreferrer"
          >Docs ↗</a
        >
        <template v-if="manager && oauth">
          <button
            class="button primary"
            :disabled="busy || googleBlocked || (needsTenant && !tenantOk)"
            @click="connect"
          >
            {{ status === 'not_connected' ? `Connect ${app.name}` : 'Reconnect' }}
          </button>
        </template>
        <button
          v-if="manager && status !== 'not_connected'"
          class="button"
          :disabled="busy"
          @click="confirming = true"
        >
          Disconnect
        </button>
      </div>
    </header>

    <p v-if="status === 'needs_reconnect'" class="band" role="status">
      {{ app.name }} stopped accepting Lykeion's sign-in. Reconnect to resume.
    </p>
    <p v-if="shownError && !(credentials && manager)" class="inline-error" role="alert">
      {{ shownError }}
    </p>
    <p v-if="googleBlocked" class="note">This server has no Google sign-in app configured.</p>
    <div v-if="nextGoogleApps.length" class="next-google" role="status">
      <span>Connect other Google apps:</span>
      <span class="next-google-links">
        <RouterLink
          v-for="other in nextGoogleApps"
          :key="other.slug"
          class="button"
          :to="pluginPath(other.slug)"
          >Connect {{ other.name }}</RouterLink
        >
      </span>
    </div>

    <template v-if="kind === 'cli-guided' && connection?.kind === 'cli-guided'">
      <h3>Set up in your own agent CLI</h3>
      <div class="setting-box guide">
        <ol>
          <li v-for="step in connection.steps" :key="step">{{ step }}</li>
        </ol>
        <p class="meta">Supported clients: {{ connection.supportedClients.join(', ') }}</p>
        <p class="meta">
          Server URL: <code>{{ connection.url }}</code>
        </p>
      </div>
    </template>
    <template v-else>
      <h3>Connection</h3>
      <div class="setting-box">
        <div v-if="serverText(app)" class="app-row">
          <span class="name">{{ serverText(app)!.label }}</span
          ><span class="value code">{{ serverText(app)!.value }}</span>
        </div>
        <div class="app-row">
          <span class="name">Auth method</span><span class="value">{{ authText(app) }}</span>
        </div>
        <div class="app-row">
          <span class="name">Runs</span><span class="value">{{ runsText(app) }}</span>
        </div>
        <div v-if="state?.connected_by && status !== 'not_connected'" class="app-row">
          <span class="name">Connected by</span
          ><span class="value"
            >{{ state.connected_by
            }}<template v-if="state.connected_at"> on {{ day(state.connected_at) }}</template></span
          >
        </div>
        <div v-if="needsTenant && oauth?.tenant" class="app-row">
          <label class="name" for="plugin-tenant"
            >{{ oauth.tenant.label }}<small>{{ oauth.tenant.hint }}</small></label
          >
          <input
            v-if="manager"
            id="plugin-tenant"
            :value="tenant"
            class="input"
            aria-label="Tenant"
            autocomplete="off"
            placeholder="acme-bio"
            @input="tenant = ($event.target as HTMLInputElement).value"
          />
          <span v-else-if="state?.tenant" class="value">{{ state.tenant }}.benchling.com</span>
        </div>
        <p class="band-note">{{ storageNote(app) }}</p>
      </div>
      <ul v-if="requirements.length" class="requirements" aria-label="Requirements">
        <li v-for="r in requirements" :key="r">{{ r }}</li>
      </ul>

      <template v-if="credentials && manager">
        <h3>{{ status === 'not_connected' ? 'Credentials' : 'Replace credentials' }}</h3>
        <form class="setting-box fields" @submit.prevent="save">
          <div v-for="f in keyed" :key="f.id" class="app-row field">
            <label class="name" :for="`field-${f.id}`"
              >{{ f.label }}<small>{{ f.hint }}</small></label
            >
            <input
              :id="`field-${f.id}`"
              :value="fields[f.id] ?? ''"
              class="input"
              type="password"
              autocomplete="off"
              :aria-label="f.label"
              :placeholder="saved.has(f.id) ? 'Saved — enter a new value to replace' : ''"
              @input="fields[f.id] = ($event.target as HTMLInputElement).value"
            />
          </div>
          <p v-if="shownError" class="inline-error" role="alert">{{ shownError }}</p>
          <div class="app-row">
            <span class="name" />
            <button v-if="noToken" type="button" class="button" :disabled="busy" @click="save">
              Connect without a token
            </button>
            <button
              class="button primary"
              type="submit"
              :disabled="busy || missingRequired || Object.keys(filled).length === 0"
            >
              Save
            </button>
          </div>
        </form>
      </template>

      <h3>Workspace availability</h3>
      <div class="setting-box">
        <div class="app-row">
          <span class="name">Use {{ app.name }} in this workspace's studies</span>
          <button
            class="auto-link"
            role="switch"
            :aria-label="`Use ${app.name} in this workspace's studies`"
            :aria-checked="server?.policy_enabled === true"
            :disabled="!manager || status === 'not_connected' || !server || busy"
            @click="toggleAvailability"
          >
            <span />
          </button>
        </div>
      </div>
      <p v-if="!manager" class="note">
        Only workspace owners and admins can connect {{ app.name }} or change its availability.
      </p>
      <p v-else-if="status === 'not_connected' || !server" class="note">
        Connect {{ app.name }} to change its availability.
      </p>
    </template>

    <h3>What agents can access</h3>
    <div class="setting-box access">
      <ul>
        <li v-for="c in app.capabilities.slice(0, 3)" :key="c">{{ c }}</li>
      </ul>
      <p class="meta">Every call is recorded in the study's Activity.</p>
      <p class="meta links">
        <a :href="app.policyLinks.privacy" target="_blank" rel="noopener noreferrer"
          >{{ app.name }} privacy policy ↗</a
        >
        <a :href="app.policyLinks.terms" target="_blank" rel="noopener noreferrer"
          >{{ app.name }} terms ↗</a
        >
      </p>
    </div>

    <Modal v-if="confirming" :title="`Disconnect ${app.name}`" @close="confirming = false">
      <section class="confirm">
        <h2>Disconnect {{ app.name }}?</h2>
        <p>Studies stop using it immediately and the stored credentials are deleted.</p>
        <footer>
          <button class="button" @click="confirming = false">Cancel</button>
          <button class="button danger" :disabled="busy" @click="disconnect">Disconnect</button>
        </footer>
      </section>
    </Modal>
  </section>
  <section v-else class="plugin">
    <RouterLink class="back" :to="pluginsPath">Back to Plugins</RouterLink>
    <p class="note">Plugin not found.</p>
  </section>
</template>
<style scoped src="../integration-settings.css"></style>
<style scoped>
.plugin {
  max-width: 760px;
}
.back {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--muted);
  font-size: 13px;
  text-decoration: none;
  margin-bottom: 16px;
}
.head {
  display: flex;
  align-items: flex-start;
  gap: 16px;
  margin-bottom: 20px;
}
.icon {
  border-radius: 12px;
  flex: none;
}
.title {
  flex: 1;
  min-width: 0;
}
.title h2 {
  margin: 0 12px 4px 0;
  display: inline;
}
.tagline {
  margin: 4px 0 0;
  color: var(--muted);
  font-size: 14px;
}
.actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 8px;
}
h3 {
  font-size: 14px;
  font-weight: 600;
  line-height: 20px;
  margin: 24px 2px 12px;
}
.status {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--muted);
  font-size: 13px;
}
.dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: currentColor;
}
/* Text stays on theme tokens for contrast; only the dot carries the status colour. */
.status[data-status='connected'],
.status[data-status='needs_reconnect'] {
  color: var(--text);
}
.status[data-status='connected'] .dot {
  background: #1a7f4b;
}
.status[data-status='needs_reconnect'] .dot {
  background: #d97706;
}
.band {
  color: var(--text);
  background: color-mix(in srgb, #d97706 14%, transparent);
  border: 1px solid #d97706;
  border-radius: 10px;
  padding: 10px 14px;
  font-size: 14px;
}
.next-google {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-top: 12px;
  padding: 10px 14px;
  border: 1px solid color-mix(in srgb, #1a7f4b 45%, var(--border));
  background: color-mix(in srgb, #1a7f4b 10%, transparent);
  border-radius: 10px;
  font-size: 14px;
}
.next-google-links {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.band-note,
.meta,
.note {
  color: var(--muted);
  font-size: 13px;
  line-height: 18px;
}
.band-note {
  margin: 0;
  padding: 12px 16px;
  border-top: 1px solid var(--border);
}
.note {
  margin: 10px 2px 0;
}
.meta {
  margin: 8px 16px;
}
.links {
  display: flex;
  gap: 16px;
}
.value {
  color: var(--muted);
  text-align: right;
  min-width: 0;
  overflow-wrap: anywhere;
}
.code {
  font-family: var(--mono, monospace);
  font-size: 12px;
}
.app-row + .app-row {
  border-top: 1px solid var(--border);
}
.input {
  flex: 0 1 280px;
  min-width: 0;
  height: 34px;
  padding: 0 10px;
  background: var(--bg, transparent);
  color: inherit;
  border: 1px solid var(--border);
  border-radius: 8px;
  font: inherit;
}
.guide ol,
.access ul,
.requirements {
  margin: 0;
  padding: 14px 16px 14px 36px;
  font-size: 14px;
  line-height: 20px;
}
.requirements {
  color: var(--muted);
  font-size: 13px;
}
.auto-link {
  position: relative;
  width: 40px;
  height: 22px;
  flex: none;
  border-radius: 11px;
  border: 0;
  background: var(--border);
  cursor: pointer;
}
.auto-link span {
  position: absolute;
  top: 2px;
  left: 2px;
  width: 18px;
  height: 18px;
  border-radius: 50%;
  background: #fff;
  transition: transform 0.12s;
}
.auto-link[aria-checked='true'] {
  background: #1a7f4b;
}
.auto-link[aria-checked='true'] span {
  transform: translateX(18px);
}
.auto-link:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.confirm {
  padding: 20px;
  max-width: 420px;
}
.confirm h2 {
  margin: 0 0 8px;
  font-size: 16px;
}
.confirm footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 16px;
}
</style>
