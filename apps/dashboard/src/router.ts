import { registerDraftNavigation } from './state/resource-draft';
import { lastPage, registerLastPage } from './state/last-page';
import {
  createRouter,
  createWebHashHistory,
  type RouteLocationNormalized,
  type RouteRecordRaw,
} from 'vue-router';

// Most views load eagerly so tab and page restoration see a settled route.
import CoresearchList from './features/coresearch/CoresearchList.vue';
import AristotleChat from './features/coresearch/AristotleChat.vue';
import StudyBoard from './features/studies/StudyBoard.vue';
import ResearchesView from './features/projects/ResearchesView.vue';
import ProofsView from './features/proofs/ProofsView.vue';
import ProofPage from './features/proofs/ProofPage.vue';
import AgentsView from './features/agents/AgentsView.vue';
import AgentDetail from './features/agents/AgentDetail.vue';
import StudyDetail from './features/studies/StudyDetail.vue';
import DecisionsView from './features/decisions/DecisionsView.vue';
import ManualDecisionCreate from './features/decisions/ManualDecisionCreate.vue';
import ColleaguesView from './features/workspace/ColleaguesView.vue';
import TeamsView from './features/teams/TeamsView.vue';
import TeamDetail from './features/teams/TeamDetail.vue';
import TeamForm from './features/teams/TeamForm.vue';
import MachinesView from './features/machines/MachinesView.vue';
import SettingsView from './features/workspace/SettingsView.vue';
import UpdatesView from './features/workspace/UpdatesView.vue';
import { pluginRedirect } from './features/workspace/settings/plugins/plugins-model';
import SignInView from './features/workspace/SignInView.vue';
import AcceptInvite from './features/workspace/AcceptInvite.vue';
import SharedChatView from './features/share/SharedChatView.vue';
import SlackLinkView from './features/workspace/SlackLinkView.vue';
import OnboardingView from './features/workspace/OnboardingView.vue';
import { legacyMachinesTarget } from './lib/machines-link';
import { followEarlyAddressChanges } from './lib/early-address';

// These carry three.js and the Cowrite editor and PDF reader: load them with
// their routes so other pages never pay for them.
const CoresearchProject = () => import('./features/coresearch/CoresearchProject.vue');
const CoresearchFileView = () => import('./features/coresearch/CoresearchFileView.vue');
const LabChartView = () => import('./features/lab-chart/LabChartView.vue');

declare module 'vue-router' {
  interface RouteMeta {
    // Sidebar destination the route belongs to.
    page?: string;
    // Page heading; App falls back to "Studies".
    title?: string;
    // Workspace tab label when it differs from the heading.
    tabTitle?: string;
    // Workspace tab icon when it differs from the sidebar destination's.
    tabIcon?: string;
    // Shown without the sidebar and tab strip.
    bare?: boolean;
    // Reachable without a session.
    public?: boolean;
    // The view draws its own heading instead of the shell's.
    ownHeader?: boolean;
  }
}

function param(route: Pick<RouteLocationNormalized, 'params'>, name: string) {
  const value = route.params[name];
  return (Array.isArray(value) ? value[0] : value) || undefined;
}

// Later slices' destinations stay unrouted until their slice.
const routes: RouteRecordRaw[] = [
  {
    path: '/coresearch',
    component: AristotleChat,
    meta: { page: 'coresearch', title: 'Coresearch', ownHeader: true, conversationRail: true },
  },
  {
    path: '/coresearch/new',
    component: AristotleChat,
    meta: { page: 'coresearch', title: 'New', tabTitle: 'Coresearch', ownHeader: true, conversationRail: true },
  },
  {
    path: '/coresearch/projects',
    component: CoresearchList,
    meta: { page: 'coresearch', title: 'Projects', ownHeader: true },
  },
  {
    path: '/coresearch/conversations/:conversationId',
    component: AristotleChat,
    meta: { page: 'coresearch', title: 'Coresearch', ownHeader: true, conversationRail: true },
  },
  {
    path: '/coresearch/artifacts/:projectId/:fileId',
    name: 'coresearch-artifact',
    component: CoresearchFileView,
    props: true,
    meta: { page: 'coresearch', title: 'File', ownHeader: true },
  },
  {
    path: '/coresearch/:projectId/:chatId?',
    component: CoresearchProject,
    props: true,
    meta: { page: 'coresearch', title: 'Coresearch', ownHeader: true, conversationRail: true },
  },
  { path: '/inbox/:itemId?', redirect: (route) => `/decisions/${route.params.itemId ?? ''}` },
  { path: '/updates', component: UpdatesView, meta: { page: 'updates', title: 'Updates' } },
  {
    path: '/projects',
    component: ResearchesView,
    props: true,
    meta: { page: 'projects', title: 'Projects' },
  },
  {
    path: '/projects/:id',
    component: ResearchesView,
    props: true,
    meta: { page: 'projects', title: 'Projects', ownHeader: true },
  },
  {
    // Where Autoresearch was before Settings: id, query and hash carry over.
    path: '/autoresearch/:id?',
    redirect: { name: 'autoresearch' },
  },
  { path: '/proofs', component: ProofsView, meta: { page: 'proofs', title: 'Proofs' } },
  {
    path: '/proofs/:id',
    component: ProofPage,
    props: true,
    meta: { page: 'proofs', title: 'Proofs', ownHeader: true },
  },
  {
    path: '/agents/new',
    component: AgentsView,
    props: { create: true },
    meta: { page: 'agents', title: 'Create an agent', tabTitle: 'Agents' },
  },
  { path: '/agents', component: AgentsView, meta: { page: 'agents', title: 'Agents' } },
  {
    path: '/agents/:id',
    component: AgentDetail,
    props: true,
    meta: { page: 'agents', title: 'Agents', ownHeader: true },
  },
  { path: '/', redirect: () => lastPage() },
  { path: '/signin', component: SignInView, meta: { bare: true, public: true, title: 'Sign in' } },
  {
    path: '/invite/:token',
    component: AcceptInvite,
    meta: { bare: true, title: 'Invitation' },
    props: (route) => ({ token: param(route, 'token') ?? '' }),
  },
  {
    path: '/shared/:token',
    component: SharedChatView,
    meta: { bare: true, title: 'Shared chat' },
    props: (route) => ({ token: param(route, 'token') ?? '' }),
  },
  {
    path: '/slack/link',
    component: SlackLinkView,
    meta: { page: 'slack-link', title: 'Link Slack', bare: true },
  },
  { path: '/onboarding', component: OnboardingView, meta: { bare: true, title: 'Set up' } },
  {
    path: '/studies/:cardId?',
    components: { default: StudyBoard, detail: StudyDetail },
    meta: { page: 'studies', title: 'Studies' },
    props: {
      default: { scope: 'workspace' },
      detail: (route) => ({ id: param(route, 'cardId') ?? '', citation: typeof route.query.cite === 'string' ? route.query.cite : undefined }),
    },
  },
  {
    path: '/my-studies/:cardId?',
    components: { default: StudyBoard, detail: StudyDetail },
    meta: { page: 'my-studies', title: 'My Studies' },
    props: {
      default: { scope: 'mine' },
      detail: (route) => ({ id: param(route, 'cardId') ?? '', citation: typeof route.query.cite === 'string' ? route.query.cite : undefined }),
    },
  },
  {
    path: '/decisions/new',
    component: ManualDecisionCreate,
    meta: { page: 'decisions', title: 'New decision', ownHeader: true },
  },
  {
    path: '/decisions/report/:cardId',
    component: () => import('./features/reports/StudyReport.vue'),
    meta: { page: 'decisions', title: 'Report', ownHeader: true },
    props: (route) => ({ cardId: param(route, 'cardId') ?? '' }),
  },
  {
    path: '/decisions/:itemId?',
    component: DecisionsView,
    meta: { page: 'decisions', title: 'Decisions' },
    props: (route) => ({ itemId: param(route, 'itemId') }),
  },
  {
    path: '/teams/new',
    component: TeamForm,
    meta: { page: 'teams', title: 'New Team' },
  },
  {
    path: '/teams',
    component: TeamsView,
    props: true,
    meta: { page: 'teams', title: 'Teams' },
  },
  {
    path: '/teams/:id',
    component: TeamDetail,
    props: true,
    meta: { page: 'teams', title: 'Teams', ownHeader: true },
  },
  {
    path: '/lab-chart',
    component: LabChartView,
    meta: { page: 'lab-chart', title: 'Lykeion' },
  },
  {
    path: '/colleagues',
    component: ColleaguesView,
    meta: { page: 'colleagues', title: 'Colleagues' },
  },
  {
    path: '/colleagues/:memberId',
    component: ColleaguesView,
    meta: { page: 'colleagues', title: 'Colleagues', ownHeader: true },
  },
  {
    path: '/machines/:machineId?',
    component: MachinesView,
    props: (route) => ({ machineId: param(route, 'machineId') }),
    meta: { page: 'machines', title: 'Machines' },
  },
  {
    path: '/settings/connections/plugins/:slug',
    component: SettingsView,
    meta: { page: 'settings', title: 'Settings' },
    beforeEnter: (to) => pluginRedirect(param(to, 'slug')),
    props: (route) => ({ section: 'plugins', pluginSlug: param(route, 'slug') }),
  },
  {
    path: '/settings/autoresearch/:id?',
    name: 'autoresearch',
    component: SettingsView,
    meta: { page: 'settings', title: 'Autoresearch', tabIcon: 'zap' },
    props: (route) => ({ section: 'autoresearch', autoresearchId: param(route, 'id') }),
  },
  {
    path: '/settings/:section?',
    component: SettingsView,
    meta: { page: 'settings', title: 'Settings' },
    props: (route) => ({
      section: String(route.query.tab || param(route, 'section') || 'profile'),
    }),
  },
  { path: '/:pathMatch(.*)*', redirect: '/coresearch' },
];

// Case-sensitive so a miscased path is an unknown path.
export const router = createRouter({ history: createWebHashHistory(), routes, sensitive: true });

// Some views load with their routes: an address changed while one of them loads
// as the first view is followed once it has loaded.
if (typeof window !== 'undefined') followEarlyAddressChanges(router, window);

// Old Settings → Machines and Settings → Updates links, including same-route query
// changes that skip beforeEnter.
router.beforeEach((to) => {
  // An Autoresearch link keeps its query, whatever it holds.
  if (to.meta.page !== 'settings' || to.name === 'autoresearch') return true;
  if (to.query.tab === 'autoresearch') return '/settings/autoresearch';
  if ((to.query.tab ?? param(to, 'section')) === 'updates') return '/updates';
  return legacyMachinesTarget(param(to, 'section'), to.query) ?? true;
});

registerDraftNavigation(router);
registerLastPage(router);
