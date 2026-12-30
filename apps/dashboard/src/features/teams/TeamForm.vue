<script setup lang="ts">
import SelectPicker from '../../ui/SelectPicker.vue';
import { computed, ref } from 'vue';
import { useRouter } from 'vue-router';
import { useQueryClient } from '@tanstack/vue-query';
import Icon from '../../ui/Icon.vue';
import Modal from '../../ui/Modal.vue';
import TeamsView from './TeamsView.vue';
import { backendLabel } from '../../lib/backends';
import { teamStages } from '../../lib/studies';
import { api } from '../../api/client';
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import {
  useAgents,
  useConnectorLibrary,
  useMe,
  useSkillLibrary,
  useWorkspaceMCPServers,
} from '../../api/queries';

type Conn = {
  kind: 'catalogue' | 'workspace' | 'url' | 'command';
  name: string;
  value: string;
  env: string;
};
type Slot = {
  name: string;
  agent: string;
  role: string;
  skills: string[];
  connectors: Conn[];
  /** The skills that came with the chosen agent, which leave with it. */
  copied: string[];
  loading: boolean;
  notice: string;
};

const MAX_MEMBERS = 12;
const MAX_CRITERIA = 10;
const core = [
  'Does the work cite where its facts came from?',
  'Does it answer what the researcher asked?',
  "Does it say what it couldn't do?",
];
const memberName = /^[a-z][a-z0-9-]{0,31}$/;
const secretEnv = /(key|token|secret|password|passwd|credential|auth)/i;

const router = useRouter();
const client = useQueryClient();
const me = useMe();
const agents = useAgents();
const skills = useSkillLibrary();
const catalogue = useConnectorLibrary();
const workspaceConnectors = useWorkspaceMCPServers();

const name = ref('');
const description = ref('');
const domain = ref('');
const stage = ref('');
const leader = ref({ agent: '', role: '' });
const auditor = ref({ agent: '', role: '' });
const blank = (): Slot => ({
  name: '',
  agent: '',
  role: '',
  skills: [],
  connectors: [],
  copied: [],
  loading: false,
  notice: '',
});
const members = ref<Slot[]>([blank()]);
const criteria = ref<string[]>([]);
const steps = ref(12);
const busy = ref(false);
const error = ref('');

// A private agent is offered only to its owner, as the server also decides.
const usable = computed(() =>
  (agents.data.value ?? []).filter(
    (a) => !a.archived_at && (a.visibility === 'workspace' || a.owner_id === me.data.value?.id),
  ),
);

const agentById = (id: string) => usable.value.find((a) => a.id === id);

function connectorProblem(c: Conn): string {
  if (c.kind === 'workspace')
    return workspaceConnectors.data.value?.some((item) => item.id === c.value) ? '' : 'unavailable';
  if (c.kind === 'catalogue')
    return catalogue.data.value?.some((item) => item.name === c.name) ? '' : 'unavailable';
  if (!c.name.trim()) return 'name';
  if (c.kind === 'url') {
    try {
      const u = new URL(c.value);
      return u.protocol === 'https:' && u.host ? '' : 'url';
    } catch {
      return 'url';
    }
  }
  const bin = c.value.trim().split(/\s+/)[0] ?? '';
  if (!bin || bin.includes('/') || bin.includes('..')) return 'command';
  return envPairs(c).some(([k]) => secretEnv.test(k)) ? 'env' : '';
}
const envPairs = (c: Conn) =>
  c.env
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean)
    .map((l) => [l.split('=')[0]!.trim(), l.slice(l.indexOf('=') + 1)] as [string, string]);

// Lean checks a proof, so a proof Team has no auditor.
const audited = computed(() => stage.value !== 'proof');
const names = computed(() => members.value.map((m) => m.name));
const problem = computed(() => {
  if (!name.value.trim()) return 'Name the Team.';
  if (!leader.value.agent || !leader.value.role.trim())
    return 'The leader needs an agent and a role.';
  if (audited.value && (!auditor.value.agent || !auditor.value.role.trim()))
    return 'The auditor needs an agent and a role.';
  for (const m of members.value) {
    if (!memberName.test(m.name)) return 'A member name is lowercase letters, digits and hyphens.';
    if (
      names.value.filter((n) => n === m.name).length > 1 ||
      m.name === 'leader' ||
      m.name === 'auditor'
    )
      return `The member name ${m.name} is used twice.`;
    if (!m.agent || !m.role.trim()) return `${m.name} needs an agent and a role.`;
    if (m.loading) return `Loading ${m.name}'s skills…`;
    if (m.skills.some((name) => !skills.data.value?.some((item) => item.name === name)))
      return `Check ${m.name}'s unavailable skills.`;
    if (m.connectors.some((c) => connectorProblem(c))) return `Check ${m.name}'s connectors.`;
  }
  if (audited.value && criteria.value.some((c) => !c.trim() || c.length > 200))
    return 'Each criterion is 1 to 200 characters.';
  if (!(steps.value >= 1 && steps.value <= 50)) return 'Steps per column is 1 to 50.';
  return '';
});
const canCreate = computed(() => !problem.value && !busy.value);

const label = (s: string) => `${s[0]!.toUpperCase()}${s.slice(1)}`;
const harnessName = backendLabel;

// Starts a member with its agent's skills, as the agent's Customize page shows them.
async function copySkills(m: Slot) {
  const id = m.agent;
  // Another agent was chosen, or this one was chosen twice and has its answer.
  const stale = () => m.agent !== id || !m.loading;
  m.skills = m.skills.filter((s) => !m.copied.includes(s));
  m.copied = [];
  m.notice = '';
  m.loading = true;
  try {
    const [own] = await Promise.all([
      api<{ skills: string[]; teams: { skills: string[] | null }[] }>(
        'GET',
        `/api/agents/${id}/customize`,
      ),
      skills.data.value ? undefined : skills.refetch(),
    ]);
    if (stale()) return;
    const library = skills.data.value;
    if (!library) throw new Error('no skill library');
    const names = (own.teams[0] ? own.teams[0].skills : own.skills) ?? [];
    // A Team's own skills are not in the library, so another Team can't select them.
    const missing = names.filter((n) => !library.some((s) => s.name === n));
    m.copied = names.filter((n) => !missing.includes(n) && !m.skills.includes(n));
    m.skills.push(...m.copied);
    if (missing.length) m.notice = `Not in the skill library, so not added: ${missing.join(', ')}.`;
  } catch {
    if (!stale()) m.notice = "Could not load this agent's skills. Add them below.";
  } finally {
    if (m.agent === id) m.loading = false;
  }
}

function addConnector(m: Slot, pick: string) {
  if (!pick) return;
  if (pick.startsWith('workspace:')) {
    const id = pick.slice(10);
    const item = workspaceConnectors.data.value?.find((c) => c.id === id);
    if (item) m.connectors.push({ kind: 'workspace', name: item.name, value: item.id, env: '' });
    return;
  }
  const kind = pick === 'url' || pick === 'command' ? pick : 'catalogue';
  m.connectors.push({ kind, name: kind === 'catalogue' ? pick : '', value: '', env: '' });
}

async function create() {
  if (!canCreate.value) return;
  busy.value = true;
  error.value = '';
  const workspace = workspaceId.value;
  const slot = (
    s: { name?: string; agent: string; role: string; skills?: string[]; connectors?: Conn[] },
    fallback: string,
  ) => ({
    name: s.name ?? fallback,
    role: s.role.trim(),
    agent_id: s.agent,
    skills: s.skills ?? [],
    connectors: (s.connectors ?? []).map((c) =>
      c.kind === 'workspace'
        ? { name: c.name, workspace: c.value }
        : c.kind === 'catalogue'
          ? { name: c.name, catalogue: c.name }
          : c.kind === 'url'
            ? { name: c.name.trim(), url: c.value.trim() }
            : {
                name: c.name.trim(),
                command: c.value.trim().split(/\s+/),
                ...(c.env.trim() ? { env: Object.fromEntries(envPairs(c)) } : {}),
              },
    ),
  });
  try {
    const made = await api<{ id: string }>('POST', '/api/teams', {
      name: name.value.trim(),
      description: description.value.trim(),
      domain: domain.value.trim(),
      stage: stage.value,
      leader: slot(leader.value, 'leader'),
      ...(audited.value ? { auditor: slot(auditor.value, 'auditor') } : {}),
      members: members.value.map((m) => slot(m, m.name)),
      criteria: audited.value ? criteria.value.map((c) => c.trim()) : [],
      steps: steps.value,
    });
    await Promise.all([
      client.invalidateQueries({ queryKey: keys.packs(workspace) }),
      client.invalidateQueries({ queryKey: keys.agents(workspace) }),
    ]);
    await router.push('/teams/' + made.id);
  } catch (e) {
    error.value = (e as Error).message;
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <TeamsView />
  <Modal title="Create Team" class="team-editor" @close="router.push('/teams')">
    <form class="team-form" @submit.prevent="create">
      <header class="team-editor-heading">
        <div>
          <h1>Create Team</h1>
          <p>
            {{
              audited
                ? 'Create a scientific Team with a leader, members and an independent auditor.'
                : 'Create a Team that works on proofs, with a leader and members.'
            }}
          </p>
        </div>
        <button type="button" class="icon-button" aria-label="Close" @click="router.push('/teams')">
          <Icon name="close" :size="18" />
        </button>
      </header>
      <div class="team-editor-body hide-scrollbar">
        <div class="team-identity">
          <div class="team-avatar" aria-hidden="true"><Icon name="team" :size="24" /></div>
          <div class="team-identity-fields">
            <label for="team-name">Name</label>
            <input
              id="team-name"
              v-model="name"
              autofocus
              aria-label="Team name"
              placeholder="e.g. Computational Biology Team"
              maxlength="64"
            />
            <label for="team-description">Description</label>
            <input
              id="team-description"
              v-model="description"
              aria-label="Description"
              placeholder="Describe what this Team is responsible for..."
            />
          </div>
        </div>
        <h2>Leader Agent</h2>
        <p class="section-description">
          The leader coordinates the Team and chooses who works next.
        </p>
        <div class="slot">
          <SelectPicker align="end"
            ><select v-model="leader.agent" aria-label="Leader agent">
              <option value="" disabled>Choose an agent</option>
              <option v-for="a in usable" :key="a.id" :value="a.id">{{ a.name }}</option>
            </select></SelectPicker
          >
          <small v-if="agentById(leader.agent)">{{
            harnessName(agentById(leader.agent)!.harness)
          }}</small>
          <textarea
            v-model="leader.role"
            aria-label="Leader role"
            placeholder="Role description: what the leader decides and who it names for each step"
          />
        </div>

        <h2>Additional Members</h2>
        <p class="section-description">
          Agents the leader can call on, with their roles and scientific tools.
        </p>
        <div v-for="(m, i) in members" :key="i" class="slot team-member">
          <div class="row">
            <input
              v-model="m.name"
              aria-label="Member name"
              placeholder="Name, for example bioinformatician"
              maxlength="32"
            />
            <SelectPicker align="end"
              ><select v-model="m.agent" aria-label="Member agent" @change="copySkills(m)">
                <option value="" disabled>Choose an agent</option>
                <option v-for="a in usable" :key="a.id" :value="a.id">{{ a.name }}</option>
              </select></SelectPicker
            >
            <button
              type="button"
              class="button"
              :disabled="members.length < 2"
              :aria-label="`Remove member ${i + 1}`"
              @click="members.splice(i, 1)"
            >
              <Icon name="close" :size="14" />
            </button>
          </div>
          <small v-if="agentById(m.agent)">{{ harnessName(agentById(m.agent)!.harness) }}</small>
          <textarea
            v-model="m.role"
            aria-label="Member role"
            placeholder="Role description (the leader reads it)"
          />
          <div class="row chips">
            <span class="muted">Skills</span>
            <SelectPicker
              ><select
                aria-label="Add skill"
                @change="
                  (e) => {
                    const t = e.target as HTMLSelectElement;
                    if (t.value && !m.skills.includes(t.value)) m.skills.push(t.value);
                    t.value = '';
                  }
                "
              >
                <option value="">+ skill</option>
                <option v-for="s in skills.data.value ?? []" :key="s.name" :value="s.name">
                  {{ s.name }}
                </option>
              </select></SelectPicker
            >
            <button
              v-for="s in m.skills"
              :key="s"
              type="button"
              class="button chip"
              :aria-label="`Remove skill ${s}`"
              @click="m.skills.splice(m.skills.indexOf(s), 1)"
            >
              {{ s }} ×
            </button>
          </div>
          <small v-if="m.loading || m.notice" role="status">{{
            m.loading ? "Loading this agent's skills…" : m.notice
          }}</small>
          <div class="row chips">
            <span class="muted">Connectors</span>
            <SelectPicker
              ><select
                aria-label="Add connector"
                @change="
                  (e) => {
                    const t = e.target as HTMLSelectElement;
                    addConnector(m, t.value);
                    t.value = '';
                  }
                "
              >
                <option value="">+ connector</option>
                <optgroup label="Catalogue">
                  <option
                    v-for="c in catalogue.data.value ?? []"
                    :key="c.name"
                    :value="c.name"
                    :disabled="m.connectors.some((x) => x.name === c.name)"
                  >
                    {{ c.name }}
                  </option>
                </optgroup>
                <optgroup label="Workspace">
                  <option
                    v-for="c in workspaceConnectors.data.value ?? []"
                    :key="c.id"
                    :value="'workspace:' + c.id"
                    :disabled="m.connectors.some((x) => x.kind === 'workspace' && x.value === c.id)"
                  >
                    {{ c.name }}
                  </option>
                </optgroup>
                <optgroup label="Your own">
                  <option value="url">An https MCP URL</option>
                  <option value="command">A local command</option>
                </optgroup>
              </select></SelectPicker
            >
          </div>
          <div v-for="(c, j) in m.connectors" :key="j" class="row connector">
            <template v-if="c.kind === 'catalogue' || c.kind === 'workspace'">
              <span class="chip-text"
                >{{ c.name
                }}<small v-if="connectorProblem(c)" class="inline-error">
                  · Unavailable</small
                ></span
              >
            </template>
            <template v-else>
              <input v-model="c.name" aria-label="Connector name" placeholder="Name" />
              <input
                v-if="c.kind === 'url'"
                v-model="c.value"
                aria-label="Connector URL"
                placeholder="https://"
              />
              <template v-else>
                <input
                  v-model="c.value"
                  aria-label="Connector command"
                  placeholder="program and arguments"
                />
                <textarea
                  v-model="c.env"
                  aria-label="Connector environment"
                  placeholder="NAME=value, one per line (no secrets)"
                />
              </template>
              <small
                v-if="connectorProblem(c) && connectorProblem(c) !== 'name'"
                class="inline-error"
              >
                {{
                  connectorProblem(c) === 'url'
                    ? 'An https URL is required'
                    : connectorProblem(c) === 'env'
                      ? 'An environment name looks like a secret'
                      : 'Name a program, not a path'
                }}
              </small>
            </template>
            <button
              type="button"
              class="button"
              :aria-label="`Remove connector ${c.name}`"
              @click="m.connectors.splice(j, 1)"
            >
              <Icon name="close" :size="14" />
            </button>
          </div>
        </div>
        <button
          type="button"
          class="button"
          :disabled="members.length >= MAX_MEMBERS"
          @click="members.push(blank())"
        >
          + Add member
        </button>

        <h2>Independent Auditor</h2>
        <p class="section-description">
          {{
            audited
              ? 'The auditor checks the work before scoring.'
              : 'Lean checks a proof, so this Team has no auditor.'
          }}
        </p>
        <div v-if="audited" class="slot">
          <SelectPicker align="end"
            ><select v-model="auditor.agent" aria-label="Auditor agent">
              <option value="" disabled>Choose an agent</option>
              <option v-for="a in usable" :key="a.id" :value="a.id">{{ a.name }}</option>
            </select></SelectPicker
          >
          <small v-if="agentById(auditor.agent)"
            >{{ harnessName(agentById(auditor.agent)!.harness) }} · runs once after the leader says
            done, before scoring</small
          >
          <textarea
            v-model="auditor.role"
            aria-label="Auditor role"
            placeholder="Instructions: check every quote against its recorded call"
          />
        </div>

        <h2>Scientific settings</h2>
        <div class="row">
          <input
            v-model="domain"
            aria-label="Domain"
            placeholder="Domain, for example Computational biology"
          />
          <SelectPicker
            ><select v-model="stage" aria-label="Built for">
              <option value="">Built for a set of stages</option>
              <option v-for="s in teamStages" :key="s" :value="s">Built for {{ label(s) }}</option>
            </select></SelectPicker
          >
        </div>

        <template v-if="audited">
          <h2>Scoring criteria</h2>
          <ul class="criteria">
            <li v-for="c in core" :key="c" class="core-criterion">
              {{ c }}
            </li>
            <li v-for="(_, i) in criteria" :key="i" class="row">
              <input v-model="criteria[i]" :aria-label="`Criterion ${i + 1}`" maxlength="200" />
              <button
                type="button"
                class="button"
                :aria-label="`Remove criterion ${i + 1}`"
                @click="criteria.splice(i, 1)"
              >
                <Icon name="close" :size="14" />
              </button>
            </li>
          </ul>
          <button
            type="button"
            class="button"
            :disabled="criteria.length >= MAX_CRITERIA"
            @click="criteria.push('')"
          >
            + This Team's own criterion
          </button>
        </template>

        <h2>Limits</h2>
        <label class="steps"
          >Steps per column<input
            v-model.number="steps"
            type="number"
            min="1"
            max="50"
            aria-label="Steps per column"
        /></label>

        <p v-if="error" class="inline-error" role="alert">{{ error }}</p>
      </div>
      <footer>
        <button type="button" class="button" @click="router.push('/teams')">Cancel</button>
        <button class="button primary" :disabled="!canCreate" :title="problem">Create Team</button>
      </footer>
    </form>
  </Modal>
</template>
<style scoped>
.team-editor {
  width: 676px;
  max-width: calc(100vw - 32px);
  max-height: calc(100dvh - 32px);
  background: var(--modal);
}
.team-editor-heading {
  display: flex;
  gap: 16px;
  justify-content: space-between;
  padding: 16px 20px 14px;
  border-bottom: 1px solid var(--border);
  flex: none;
}
.team-editor-heading p {
  margin: 12px 0 0;
  font-size: 13px;
  color: var(--muted);
  line-height: 1.5;
}
.team-editor-heading .icon-button {
  flex: none;
  width: 24px;
  height: 24px;
}
.team-editor-body {
  min-height: 0;
  flex: 1;
  overflow-y: auto;
  padding: 20px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.team-identity {
  display: grid;
  grid-template-columns: 64px minmax(0, 1fr);
  gap: 16px;
  margin-bottom: 6px;
}
.team-avatar {
  width: 64px;
  height: 64px;
  display: grid;
  place-items: center;
  border: 1px dashed var(--border);
  border-radius: 10px;
  color: var(--muted);
}
.team-identity-fields {
  display: flex;
  flex-direction: column;
  gap: 5px;
}
.team-identity-fields label {
  color: var(--muted);
  font-size: 13px;
}
.team-identity-fields input + label {
  margin-top: 5px;
}
.section-description {
  margin: -3px 0 0;
  color: var(--muted);
  font-size: 13px;
  line-height: 1.5;
}
@media (max-width: 600px) {
  .team-form {
    height: calc(100dvh - 48px);
  }
  .team-identity {
    grid-template-columns: 44px minmax(0, 1fr);
    gap: 12px;
  }
  .team-avatar {
    width: 44px;
    height: 44px;
  }
  .row {
    flex-wrap: wrap;
  }
  .row > input,
  .row > select {
    min-width: 0;
  }
}

.team-form {
  width: 100%;
  height: min(820px, calc(100dvh - 160px));
  min-height: 360px;
  margin: 0;
  display: flex;
  flex-direction: column;
  font-size: 13px;
  overflow: hidden;
}
h1 {
  font-size: 16px;
  font-weight: 600;
  margin: 0;
}
h2 {
  margin: 20px 0 0;
  font-size: 13px;
  font-weight: 500;
}
input,
textarea,
select {
  padding: 8px 10px;
  border: 1px solid var(--border);
  background: var(--input);
  border-radius: 7px;
  font-size: 13px;
}
input,
textarea {
  width: 100%;
}
textarea {
  min-height: 60px;
  resize: none;
}
.row {
  display: flex;
  gap: 8px;
  align-items: center;
}
.row > input,
.row > select {
  flex: 1;
  min-width: 0;
}
.slot {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 0;
  margin: 0 0 8px;
}
.slot > small,
.muted {
  color: var(--muted);
}
.chips {
  flex-wrap: wrap;
}
.chips > .muted {
  flex: 0 0 72px;
}
.chips > select {
  flex: 0 1 216px;
  min-width: 0;
}
.chip {
  padding: 1px 8px;
}
.connector > .chip-text {
  flex: 1;
}
.criteria {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.core-criterion {
  color: var(--muted);
  display: flex;
  align-items: center;
  gap: 6px;
}
.steps {
  display: flex;
  align-items: center;
  gap: 10px;
}
.steps input {
  width: 80px;
}
footer {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
  margin: 0;
  padding: 14px 20px;
  border-top: 1px solid var(--border);
  flex: none;
  background: var(--modal);
}
.inline-error {
  margin: 0;
}
</style>
