<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, provide, ref, watch } from 'vue';
import { version } from '../../../package.json';
import { useRoute, useRouter } from 'vue-router';
import { useQueryClient } from '@tanstack/vue-query';
import { MessageCircle } from '@lucide/vue';
import Icon from './ui/Icon.vue';
import SidebarFooter from './ui/SidebarFooter.vue';
import { usePaneResize } from './lib/resize';
import { studyDisplayTitle } from './lib/studies';
import Modal from './ui/Modal.vue';
import PlanBanner from './features/workspace/PlanBanner.vue';
import WorkspaceTabs from './features/workspace/WorkspaceTabs.vue';
import ReleaseHighlights from './features/workspace/ReleaseHighlights.vue';
import { markReleaseSeen, shouldShowRelease } from './features/workspace/release-highlights';
import CommandPalette from './ui/CommandPalette.vue';
import ConversationSearch from './features/coresearch/ConversationSearch.vue';
import { startConversationDraft } from './features/coresearch/aristotle';
import DecisionSearch from './features/decisions/DecisionSearch.vue';
import CreateStudy from './features/studies/CreateStudy.vue';
import { api, ApiError } from './api/client';
import {
  advanceAuthenticationEpoch,
  authenticationEpoch,
  authenticationLost,
  authenticationRestored,
  finishAuthenticationRecovery,
  checkVerifiedIdentity,
  finishVerification,
  verification,
  verifying,
  authenticationIsLost,
  credentialsCommitted,
  onAuthenticationLost,
  onAuthenticationRestored,
} from './api/auth-loss';
import { selectWorkspace, workspaceId } from './api/session';
import DiscardDraftDialog from './features/workspace/settings/library/DiscardDraftDialog.vue';
import { guardResourceDrafts } from './state/resource-draft';
import { useCards, useMe, useWorkspace, useWorkspaces } from './api/queries';
import { useRealtimeSync } from './api/realtime';
import { notice, notify } from './state/notice';
import { useLowSpaceMachines } from './features/workspace/settings/low-space';
import { readText, writeText } from './storage';
import { landedOn, rememberReturnLink, takeReturnLink } from './lib/return-link';
import { usePins } from './state/pins';
import { useStudyComposer } from './state/study-composer';
import { accountViewBlocked, useWorkspaceTabs, verifyAccountSwitch } from './state/workspace-tabs';
import { createDaemonSession, daemonSessionKey } from './lib/daemon-session';
import { keys } from './api/keys';
import { useCoresearchFiles, useCoresearchProject } from './features/coresearch/api';
import { useAristotle } from './features/coresearch/aristotle';
import { lastPage } from './state/last-page';
import ConversationRail from './features/coresearch/ConversationRail.vue';
import SidebarBrand, { brandSwitches } from './ui/SidebarBrand.vue';
import AristotleWindow from './features/aristotle-window/AristotleWindow.vue';
import { shownReport } from './features/reports/shown-report';
import DecisionRail from './features/decisions/DecisionRail.vue';
const labWindow = ref<InstanceType<typeof AristotleWindow>>();
const route = useRoute();
const router = useRouter();
const currentCoresearchProject = useCoresearchProject(() => String(route.params.projectId ?? ''));
const artifactFiles = useCoresearchFiles(() =>
  route.name === 'coresearch-artifact' ? String(route.params.projectId ?? '') : '',
);
const artifactName = computed(() =>
  artifactFiles.data.value
    ?.find((f) => f.id === route.params.fileId)
    ?.path.split('/')
    .pop(),
);
const cowriteShell = computed(
  () =>
    route.name !== 'coresearch-artifact' && currentCoresearchProject.data.value?.mode === 'cowrite',
);
const client = useQueryClient();
const me = useMe();
const workspaceTabs = useWorkspaceTabs();
const switchingAccount = ref(workspaceTabs.hasPendingSwitch());
const authLost = ref(authenticationIsLost());
const accountSwitchBusy = ref(false);
const accountSwitchError = ref('');
let lastAccount = workspaceTabs.currentAccount();
let accountGeneration = 0;
let accountSwitchTarget = '/coresearch';
const aristotle = useAristotle();
const aristotleShell = computed(() => !!route.meta.conversationRail);
const inboxShell = computed(() => route.meta.page === 'decisions');
const railStorageKey = computed(() =>
  inboxShell.value
    ? `lykeion.decisions.rail:${workspaceId.value}`
    : `lykeion.aristotle.rail:${aristotle.scope.value}`,
);
const railView = ref<'nav' | 'context'>('context');
watch(
  railStorageKey,
  (key) => {
    railView.value =
      inboxShell.value || aristotleShell.value
        ? 'context'
        : readText(key) === 'nav'
          ? 'nav'
          : 'context';
  },
  { immediate: true },
);
function changeRail(view: 'nav' | 'context') {
  railView.value = view;
  collapsed.value = false;
  writeText(railStorageKey.value, view);
}
const workspaces = useWorkspaces();
const workspace = useWorkspace();
const cards = useCards();
const { reconnecting, lost } = useRealtimeSync(workspaceId, client);
const unauthorized = computed(() =>
  [me.error.value, workspaces.error.value, workspace.error.value, cards.error.value].some(
    (error) =>
      error instanceof ApiError &&
      error.status === 401 &&
      error.authEpoch === authenticationEpoch(),
  ),
);
const desktopSession = createDaemonSession({
  bridge: window.lykeionDesktop?.daemon,
  // eslint-disable-next-line no-undef -- injected by the dashboard Vite configuration
  apiOrigin: import.meta.env.DEV ? __LYK_PUBLIC_API_ORIGIN__ : window.location.origin,
  token: () => api<{ token: string }>('POST', '/api/cli-token'),
  reportError: notify,
  onConfigured: () => {
    if (workspaceId.value)
      void client.invalidateQueries({ queryKey: keys.runtimes(workspaceId.value) });
  },
});
provide(daemonSessionKey, desktopSession);
watch(
  [() => me.data.value?.id, unauthorized, me.dataUpdatedAt, verifying],
  ([id, signedOut, , checking]) => {
    if (checking || authLost.value) return;
    void desktopSession.update(id, signedOut);
  },
  { immediate: true, flush: 'sync' },
);
onUnmounted(desktopSession.dispose);

// Only an invitation's token is kept as an invite; a shared chat's is not.
const inviteToken = () =>
  route.path.startsWith('/invite/') && route.params.token ? String(route.params.token) : '';
// A cached refusal still protects navigation after the request has settled.
watch(
  [() => route.fullPath, unauthorized, authLost],
  ([, signedOut, lost]) => {
    if (verifying.value || (!signedOut && !lost) || route.meta.public) return;
    if (inviteToken()) writeText('lykeion.invite', inviteToken(), 'session');
    rememberReturnLink(route.fullPath);
    void router.replace('/signin');
  },
  { immediate: true },
);

const shellQueries = [me, workspaces, workspace];
const shellFailure = computed(
  () =>
    shellQueries.find((query) => query.data.value === undefined && query.isError.value)?.error
      .value,
);
const shellPending = computed(
  () =>
    me.data.value === undefined ||
    workspaces.data.value === undefined ||
    (Boolean(workspaceId.value) && workspace.data.value === undefined),
);
const shellRetrying = computed(() => shellQueries.some((query) => query.isFetching.value));
async function retryShell() {
  await Promise.all(
    shellQueries
      .filter((query) => query.data.value === undefined && query.isError.value)
      .map((query) => query.refetch()),
  );
}
const current = computed(() => route.meta.page);
const cardId = computed(() =>
  ['studies', 'my-studies'].includes(current.value ?? '') ? String(route.params.cardId || '') : '',
);
const groups = [
  {
    name: '',
    items: [
      { id: 'autoresearch', name: 'Autoresearch', icon: 'zap' },
      { id: 'my-studies', name: 'My Studies', icon: 'tasks' },
    ],
  },
  {
    name: 'Laboratory',
    items: [
      { id: 'studies', name: 'Studies', icon: 'tasks' },
      { id: 'projects', name: 'Projects', icon: 'folder' },
      { id: 'colleagues', name: 'Colleagues', icon: 'users' },
    ],
  },
  {
    name: 'IT Department',
    items: [
      { id: 'teams', name: 'Teams', icon: 'team' },
      { id: 'machines', name: 'Machines', icon: 'monitor' },
      { id: 'agents', name: 'Agents', icon: 'bot' },
    ],
  },
];
const destinations = [
  ...groups.flatMap((g) => g.items),
  ...brandSwitches,
  { id: 'lab-chart', name: 'Lykeion', icon: 'network' },
  { id: 'settings', name: 'Settings', icon: 'settings' },
  { id: 'updates', name: 'Updates', icon: 'download' },
];
const workspaceName = computed(() => workspace.data.value?.name ?? 'Lykeion');
const userName = computed(() => me.data.value?.name || me.data.value?.email || '');
const heading = computed(() =>
  current.value === 'teams' ? 'Teams' : (route.meta.title ?? 'Studies'),
);
const shownCard = computed(() => cards.data.value?.find((c) => c.id === cardId.value));
// Arriving at a study's report opens Aristotle once, with the report as its
// context; closing it holds until the next arrival. Leaving the report
// collapses the window again if the report was what opened it.
let reportOpened = '';
let openedByReport = false;
watch([() => shownReport.value?.id ?? '', labWindow], ([id, win]) => {
  if (!id) {
    if (openedByReport) win?.close();
    openedByReport = false;
    reportOpened = '';
  } else if (win && reportOpened !== id) {
    // Moving from one report to another keeps what the first one decided.
    if (!reportOpened) openedByReport = !win.isOpen();
    reportOpened = id;
    win.open();
  }
});
const tabTitle = computed(() =>
  shownCard.value
    ? `${workspace.data.value?.display_prefix ?? ''}-${shownCard.value.number}: ${studyDisplayTitle(shownCard.value.title)}`
    : route.name === 'coresearch-artifact'
      ? (artifactName.value ?? 'File')
      : cowriteShell.value
        ? (currentCoresearchProject.data.value?.name ?? '')
        : (route.meta.tabTitle ?? heading.value),
);
const headingIcon = computed(
  () => destinations.find((x) => x.id === current.value)?.icon ?? 'tasks',
);
const rail = usePaneResize('lykeion.sidebar-width', 219, 219, 360);
const collapsed = ref(readText('lykeion.sidebar-collapsed') === 'true');
// Entering either workspace starts with its own history; the toggle remains
// available while navigating within that workspace.
watch(
  () => (inboxShell.value ? 'decisions' : aristotleShell.value ? 'coresearch' : ''),
  (shell, previous) => {
    if (shell && shell !== previous) {
      changeRail('context');
      if (route.path !== '/coresearch' && window.matchMedia?.('(max-width: 700px)').matches)
        collapsed.value = true;
    }
  },
  { immediate: true, flush: 'post' },
);
const { pins: pinnedIds } = usePins();
const pinnedExpanded = ref(readText('lykeion.pinned-expanded') !== 'false');
const pinnedCards = computed(() =>
  pinnedIds.value
    .map((id) => cards.data.value?.find((c) => c.id === id))
    .filter((c): c is NonNullable<typeof c> => !!c),
);
watch(pinnedExpanded, (value) => writeText('lykeion.pinned-expanded', String(value)));
const { composer, openComposer: openStudyCreate, closeComposer } = useStudyComposer();
function openCreate() {
  openStudyCreate();
}
// C does what the open rail's New row does: a new conversation, a new
// decision, or, anywhere else, a new study.
function createHere() {
  if (railView.value === 'context' && inboxShell.value) void router.push('/decisions/new');
  else if (railView.value === 'context' && aristotleShell.value)
    void startConversationDraft(router);
  else openCreate();
}
const workspaceMenu = ref(false);
const help = ref(false);
const desktop = Boolean(window.lykeionDesktop);
const workspacePopup = ref<HTMLElement>();
const helpPopup = ref<HTMLElement>();
const sidebarFooter = ref<InstanceType<typeof SidebarFooter>>();
const feedback = ref(false);
const paletteOpen = ref(false);
// A rail that lists conversations or decisions searches those; every other
// view searches researches and studies.
const paletteScope = computed(() =>
  railView.value !== 'context'
    ? 'studies'
    : inboxShell.value
      ? 'decisions'
      : aristotleShell.value
        ? 'conversations'
        : 'studies',
);
function openSearch() {
  workspaceMenu.value = false;
  help.value = false;
  paletteOpen.value = true;
}
watch(
  workspaceId,
  () => {
    paletteOpen.value = false;
  },
  { flush: 'sync' },
);
const feedbackText = ref('');
const discordIcon = `${import.meta.env.BASE_URL}brand/discord.svg`;
const feedbackBusy = ref(false);
const feedbackError = ref('');

function clearAccountShell() {
  feedback.value = false;
  feedbackText.value = '';
  feedbackError.value = '';
  paletteOpen.value = false;
  workspaceMenu.value = false;
  help.value = false;
  closeComposer();
}
const stopAuthLoss = onAuthenticationLost(() => {
  accountGeneration++;
  lastAccount = undefined;
  switchingAccount.value = false;
  accountSwitchBusy.value = false;
  accountSwitchError.value = '';
  authLost.value = true;
  clearAccountShell();
  client.removeQueries({ queryKey: ['shared'] });
});
const stopAuthRestore = onAuthenticationRestored(() => {
  if (verifying.value) {
    authLost.value = false;
    return;
  }
  accountGeneration++;
  lastAccount = undefined;
  switchingAccount.value = false;
  accountSwitchBusy.value = false;
  accountSwitchError.value = '';
  authLost.value = false;
  clearAccountShell();
});
onUnmounted(() => {
  stopAuthLoss();
  stopAuthRestore();
});
// Keep observers attached when discarding their previous owner's results.
function dropAccountData() {
  const cache = client.getQueryCache();
  for (const query of cache.getAll()) {
    if (query.getObserversCount()) query.reset();
    else cache.remove(query);
  }
  client.getMutationCache().clear();
}
let verificationMounted = true;
onUnmounted(() => {
  verificationMounted = false;
});
let clearingVerification = -1;
let clearedVerification = -1;
let staleVerification = -1;
const verificationDialog = ref<HTMLDialogElement>();
watch(verificationDialog, (dialog) => dialog?.showModal(), { flush: 'post' });
watch(
  verification,
  async (state, _, onCleanup) => {
    if (!state) return;
    if (state.stage === 'submitting') {
      accountGeneration++;
      return;
    }
    if (state.stage !== 'checking') return;
    let active = true;
    onCleanup(() => {
      active = false;
    });
    const current = () =>
      active && verification.value === state && authenticationEpoch() === state.epoch;
    const release = (id: string | null, retain = false) => {
      if (finishVerification(id, retain)) return true;
      // Re-read the current cookie under quarantine. Repeated churn goes to the retry dialog.
      const stage = staleVerification === state.epoch ? 'retry' : 'checking';
      staleVerification = state.epoch;
      verification.value = { ...state, stage };
      return false;
    };
    try {
      const user = await checkVerifiedIdentity(state);
      if (!current()) return;
      const signedOut = authenticationIsLost() || state.wasLost === true;
      if (!user || (signedOut && !state.accepted)) {
        if (inviteToken()) writeText('lykeion.invite', inviteToken(), 'session');
        rememberReturnLink(route.fullPath);
        if (state.resumed) {
          await desktopSession.clearForIdentityChange();
          if (!current()) return;
        }
        authenticationLost(state.epoch);
        await client.cancelQueries();
        if (!current()) return;
        workspaceId.value = '';
        dropAccountData();
        await router.replace('/signin');
        if (!current()) return;
        if (route.path !== '/signin') throw new Error('Sign-out navigation was blocked');
        release(user?.id ?? null);
        return;
      }
      let retain = false;
      if (
        state.resumed &&
        !signedOut &&
        !switchingAccount.value &&
        clearingVerification !== state.epoch &&
        workspaceTabs.canRestoreAccount(user.id)
      ) {
        retain = (await window.lykeionDesktop?.canRetainVerification?.(user.id)) === true;
        if (!current()) return;
        retain = retain && workspaceTabs.canRestoreAccount(user.id);
      }
      if (
        !signedOut &&
        !switchingAccount.value &&
        clearedVerification !== state.epoch &&
        (retain || (!state.resumed && lastAccount === user.id))
      ) {
        if (clearingVerification === state.epoch) {
          await desktopSession.clearForIdentityChange();
          if (!current()) return;
        }
        if (retain) {
          workspaceTabs.setAccount(user.id);
          lastAccount = user.id;
        }
        client.setQueryData(keys.me, user);
        if (state.accepted && route.path === '/signin') {
          const invite = readText('lykeion.invite', 'session');
          const link = takeReturnLink();
          const target = link || (invite ? '/invite/' + encodeURIComponent(invite) : lastPage());
          switchingAccount.value = true;
          await router.replace(target);
          if (!current()) return;
          if (!landedOn(route, target)) throw new Error('Account navigation was blocked');
          if (invite) writeText('lykeion.invite', '', 'session');
          switchingAccount.value = false;
        }
        if (retain) desktopSession.retainVerifiedOwner(user.id);
        if (release(user.id, retain)) {
          void client.refetchQueries({
            type: 'active',
            predicate: (q) => q.state.status === 'error' || q.state.data === undefined,
          });
        }
        return;
      }
      if (clearedVerification !== state.epoch) {
        clearingVerification = state.epoch;
        await desktopSession.clearForIdentityChange();
        if (!current()) return;
        clearedVerification = state.epoch;
        credentialsCommitted();
      }
      await client.cancelQueries();
      if (!current()) return;
      switchingAccount.value = true;
      clearAccountShell();
      workspaceId.value = '';
      workspaceTabs.clearAccount();
      dropAccountData();
      if (signedOut || (state.accepted && route.path === '/signin'))
        authenticationRestored(state.epoch);
      workspaceTabs.setAccount(user.id);
      client.setQueryData(keys.me, user);
      await nextTick();
      if (!current()) return;
      const invite =
        inviteToken() || (route.path === '/signin' && readText('lykeion.invite', 'session'));
      const link = route.path === '/signin' ? takeReturnLink() : '';
      const target =
        link || (invite ? '/invite/' + encodeURIComponent(String(invite)) : '/coresearch');
      await router.replace(target);
      if (!current()) return;
      if (!landedOn(route, target)) throw new Error('Account navigation was blocked');
      if (invite) writeText('lykeion.invite', '', 'session');
      lastAccount = user.id;
      workspaceTabs.confirmAccountSwitch();
      switchingAccount.value = false;
      accountSwitchBusy.value = false;
      accountSwitchError.value = '';
      if (!release(user.id)) return;
      await client.refetchQueries({
        type: 'active',
        predicate: (q) => q.queryKey[0] !== keys.me[0],
      });
      if (verificationMounted && authenticationEpoch() === state.epoch)
        finishAuthenticationRecovery();
    } catch {
      if (current()) verification.value = { ...state, stage: 'retry' };
    }
  },
  { immediate: true, flush: 'sync' },
);
function cancelGoogleSignIn() {
  googleCodeGeneration++;
  googleCode.value = '';
  googleCodeBusy.value = false;
  window.lykeionDesktop?.cancelGoogleSignIn?.();
}
const googleCode = ref('');
const googleCodeError = ref('');
const googleCodeBusy = ref(false);
let googleCodeGeneration = 0;
const googleServer = typeof window === 'undefined' ? '' : window.location.origin;
watch(
  () => verification.value?.google && verification.value.stage === 'submitting',
  (pending) => {
    if (!pending) {
      googleCodeGeneration++;
      googleCode.value = '';
      googleCodeError.value = '';
      googleCodeBusy.value = false;
    }
  },
);
async function submitGoogleCode() {
  if (googleCodeBusy.value) return;
  const code = googleCode.value.trim();
  const generation = ++googleCodeGeneration;
  googleCode.value = '';
  googleCodeError.value = '';
  googleCodeBusy.value = true;
  try {
    if (
      !(await window.lykeionDesktop?.submitGoogleCode?.(code)) &&
      generation === googleCodeGeneration
    )
      googleCodeError.value =
        'That code was not accepted. Check it and try again, or cancel and start again.';
  } catch {
    if (generation === googleCodeGeneration)
      googleCodeError.value = 'Could not submit the code. Try again.';
  } finally {
    if (generation === googleCodeGeneration) googleCodeBusy.value = false;
  }
}
function retryVerification() {
  const state = verification.value;
  if (state?.stage === 'retry') verification.value = { ...state, stage: 'checking' };
}

async function retryAccountSwitch() {
  const id = lastAccount;
  if (!id || accountSwitchBusy.value) return;
  const generation = accountGeneration;
  accountSwitchBusy.value = true;
  accountSwitchError.value = '';
  try {
    const ready = await verifyAccountSwitch(
      id,
      () => generation === accountGeneration,
      async () => {
        await client.cancelQueries();
        await client.resetQueries();
      },
      async () => (await me.refetch({ throwOnError: true })).data?.id,
      async () => {
        const target = accountSwitchTarget;
        await router.replace(target);
        return target === '/coresearch'
          ? route.path === target || !!route.meta.bare
          : route.fullPath === target;
      },
    );
    if (ready) {
      workspaceTabs.confirmAccountSwitch();
      switchingAccount.value = false;
    }
  } catch {
    if (generation === accountGeneration)
      accountSwitchError.value = 'Could not verify your account. Try again.';
  } finally {
    if (generation === accountGeneration) accountSwitchBusy.value = false;
  }
}
async function retryAccountIdentity() {
  if (switchingAccount.value && lastAccount) await retryAccountSwitch();
  else await me.refetch();
}
watch(
  [() => me.data.value?.id, unauthorized],
  ([id, signedOut]) => {
    if (verifying.value || authLost.value) return;
    if (signedOut) {
      accountGeneration++;
      lastAccount = undefined;
      workspaceTabs.clearAccount();
      clearAccountShell();
      switchingAccount.value = false;
      accountSwitchBusy.value = false;
      return;
    }
    if (!id) return;
    const changed = workspaceTabs.setAccount(id) || Boolean(lastAccount && lastAccount !== id);
    lastAccount = id;
    if (!changed) return;
    advanceAuthenticationEpoch();
    credentialsCommitted();
    accountGeneration++;
    clearAccountShell();
    switchingAccount.value = true;
    accountSwitchBusy.value = false;
    accountSwitchTarget = inviteToken() ? route.path : '/coresearch';
    workspaceId.value = '';
    void retryAccountSwitch();
  },
  { immediate: true, flush: 'sync' },
);

// The shown workspace must be one the person belongs to; otherwise the first.
watch(
  [() => workspaces.data.value, verifying, authLost],
  ([list, checking, lost]) => {
    if (!checking && !lost && list && !list.some((w) => w.id === workspaceId.value))
      void selectWorkspace(list[0]?.id ?? '');
  },
  { immediate: true },
);
// The socket refused the workspace (removed, or deleted): pick another and show the switcher.
async function recoverWorkspace() {
  if (!(await selectWorkspace(''))) return;
  void client.invalidateQueries({ queryKey: ['workspaces'] });
  workspaceMenu.value = true;
}
watch(lost, (gone) => {
  if (gone) recoverWorkspace();
});
// The shell must stay unmounted until the onboarding redirect finishes, so its
// restored tab cannot navigate over the wizard.
const onboardingTarget = computed(() => {
  const m = me.data.value;
  const list = workspaces.data.value;
  if (!m || !list) return '';
  if (!m.onboarded_at) return '/onboarding';
  return list.length ? '' : '/onboarding?step=workspace';
});
const releaseAccount = computed(() =>
  route.meta.bare ||
  authLost.value ||
  unauthorized.value ||
  verifying.value ||
  switchingAccount.value ||
  shellPending.value ||
  shellFailure.value ||
  onboardingTarget.value
    ? undefined
    : me.data.value?.id,
);
const showReleaseHighlights = ref(false);
watch(
  releaseAccount,
  (account) => {
    showReleaseHighlights.value = Boolean(account) && shouldShowRelease(account!);
  },
  { immediate: true },
);
function acknowledgeRelease() {
  if (releaseAccount.value) markReleaseSeen(releaseAccount.value);
  showReleaseHighlights.value = false;
}
watch(
  [onboardingTarget, () => route.meta.bare, unauthorized, verifying, authLost],
  ([target, bare, signedOut, checking, lost]) => {
    if (!target || bare || signedOut || checking || lost) return;
    rememberReturnLink(route.fullPath);
    void router.replace(target);
  },
  { immediate: true },
);

watch(
  () => workspace.error.value,
  (error) => {
    if (error instanceof ApiError && [403, 404].includes(error.status)) recoverWorkspace();
  },
);
async function chooseWorkspace(id: string) {
  if (!(await selectWorkspace(id))) return;
  workspaceMenu.value = false;
  void router.push('/studies');
}
async function logOut() {
  if (
    !(await guardResourceDrafts(async () => {
      try {
        await desktopSession.clear();
      } catch {
        return false;
      }
      try {
        const result = await api<{ localOnly?: boolean } | undefined>('POST', '/auth/logout');
        if (result?.localOnly)
          notify('Signed out on this computer. The server did not confirm sign-out.');
      } catch {
        notify('Could not reach the server to log out. Try again.');
        return false;
      }
      workspaceTabs.clearAccount();
      clearAccountShell();
      await client.cancelQueries();
      return true;
    }))
  )
    return;
  workspaceMenu.value = false;
  workspaceId.value = '';
  await nextTick();
  await router.replace('/signin');
  // Retain the shell's observers while dropping data from the previous session.
  await client.resetQueries();
  // A shared chat is readable only while signed in.
  client.removeQueries({ queryKey: ['shared'] });
}

function menuButtons(popup: HTMLElement | undefined) {
  return [...(popup?.querySelectorAll<HTMLElement>('[role=menuitem]:not(:disabled)') || [])];
}
async function toggleWorkspace() {
  help.value = false;
  workspaceMenu.value = !workspaceMenu.value;
  if (workspaceMenu.value) {
    await nextTick();
    menuButtons(workspacePopup.value)[0]?.focus();
  }
}
async function toggleHelp() {
  workspaceMenu.value = false;
  help.value = !help.value;
  if (help.value) {
    await nextTick();
    menuButtons(helpPopup.value)[0]?.focus();
  }
}
function popupKey(
  event: KeyboardEvent,
  popup: HTMLElement | undefined,
  kind: 'workspace' | 'help',
) {
  const buttons = menuButtons(popup);
  let index = buttons.indexOf(document.activeElement as HTMLElement);
  if (['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) {
    event.preventDefault();
    if (event.key === 'Home') index = 0;
    else if (event.key === 'End') index = buttons.length - 1;
    else index = (index + (event.key === 'ArrowDown' ? 1 : -1) + buttons.length) % buttons.length;
    buttons[index]?.focus();
  }
  if (event.key === 'Escape') {
    event.preventDefault();
    event.stopPropagation();
    if (kind === 'workspace') {
      workspaceMenu.value = false;
      sidebarFooter.value?.focusWorkspace();
    } else {
      help.value = false;
      sidebarFooter.value?.focusHelp();
    }
  }
  if (event.key === 'Tab') {
    workspaceMenu.value = false;
    help.value = false;
  }
}
function outsidePopup(event: PointerEvent) {
  if (verifying.value) return;
  if (!(event.target as HTMLElement).closest('.shell-popup,[data-shell-menu-trigger]')) {
    workspaceMenu.value = false;
    help.value = false;
  }
}
async function documentation() {
  help.value = false;
  try {
    if (window.lykeionDesktop) await window.lykeionDesktop.openDocumentation();
    else window.open('https://app.lykeion.tech/docs/', '_blank', 'noopener,noreferrer');
  } catch {
    notify('Documentation could not be opened.');
  }
}
async function sendFeedback() {
  const message = feedbackText.value.trim();
  if (!message || feedbackBusy.value) return;
  if (new TextEncoder().encode(message).length > 10000) {
    feedbackError.value = 'Feedback is too long. Please shorten it and try again.';
    return;
  }
  const epoch = authenticationEpoch();
  feedbackBusy.value = true;
  feedbackError.value = '';
  try {
    await api('POST', '/api/feedback', { message });
    if (epoch === authenticationEpoch()) {
      if (feedbackText.value.trim() === message) feedbackText.value = '';
      feedback.value = false;
      notify('Feedback sent. Thank you.');
    }
  } catch {
    if (epoch === authenticationEpoch())
      feedbackError.value = 'Feedback could not be sent. Please try again.';
  } finally {
    feedbackBusy.value = false;
  }
}

const lowSpace = useLowSpaceMachines();
function go(id: string) {
  void router.push('/' + id);
  workspaceMenu.value = false;
  help.value = false;
}
function key(event: KeyboardEvent) {
  if (verifying.value || event.defaultPrevented || route.meta.bare) return;
  if (labWindow.value && !document.querySelector('dialog[open]')) {
    const shortcut = event.key.toLowerCase();
    if ((event.metaKey || event.ctrlKey) && !event.shiftKey && shortcut === 'j') {
      event.preventDefault();
      labWindow.value.toggle();
      return;
    }
    if (event.ctrlKey && event.shiftKey && shortcut === 'm') {
      event.preventDefault();
      labWindow.value.modelMenu();
      return;
    }
  }
  if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
    if (!paletteOpen.value && document.querySelector('dialog[open]')) return;
    event.preventDefault();
    if (paletteOpen.value) paletteOpen.value = false;
    else openSearch();
    return;
  }
  const editable = (event.target as HTMLElement).closest(
    'input, textarea, select, [contenteditable="true"]',
  );
  if ((event.metaKey || event.ctrlKey) && event.key === 'b') {
    event.preventDefault();
    collapsed.value = !collapsed.value;
  }
  if (
    !editable &&
    !event.metaKey &&
    !event.ctrlKey &&
    event.key.toLowerCase() === 'c' &&
    !document.querySelector('dialog[open]')
  ) {
    event.preventDefault();
    createHere();
  }
  if (event.key === 'Escape') {
    workspaceMenu.value = false;
    help.value = false;
  }
}
watch(collapsed, (x) => {
  writeText('lykeion.sidebar-collapsed', String(x));
  workspaceMenu.value = false;
  help.value = false;
});
watch(
  () => route.fullPath,
  () => {
    workspaceMenu.value = false;
    help.value = false;
  },
);
watch(heading, (x) => (document.title = `${x} | Lykeion`), { immediate: true });
onMounted(() => {
  window.addEventListener('keydown', key);
  window.addEventListener('pointerdown', outsidePopup);
});
onUnmounted(() => {
  window.removeEventListener('keydown', key);
  window.removeEventListener('pointerdown', outsidePopup);
});
</script>
<template>
  <dialog
    v-if="verification"
    ref="verificationDialog"
    class="verification-dialog"
    aria-label="Verify your account"
    @cancel.prevent
    @keydown.stop
  >
    <div class="center-empty" role="status">
      <template v-if="verification.stage === 'retry'">
        <p>Could not verify your account. Try again.</p>
        <button type="button" class="button" @click="retryVerification">Try again</button>
      </template>
      <template v-else-if="verification.stage === 'submitting' && verification.google">
        <p>
          Sign in with Google in your browser, then paste the code here. Never give the code to
          anyone or paste it into a website.
        </p>
        <p>Lykeion server: {{ googleServer }}</p>
        <label for="google-signin-code">Code from your browser</label>
        <input
          id="google-signin-code"
          :value="googleCode"
          type="password"
          autocomplete="off"
          spellcheck="false"
          @input="googleCode = ($event.target as HTMLInputElement).value"
        />
        <p v-if="googleCodeError" role="alert">{{ googleCodeError }}</p>
        <button type="button" class="button" :disabled="googleCodeBusy" @click="submitGoogleCode">
          Continue
        </button>
        <button type="button" class="button" @click="cancelGoogleSignIn">Cancel sign-in</button>
      </template>
      <p v-else>Verifying your account…</p>
    </div>
  </dialog>
  <DiscardDraftDialog />
  <div
    v-if="
      verification?.resumed ||
      accountViewBlocked(!!route.meta.public, me.data.value?.id, switchingAccount)
    "
    class="center-empty account-verification"
    role="status"
  >
    <p v-if="accountSwitchError || me.isError.value" role="alert">
      {{ accountSwitchError || 'Could not verify your account. Try again.' }}
    </p>
    <p v-else>Verifying your account…</p>
    <button
      v-if="accountSwitchError || me.isError.value"
      class="button"
      :disabled="accountSwitchBusy"
      @click="retryAccountIdentity"
    >
      Try again
    </button>
  </div>
  <RouterView v-else-if="route.meta.bare && (!authLost || route.meta.public)" />
  <div
    v-else-if="!authLost && !unauthorized && !onboardingTarget && !switchingAccount"
    class="application"
    :class="{
      'sidebar-hidden': collapsed,
      'sidebar-resizing': rail.dragging.value,
      'aristotle-shell': aristotleShell || inboxShell,
      desktop,
      'study-detail-open': Boolean(cardId),
    }"
    :style="{ '--rail-width': rail.width.value + 'px' }"
  >
    <WorkspaceTabs
      v-if="me.data.value?.id"
      :key="me.data.value.id"
      :title="tabTitle"
      :icon="headingIcon"
    />
    <!-- Outside the rails, so it stays reachable while the sidebar is hidden. -->
    <button
      class="icon-button sidebar-toggle"
      aria-label="Toggle left sidebar"
      :aria-expanded="!collapsed"
      @click="collapsed = !collapsed"
    >
      <Icon name="sidebar" :size="15" />
    </button>
    <!-- Kept mounted while the navigation is shown: the session teleports
         its sidebar into the slot and would lose it otherwise. -->
    <div
      v-if="cowriteShell"
      v-show="railView === 'context'"
      class="sidebar coresearch cowrite-context-rail"
      :inert="collapsed || undefined"
      :aria-hidden="collapsed || undefined"
    >
      <SidebarBrand
        :current="current"
        @reselect="changeRail(railView === 'context' ? 'nav' : 'context')"
      />
      <div id="cowrite-context-rail" class="cowrite-context-slot" />
      <SidebarFooter
        v-if="railView === 'context'"
        ref="sidebarFooter"
        :user-name="userName"
        :workspace-name="workspaceName"
        :avatar-url="me.data.value?.avatar_url"
        :menu-open="workspaceMenu"
        :help-open="help"
        @toggle-workspace="toggleWorkspace"
        @toggle-help="toggleHelp"
      />
    </div>
    <ConversationRail v-else-if="aristotleShell && railView === 'context'" @search="openSearch">
      <template #brand>
        <SidebarBrand
          :current="current"
          @reselect="changeRail(railView === 'context' ? 'nav' : 'context')"
        />
      </template>
      <template #footer>
        <SidebarFooter
          ref="sidebarFooter"
          :user-name="userName"
          :workspace-name="workspaceName"
          :avatar-url="me.data.value?.avatar_url"
          :menu-open="workspaceMenu"
          :help-open="help"
          @toggle-workspace="toggleWorkspace"
          @toggle-help="toggleHelp"
        />
      </template>
    </ConversationRail>
    <DecisionRail v-if="inboxShell" v-show="railView === 'context'" @search="openSearch">
      <template #brand>
        <SidebarBrand
          :current="current"
          @reselect="changeRail(railView === 'context' ? 'nav' : 'context')"
        />
      </template>
      <template #footer>
        <SidebarFooter
          ref="sidebarFooter"
          :user-name="userName"
          :workspace-name="workspaceName"
          :avatar-url="me.data.value?.avatar_url"
          :menu-open="workspaceMenu"
          :help-open="help"
          @toggle-workspace="toggleWorkspace"
          @toggle-help="toggleHelp"
        />
      </template>
    </DecisionRail>
    <div
      v-if="workspaceMenu"
      id="workspace-menu"
      ref="workspacePopup"
      class="shell-popup workspace-popup"
      role="menu"
      aria-label="Workspace"
      @keydown="popupKey($event, workspacePopup, 'workspace')"
    >
      <p class="workspace-profile">
        <span>{{ me.data.value?.email }}</span>
      </p>
      <button
        v-for="machine in lowSpace"
        :key="machine.daemonId"
        role="menuitem"
        class="disk-full"
        @click="go('settings/storage')"
      >
        <Icon name="flag" :size="16" />Disk nearly full on {{ machine.name }}
      </button>
      <button
        role="menuitem"
        :class="{ selected: current === 'settings' }"
        :aria-current="current === 'settings' ? 'page' : undefined"
        @click="go('settings')"
      >
        <Icon name="settings" :size="16" />Settings
      </button>
      <button
        role="menuitem"
        :class="{ selected: current === 'lab-chart' }"
        :aria-current="current === 'lab-chart' ? 'page' : undefined"
        @click="go('lab-chart')"
      >
        <Icon name="network" :size="16" />Lykeion
      </button>
      <div class="shell-menu-divider" />
      <small class="workspace-menu-label">Workspaces</small>
      <button
        v-for="w in workspaces.data.value ?? []"
        :key="w.id"
        role="menuitem"
        @click="chooseWorkspace(w.id)"
      >
        <span class="workspace-avatar">{{ w.name[0] }}</span>
        <span class="workspace-popup-name" :title="w.name">{{ w.name }}</span>
        <Icon v-if="w.id === workspaceId" name="check" class="push-right" :size="14" />
      </button>
      <button role="menuitem" @click="go('onboarding?step=workspace')">
        <Icon name="plus" :size="16" />Create workspace
      </button>
      <div class="shell-menu-divider" />
      <button role="menuitem" class="danger-menu-item" @click="logOut">
        <Icon name="logout" :size="16" />Log out
      </button>
    </div>
    <aside
      v-if="(!aristotleShell && !cowriteShell && !inboxShell) || railView === 'nav'"
      class="sidebar"
      :inert="collapsed || undefined"
      :aria-hidden="collapsed || undefined"
      aria-label="Workspace navigation"
    >
      <SidebarBrand
        :current="current"
        @reselect="changeRail(railView === 'context' ? 'nav' : 'context')"
      />
      <div class="quick-actions">
        <button
          class="nav-item palette-trigger"
          aria-label="Search"
          aria-keyshortcuts="Meta+K Control+K"
          @click="openSearch"
        >
          <Icon name="search" />Search…<kbd class="push-right">⌘K</kbd>
        </button>
        <button class="nav-item" aria-label="New" aria-keyshortcuts="C" @click="openCreate()">
          <Icon name="edit" />New<kbd class="push-right">C</kbd>
        </button>
      </div>
      <nav>
        <template v-for="(group, groupIndex) in groups" :key="group.name"
          ><section
            v-if="groupIndex === 1 && pinnedCards.length"
            class="nav-group pinned-study-group"
          >
            <button
              class="nav-caption pinned-caption"
              :aria-label="`Pinned ${pinnedCards.length}`"
              :aria-expanded="pinnedExpanded"
              @click="pinnedExpanded = !pinnedExpanded"
            >
              Pinned<Icon :name="pinnedExpanded ? 'down' : 'right'" :size="11" /></button
            ><template v-if="pinnedExpanded"
              ><RouterLink
                v-for="card in pinnedCards"
                :key="card.id"
                :to="'/studies/' + card.id"
                class="nav-item"
                :class="{ selected: cardId === card.id }"
                ><Icon
                  :name="card.ending ? 'check' : 'circle'"
                  :class="card.flag ? 'pinned-blocked' : ''"
                  :size="14"
                /><span>{{ studyDisplayTitle(card.title) }}</span></RouterLink
              ></template
            >
          </section>
          <section class="nav-group">
            <div v-if="group.name" class="nav-caption">{{ group.name }}</div>
            <RouterLink
              v-for="item in group.items"
              :key="item.id"
              :to="'/' + item.id"
              class="nav-item"
              :class="{ selected: current === item.id }"
              :aria-current="current === item.id ? 'page' : undefined"
              ><Icon :name="item.icon" />{{ item.name }}</RouterLink
            >
          </section></template
        >
      </nav>
      <SidebarFooter
        ref="sidebarFooter"
        :user-name="userName"
        :workspace-name="workspaceName"
        :avatar-url="me.data.value?.avatar_url"
        :menu-open="workspaceMenu"
        :help-open="help"
        @toggle-workspace="toggleWorkspace"
        @toggle-help="toggleHelp"
      />
    </aside>
    <button
      class="sidebar-handle"
      role="separator"
      aria-orientation="vertical"
      aria-label="Resize left sidebar"
      :aria-valuenow="rail.width.value"
      :aria-valuemin="219"
      :aria-valuemax="rail.maximum.value"
      @pointerdown="rail.pointerdown($event, () => (collapsed = !collapsed))"
      @keydown="rail.keydown"
      @click="$event.detail === 0 && (collapsed = !collapsed)"
    />
    <main class="main-pane">
      <PlanBanner v-if="!shellPending && !shellFailure" />
      <header
        v-if="current !== 'settings' && !route.meta.ownHeader && !shownReport"
        class="page-header"
        :class="{
          'machine-detail-shell-heading': current === 'machines' && route.params.machineId,
        }"
      >
        <div
          v-if="
            (['studies', 'my-studies'].includes(current ?? '') && !cardId) ||
            current === 'decisions'
          "
          class="study-heading"
        >
          <h1>{{ heading }}</h1>
          <a
            class="header-doc-link"
            :href="
              current === 'decisions'
                ? 'https://app.lykeion.tech/docs/decisions/'
                : 'https://app.lykeion.tech/docs/scientific-stages/'
            "
            target="_blank"
            rel="noopener noreferrer"
            >{{
              current === 'decisions'
                ? 'Learn about Decisions ↗'
                : 'Learn about scientific stages ↗'
            }}</a
          >
        </div>
        <h1 v-else>{{ heading }}</h1>
        <span id="page-header-count" class="page-header-count" />
        <div id="page-header-actions" class="page-header-actions" />
      </header>
      <small v-if="reconnecting" class="reconnecting shared-reconnecting" role="status"
        >Reconnecting…</small
      >
      <div v-if="shellFailure" class="center-empty" role="alert">
        <Icon name="link" :size="32" />
        <p>{{ shellFailure.message }}</p>
        <button class="button" :disabled="shellRetrying" @click="retryShell">Try again</button>
      </div>
      <div v-else-if="shellPending" class="center-empty" role="status">
        <Icon name="refresh" :size="28" /><span>Loading workspace…</span>
      </div>
      <template v-else>
        <RouterView />
        <RouterView v-if="cardId" name="detail" @close="go(current ?? 'studies')" />
      </template>
    </main>
    <AristotleWindow
      v-if="workspaceId && me.data.value?.id && !unauthorized && route.path !== '/decisions/new'"
      ref="labWindow"
      :key="workspaceId + ':' + me.data.value.id"
      :user-id="me.data.value.id"
      :study-id="cardId || shownReport?.id"
      :report-context="!cardId && !!shownReport"
      :study-title="shownCard ? studyDisplayTitle(shownCard.title) : shownReport?.title"
    />
    <CreateStudy
      v-if="composer.open"
      :assignee="composer.assignee"
      :project-id="composer.projectId"
      :coresearch-draft="composer.coresearchDraft"
      :question="composer.question"
      @close="closeComposer()"
    />
    <ReleaseHighlights v-if="showReleaseHighlights" @close="acknowledgeRelease" />
    <div
      v-if="help"
      id="help-menu"
      ref="helpPopup"
      class="shell-popup help-popup"
      role="menu"
      aria-label="Help"
      @keydown="popupKey($event, helpPopup, 'help')"
    >
      <button role="menuitem" @click="documentation">
        <Icon name="book" />Docs<Icon name="external" :size="10" /></button
      ><a
        role="menuitem"
        href="https://discord.gg/ed3jsMTs3"
        target="_blank"
        rel="noopener noreferrer"
        @click="help = false"
      >
        <img class="discord-icon" :src="discordIcon" alt="" />Discord<Icon
          name="external"
          :size="10" /></a
      ><button
        role="menuitem"
        @click="
          help = false;
          feedbackError = '';
          feedback = true;
        "
      >
        <MessageCircle :size="16" :stroke-width="1.7" />Feedback
      </button>
      <div class="shell-menu-divider" />
      <small class="shell-version">Version {{ version }}</small>
    </div>
    <template v-if="paletteOpen">
      <ConversationSearch v-if="paletteScope === 'conversations'" @close="paletteOpen = false" />
      <DecisionSearch v-else-if="paletteScope === 'decisions'" @close="paletteOpen = false" />
      <CommandPalette v-else @close="paletteOpen = false" />
    </template>
    <Modal v-if="feedback" title="Feedback" @close="feedback = false"
      ><form class="feedback-form" @submit.prevent="sendFeedback">
        <header>
          <h2>Feedback</h2>
          <button
            type="button"
            class="icon-button"
            aria-label="Close feedback"
            @click="feedback = false"
          >
            <Icon name="close" />
          </button>
        </header>
        <p>
          Describe the problem or suggestion. Your feedback will be sent to noreply@lykeion.tech.
        </p>
        <textarea
          v-model="feedbackText"
          autofocus
          maxlength="10000"
          :disabled="feedbackBusy"
          aria-label="Feedback"
          placeholder="What would you like to improve?"
        />
        <p v-if="feedbackError" role="alert">{{ feedbackError }}</p>
        <footer>
          <button class="button" type="button" @click="feedback = false">Close</button
          ><button class="button primary" :disabled="!feedbackText.trim() || feedbackBusy">
            {{ feedbackBusy ? 'Sending…' : 'Send feedback' }}
          </button>
        </footer>
      </form></Modal
    >
    <div v-if="notice" class="toast" role="status">
      {{ notice
      }}<button class="icon-button" aria-label="Dismiss notification" @click="notice = ''">
        <Icon name="close" :size="14" />
      </button>
    </div>
  </div>
</template>

<style scoped>
.workspace-popup .disk-full {
  color: #b7832a;
}
.verification-dialog {
  position: fixed;
  inset: 0;
  width: 100vw;
  height: 100vh;
  max-width: none;
  max-height: none;
  margin: 0;
  border: 0;
  background: var(--canvas);
  color: var(--text);
}
.verification-dialog::backdrop {
  background: var(--canvas);
}
.shell-popup {
  position: fixed;
  z-index: 70;
  background: color-mix(in srgb, var(--input) 90%, var(--text) 10%);
  border: 1px solid color-mix(in srgb, var(--border) 75%, transparent);
  border-radius: 8px;
  box-shadow: 0 7px 22px #00000014;
  padding: 4px;
  color: var(--text);
  font-size: 14px;
  backdrop-filter: blur(12px);
}
.shell-popup > button,
.shell-popup > a[role='menuitem'] {
  display: flex;
  align-items: center;
  gap: 7px;
  width: 100%;
  min-height: 28px;
  border-radius: 4px;
  padding: 4px 6px;
  text-align: left;
  font-size: 14px;
  line-height: 20px;
}
.shell-popup > a[role='menuitem']:hover,
.shell-popup > a[role='menuitem']:focus-visible,
.shell-popup > button:hover:not(:disabled),
.shell-popup > button:focus-visible {
  background: color-mix(in srgb, var(--surface) 28%, transparent);
  outline: none;
}
/* The open page's item takes the grey of the rail's open section. */
.shell-popup > button.selected {
  background: var(--selected);
  color: var(--text);
}
.shell-popup > button:disabled {
  opacity: 0.5;
}
.shell-menu-divider {
  height: 1px;
  background: color-mix(in srgb, var(--surface) 35%, transparent);
  margin: 4px -4px;
}
/* The same inset on both sides, so the menu sits centred in the sidebar. */
.workspace-popup {
  left: var(--sidebar-end-inset);
  bottom: 48px;
  width: min(
    calc(var(--sidebar-width) - 2 * var(--sidebar-end-inset)),
    calc(100vw - 2 * var(--sidebar-end-inset))
  );
  max-height: calc(100dvh - 60px);
  overflow-y: auto;
}
.workspace-popup > .workspace-profile {
  display: flex;
  align-items: center;
  margin: 0;
  padding: 12px 6px 2px;
  gap: 12px;
}
.workspace-profile > span:last-child,
.workspace-popup-name {
  min-width: 0;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.workspace-profile > span:last-child {
  color: var(--muted);
}
.workspace-menu-label {
  display: block;
  font-size: 13px;
  line-height: 20px;
  color: var(--muted);
  padding: 12px 6px 2px;
}
.workspace-popup .workspace-avatar {
  height: 18px;
  width: 18px;
  font-size: 11px;
  background: color-mix(in srgb, var(--surface) 30%, transparent);
}
.workspace-popup .push-right {
  color: var(--primary-text);
  flex: none;
}
.shell-popup > .danger-menu-item {
  color: #cc344b;
}
.help-popup {
  left: 184px;
  bottom: 48px;
  width: max-content;
}
.help-popup > :is(button, a[role='menuitem']) {
  padding-right: 16px;
}
.discord-icon {
  width: 16px;
  height: 16px;
  flex: none;
}
.help-popup > :is(button, a) > .icon:last-child:not(:first-child) {
  margin-left: 0;
  color: var(--muted);
}
.shell-version {
  display: block;
  font-size: 13px;
  line-height: 20px;
  color: var(--muted);
  padding: 0 5px 1px;
  white-space: nowrap;
}
.feedback-form {
  padding: 24px;
  display: grid;
  gap: 18px;
}
.feedback-form header {
  display: flex;
  justify-content: space-between;
  align-items: center;
}
.feedback-form h2 {
  font-size: 18px;
}
.feedback-form p {
  font-size: 13px;
  line-height: 20px;
  color: var(--muted);
}
.feedback-form textarea {
  min-height: 150px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--surface);
  resize: none;
  padding: 10px;
  font: inherit;
  line-height: 22px;
}
.feedback-form footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
@media (max-width: 1750px) {
  .study-detail-open .aristotle-launcher {
    display: none;
  }
}
</style>

<style scoped>
.pinned-caption {
  display: flex;
  align-items: center;
  gap: 4px;
  width: 100%;
  text-align: left;
}
.pinned-study-group .nav-item > span {
  white-space: nowrap;
  text-overflow: ellipsis;
  overflow: hidden;
}
.pinned-blocked {
  color: #dc354d;
}
.reconnecting {
  margin-left: auto;
  color: var(--muted);
  font-size: 13px;
}
.shared-reconnecting {
  flex: none;
  align-self: flex-end;
  padding: 4px 16px;
}
</style>

<style scoped>
.study-heading {
  display: flex;
  align-items: baseline;
  gap: 8px;
}
.header-doc-link {
  color: var(--primary-text);
  font-size: 13px;
  line-height: 1.3;
}
.page-header-count {
  margin-left: 8px;
  color: var(--muted);
  font-size: 13px;
}
.page-header-actions {
  display: flex;
  align-items: center;
  margin-left: auto;
}
.application {
  --sidebar-width: var(--rail-width);
  --sidebar-end-inset: 10px;
}
.application .sidebar {
  flex-basis: var(--sidebar-width);
  width: var(--sidebar-width);
  overflow: hidden;
  transition:
    flex-basis 220ms cubic-bezier(0.22, 1, 0.36, 1),
    width 220ms cubic-bezier(0.22, 1, 0.36, 1),
    padding 220ms cubic-bezier(0.22, 1, 0.36, 1);
}
.application.sidebar-hidden .sidebar {
  display: flex;
  flex-basis: 0;
  width: 0;
  padding-inline: 0;
}
.application.sidebar-resizing .sidebar {
  transition: none;
}
@media (prefers-reduced-motion: reduce) {
  .application .sidebar {
    transition: none;
  }
}
.application .sidebar-handle {
  left: calc(var(--rail-width) - 5px);
}
/* Sits in the brand row's left gap, left of the wordmark. */
.sidebar-toggle {
  position: fixed;
  top: 60px;
  left: 10px;
  z-index: 40;
  width: 28px;
  height: 32px;
}
.application.sidebar-hidden .sidebar-handle {
  left: 0;
}
.sidebar-handle:focus-visible {
  outline: 2px solid var(--primary-text);
  outline-offset: -2px;
}
</style>

<style scoped>
.machine-detail-shell-heading {
  position: absolute;
  z-index: 4;
  height: 0;
  padding: 0;
  border: 0;
}
.machine-detail-shell-heading h1 {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
  white-space: nowrap;
}
.sidebar-hidden :deep(.machine-breadcrumb) {
  padding-left: 32px;
}
.machine-detail-shell-heading .icon-button {
  position: absolute;
  top: 12px;
  left: 12px;
}
</style>

<style>
@media (max-width: 760px) {
  .application.aristotle-shell {
    --sidebar-width: 200px;
  }
  .application.aristotle-shell:not(.sidebar-hidden) .sidebar {
    display: flex;
    flex-direction: column;
  }
  .application.aristotle-shell:not(.sidebar-hidden) .main-pane {
    min-width: 0;
  }
}
</style>

<style>
@media (max-width: 700px) {
  .application.aristotle-shell {
    --aristotle-mobile-dock-height: 64px;
    --sidebar-width: 262px;
    --sidebar-end-inset: 11px;
    padding-bottom: var(--aristotle-mobile-dock-height);
  }
  .application.aristotle-shell:not(.sidebar-hidden) .sidebar {
    position: fixed;
    left: 0;
    top: 62px;
    bottom: var(--aristotle-mobile-dock-height);
    z-index: 25;
    background: var(--canvas);
    border-right: 1px solid var(--border);
  }
  .application.aristotle-shell .main-pane {
    width: 100%;
  }
}
</style>

<style>
.application .sidebar.cowrite-context-rail {
  padding: 0;
  overflow: hidden;
  background: var(--sidebar);
}
.application .cowrite-context-rail .task-sidebar {
  padding-top: 0;
}
.application .sidebar.cowrite-context-rail .task-sidebar :is(div, button, span, p, strong, small) {
  color: #666a6d;
}
[data-theme='dark']
  .application
  .sidebar.cowrite-context-rail
  .task-sidebar
  :is(div, button, span, p, strong, small, .tsb-member-list) {
  color: var(--muted);
}
[data-theme='dark']
  .application
  .sidebar.cowrite-context-rail
  .task-sidebar
  :is(
    .tsb-project-name,
    .tsb-members-title,
    .ms-outline > div,
    .tsb-switch-tab[aria-selected='true'],
    .tsb-file-open[aria-current] .tsb-file-name,
    .tsb-chat-open[aria-current] .tsb-chat-title,
    .ms-outline-row[aria-current]
  ) {
  color: var(--text);
}
.application .cowrite-context-rail > .sidebar-brand {
  margin: 0 10px 12px;
}
.application .cowrite-context-rail > .sidebar-bottom {
  padding: 0 10px;
  flex: none;
}
.application .cowrite-context-slot {
  display: flex;
  flex: 1;
  min-height: 0;
}
.application .cowrite-context-slot > * {
  flex: 1;
  min-width: 0;
}
/* With the sidebar hidden the toggle sits over the page's top-left corner;
   each page's header starts just past it while the page keeps its full width. */
.application.sidebar-hidden
  :is(
    .main-pane > .page-header,
    .study-heading,
    .project-heading,
    .aristotle-header,
    .coresearch-list-header,
    .agent-create-header,
    .team-breadcrumb
  ) {
  padding-left: 44px;
}
.application.sidebar-hidden .agent-detail-page .detail-breadcrumb {
  padding-left: 28px;
}
.application.sidebar-hidden .settings-rail > h1 {
  padding-left: 34px;
}
</style>
