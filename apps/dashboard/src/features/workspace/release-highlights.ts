import { version } from '../../../../../package.json';
import { readText, writeText } from '../../storage';

type Highlight = {
  title: string;
  description: string;
  icon: string;
  color: 'blue' | 'green' | 'violet';
  details: [string, string, string];
};

// Each release includes its own reviewed copy and feature illustration.
const releases: Record<string, readonly Highlight[]> = {
  '0.2.12': [
    {
      title: 'Choose the model for a study',
      description:
        'Pick one OpenRouter model, open-weight or not, to do a study’s work. It runs in OpenCode on your computer with your own key, and auditors keep their own model. Choose it in New study, or change it later in the study’s Properties.',
      icon: 'sparkles',
      color: 'blue',
      details: ['Your OpenRouter key', 'One model for the work', 'Auditors keep theirs'],
    },
    {
      title: 'Run on Grok Build',
      description:
        'A machine with Grok Build 2.0 or later can now run studies on it. Install it there, sign in with grok login, then look for it in Machines. A run uses only your Grok sign-in, not your MCP servers, rules, skills or memory. Grok Build runs only your own studies, even on a shared machine.',
      icon: 'plug',
      color: 'green',
      details: ['Install Grok Build', 'Sign in to Grok', 'Pick its runtime'],
    },
    {
      title: 'Share a machine with an API key',
      description:
        'Colleagues’ studies no longer use your own sign-ins. On a shared Linux machine, save your provider’s API key, and colleagues can run on Claude Code, Codex or Hermes Agent, paid by that key. If you shared Claude Code, Codex or Devin before, sign out of it and sign in again. If you shared Hermes Agent, give it a new API key and delete the old one.',
      icon: 'share',
      color: 'violet',
      details: ['Save an API key', 'Share the machine', 'Your key pays'],
    },
  ],
  '0.2.11': [
    {
      title: 'Import your agents',
      description:
        'Bring an agent you wrote for Claude Code, Codex or another provider into Lykeion. On the Agents page, select New agent, then Import agent: choose your computer to see the agents on it, or choose a file. You check everything before it is created.',
      icon: 'download',
      color: 'blue',
      details: ['On your computer', 'Import agent', 'In your lab'],
    },
    {
      title: 'Choose your built-in agents',
      description:
        'Turn off the built-in Teams your lab doesn’t use, in Settings, Built-in agents. They and their agents leave your lists and pickers, and past work keeps their names. New labs choose them during setup.',
      icon: 'team',
      color: 'green',
      details: ['Built-in Teams', 'On or off', 'Only what you use'],
    },
    {
      title: 'Write papers faster in Cowrite',
      description:
        'Save several notes on a paper and send them to the agent in one message, then keep or undo all its changes in a file at once. Cowrite also suggests over 500 LaTeX commands, and citations in the PDF take you to their reference.',
      icon: 'edit',
      color: 'violet',
      details: ['Several notes', 'One message', 'Keep all or undo all'],
    },
  ],
  '0.2.10': [
    {
      title: 'Prove theorems with Lean',
      description:
        'Open Proofs and state a theorem in words or in Lean. Agents write the exact statement, you approve it, and they try to prove or disprove it. Lean checks the result against the statement you approved. Autoresearch is now in Settings.',
      icon: 'sigma',
      color: 'violet',
      details: ['Infinitely many primes', 'You approve the statement', 'Lean checks the proof'],
    },
    {
      title: 'Check proofs with Lean',
      description:
        'In Experimentation, an agent can check a Lean 4 file, with Mathlib if it needs it. Validation rechecks the files your results cite, and Files shows what Lean confirmed. Lean checks the proof; read the statement to see that it says what you meant.',
      icon: 'check',
      color: 'green',
      details: ['Builds in Lean', 'Rechecked in Validation', 'You read the statement'],
    },
  ],
  '0.2.9': [
    {
      title: 'Performance improvements and UI refinements',
      description:
        'Lykeion opens faster and stays connected through brief network hiccups. Settings, Storage maps what fills each disk, Updates has moved to the sidebar, and Coresearch chats show when each message was sent.',
      icon: 'sparkles',
      color: 'blue',
      details: ['Faster loading', 'Storage map', 'Updates in the sidebar'],
    },
  ],
  '0.2.8': [
    {
      title: 'Share a chat',
      description:
        'Share a study, or an experiment chat in Coresearch, with a colleague outside the workspace. Select Share, then Copy link: anyone signed in to Lykeion can read its messages, hand-ins and step titles as they were when you shared it.',
      icon: 'share',
      color: 'blue',
      details: ['Copy link', 'Update to now', 'Stop sharing'],
    },
    {
      title: 'Findings first',
      description:
        'A finished stage now opens with its main finding and a numbered list of the sources the study stands on. DOIs, PubMed and arXiv IDs in hand-ins link to the paper, and Read the full message opens the agent’s whole reply.',
      icon: 'book',
      color: 'green',
      details: ['Main finding', 'Numbered sources', 'Linked papers'],
    },
  ],
  '0.2.7': [
    {
      title: 'Plugins for your research apps',
      description:
        'Connect Notion, Google Drive, Zotero, Benchling and other research apps under Settings, Plugins. Owners and admins connect an app once and decide whether studies can use it; every call is recorded in the study.',
      icon: 'puzzle',
      color: 'green',
      details: ['13 research apps', 'Sign in once per workspace', 'Switch off any time'],
    },
    {
      title: 'Manage billing in Settings',
      description:
        'Owners change the plan, update the card, download invoices or cancel under Settings, Billing; each button opens Stripe at that step. Everyone else sees the plan and who its owners are.',
      icon: 'card',
      color: 'blue',
      details: ['Adjust plan', 'Invoices and card', 'Owners named'],
    },
  ],
  '0.2.6': [
    {
      title: 'Plans for your lab',
      description:
        'Work alone for free, or share one workspace with up to 5 people on Group and 10 on Lab, for one price per workspace. Owners choose and change the plan in Settings, under Plan.',
      icon: 'card',
      color: 'blue',
      details: ['One price per workspace', 'Monthly or yearly', 'Cancel at any time'],
    },
    {
      title: 'Jev in the Lab plan',
      description:
        'In a Lab or Enterprise workspace, an owner can turn on Jev in Settings, under Plan. It then reviews studies whose owner has no TypeSafe key.',
      icon: 'check',
      color: 'violet',
      details: ['No key needed', 'An owner turns it on', 'Your own key comes first'],
    },
  ],
  '0.2.5': [
    {
      title: 'Run on Hermes Agent',
      description:
        'A machine with Hermes Agent installed and set up can now run studies on it. A run uses your Hermes model, provider, skills and persona; its memory, messaging, scheduling and delegation tools stay out of the study. Shared machines can offer Hermes too.',
      icon: 'plug',
      color: 'violet',
      details: ['Install Hermes', 'Your model and skills', 'Pick its runtime'],
    },
  ],
  '0.2.3': [
    {
      title: 'Run on more agents',
      description:
        'Besides Claude Code and Codex, a machine can now run OpenCode, Kimi Code, Kiro, Devin, GitHub Copilot, Antigravity and Qwen Code. Install and sign in to one, and it appears as a runtime in Settings. Some keep their sign-in in a keychain, so those run only on your own machine.',
      icon: 'plug',
      color: 'blue',
      details: ['Install the CLI', 'More agents', 'Pick its runtime'],
    },
  ],
  '0.2.2': [
    {
      title: 'Agents answer your follow-ups',
      description:
        'Message a study and the agent that last worked on it replies from the study’s recorded evidence, without changing its stage, outputs or completion. If you ask for more work, the reply offers Reopen study, Redo this stage or Start a follow-up study.',
      icon: 'chat',
      color: 'blue',
      details: ['Reopen study', 'Redo this stage', 'Start a follow-up study'],
    },
    {
      title: 'Create an agent without a stage',
      description:
        'When you create an agent, choose No stage for a role that only works inside Teams. Set a stage later in its Settings when you want to assign it a one-agent study.',
      icon: 'team',
      color: 'green',
      details: ['No stage', 'Team member', 'Stage set later'],
    },
    {
      title: 'Choose Aristotle’s harness and model',
      description:
        'The model menu in Aristotle’s window lists your connected harnesses, then the models that harness offers, each with its description. Switching harness keeps the menu open so you can pick its model.',
      icon: 'chat',
      color: 'violet',
      details: ['Harness', 'Model', 'Your machine'],
    },
  ],
  '0.2.1': [
    {
      title: 'Draft a paper from a finished study',
      description:
        'A finished study’s Activity ends with a Paper draft card. Create paper fills a LaTeX template with the question, results, figures and recorded sources, and opens it in Cowrite already compiled.',
      icon: 'file',
      color: 'blue',
      details: ['LaTeX template', 'Recorded references', 'Compiled in Cowrite'],
    },
    {
      title: 'Let the Cowrite agent write it',
      description:
        'Draft with agent adds the full report to the paper and asks the Cowrite agent to expand every section. Its edits arrive as changes you review.',
      icon: 'edit',
      color: 'green',
      details: ['Full report', 'Agent draft', 'Reviewed changes'],
    },
    {
      title: 'Bring several studies into one paper',
      description:
        'Add to paper puts another study’s report, figures and references into an existing paper, and the agent works them in. When you create a study, choose No paper if it shouldn’t end with one.',
      icon: 'layers',
      color: 'violet',
      details: ['Add to paper', 'Merged references', 'Draft paper or No paper'],
    },
  ],
  '0.2.0': [
    {
      title: 'Studies run further on their own',
      description:
        'Teams get a hand-in problem back while they can still fix it, and a leader waiting on a member frees its machine slot for that member. A planning stage that can’t proceed gets one automatic redo, so fewer studies stop to wait for you.',
      icon: 'team',
      color: 'blue',
      details: ['Immediate fixes', 'Team hand-offs', 'Automatic redo'],
    },
    {
      title: 'Ask how much, not only whether',
      description:
        'For a descriptive question, a Team can hand in an estimate with a defined measure and method. Jev reviews the method, and Validation reproduces the measurement before the study reports it.',
      icon: 'search',
      color: 'green',
      details: ['Estimate', 'Reviewed method', 'Reproduced measurement'],
    },
    {
      title: 'Claims checked against what agents read',
      description:
        'Jev checks Grounding claims against the full text an agent fetched through Sources. Each reported number points to the script run and JSON field that produced it.',
      icon: 'check',
      color: 'violet',
      details: ['Fetched full text', 'Checked claims', 'Traced numbers'],
    },
  ],
  '0.1.15': [
    {
      title: 'Draft a To-do from Slack',
      description:
        'Use /to-do in Slack to give Aristotle a research question. It saves the draft in your lab and sends you a link so you can review it before starting.',
      icon: 'chat',
      color: 'blue',
      details: ['Slack /to-do', 'Aristotle drafts', 'Review in To-do'],
    },
    {
      title: 'Organize studies together',
      description:
        'Workspace members can add a colleague’s To-do or study to a project, or delete it from the card’s menu. Both actions are available in Board and List.',
      icon: 'folder',
      color: 'green',
      details: ['Workspace studies', 'Card actions', 'Shared projects'],
    },
    {
      title: 'Browse skills installed on your machine',
      description:
        'Open Settings → Skills and choose Copy from runtime to browse local Claude Code and Codex skills. Valid skills still appear when another bundle can’t be imported.',
      icon: 'plug',
      color: 'violet',
      details: ['Connected runtime', 'Installed skills', 'Workspace library'],
    },
  ],
  '0.1.14': [
    {
      title: 'Trace a measurement to its exact field',
      description:
        'Study Review shows the saved value, its JSON field, and the hypothesis measure and unit. Values without a field binding still use the existing evidence checks and get a warning.',
      icon: 'check',
      color: 'blue',
      details: ['Saved output', 'Exact field', 'Verified measurement'],
    },
    {
      title: 'Check outcomes against a frozen comparison',
      description:
        'Validation uses replayed values to check outcomes such as above or below a baseline. If a study waits for an upgrade, update the daemon and it will resume from the queue.',
      icon: 'code',
      color: 'green',
      details: ['Hypothesis comparison', 'Replayed values', 'Outcome check'],
    },
    {
      title: 'Preserve each replay’s measurements',
      description:
        'When two scripts write to the same JSON path, Lykeion keeps each verified version with its execution so Validation can check both.',
      icon: 'play',
      color: 'violet',
      details: ['First execution', 'Second execution', 'Separate evidence'],
    },
  ],
  '0.1.13': [
    {
      title: 'Turn a Coresearch chat into a study',
      description:
        'After you’ve worked through a research question, Aristotle can offer a study draft. You can ask for one yourself, then review the brief, stage, assignee and project before starting.',
      icon: 'chat',
      color: 'blue',
      details: ['Coresearch discussion', 'Study draft', 'Review and start'],
    },
    {
      title: 'Create and organize To-dos',
      description:
        'Choose To-do in New study to save work for later. Use the card’s menu to add it to a project, or open the card when you’re ready to start.',
      icon: 'check',
      color: 'green',
      details: ['New study', 'To-do', 'Add to project'],
    },
    {
      title: 'Filter chats in a project',
      description:
        'Open a project’s Coresearches tab to find Experiment or Cowrite chats. The Filter menu also lets you view archived chats.',
      icon: 'folder',
      color: 'violet',
      details: ['Project Coresearches', 'Experiment and Cowrite', 'Active or archived'],
    },
    {
      title: 'Find public sources with web search',
      description:
        'Claude Code and Codex can use built-in web search to discover public sources. When agents cite a paper or dataset in a study, Lykeion records it through Sources.',
      icon: 'search',
      color: 'blue',
      details: ['Your agent', 'Public web search', 'Recorded study evidence'],
    },
  ],
  '0.1.12': [
    {
      title: 'Review a study without a TypeSafe key',
      description:
        'Lykeion records the server checks before asking you to approve. In Decisions, see what ran and when. If the checks are more than 24 hours old, Lykeion refreshes them in the background.',
      icon: 'check',
      color: 'blue',
      details: ['Stage evidence', 'Server checks', 'Owner decision'],
    },
    {
      title: 'Replay with saved inputs',
      description:
        'Validation restores the helper files and inputs saved under outputs/ by the run that produced the cited script. The replay recomputes its recorded measurements.',
      icon: 'play',
      color: 'green',
      details: ['Saved inputs', 'Validation replay', 'Recomputed results'],
    },
    {
      title: 'Find archived chats in your sidebar',
      description:
        'Expand Archived in Coresearch to reopen an Experiment or Cowrite chat. You can unarchive it from its menu and keep its project link.',
      icon: 'archive',
      color: 'violet',
      details: ['Coresearch', 'Archived chats', 'Open or restore'],
    },
  ],
  '0.1.11': [
    {
      title: 'Lykeion is coming to your phone',
      description:
        'Plan with Aristotle, start studies and follow their runs from your phone. We’ll tell you here when you can install the app.',
      icon: 'chat',
      color: 'blue',
      details: ['Plan', 'Lykeion mobile', 'Follow runs'],
    },
  ],
  '0.1.10': [
    {
      title: 'Share a chat with a project',
      description:
        'Add an Experiment or Cowrite chat to a project from its menu. Anyone who can view the project can read the conversation and download its saved artifacts from the project’s Coresearches tab.',
      icon: 'folder',
      color: 'blue',
      details: ['Your chat', 'Add to project', 'Coresearches tab'],
    },
    {
      title: 'Start with Aristotle',
      description:
        'Lykeion now opens in Coresearch. Machines, Slack and GitHub share one place: Settings → Connections.',
      icon: 'plug',
      color: 'violet',
      details: ['Coresearch', 'Settings', 'Connections'],
    },
  ],
  '0.1.9': [
    {
      title: 'Ask Aristotle from Slack',
      description:
        'Message Aristotle directly or @mention it in a channel. It answers in the thread, runs on your own machine, and cites the same evidence you’d see in Lykeion.',
      icon: 'chat',
      color: 'blue',
      details: ['Slack message', 'Aristotle', 'Answer in thread'],
    },
    {
      title: 'See the code behind a study',
      description:
        'Connect GitHub and pull requests that name a study, like LYK-12, appear on it with their checks and merge status. Lykeion only reads GitHub, and merging never moves a study.',
      icon: 'code',
      color: 'green',
      details: ['Pull request', 'LYK-12', 'CI · Merge status'],
    },
    {
      title: 'Research profiles',
      description:
        'Share your research profile with a workspace. When you plan a study, Aristotle can suggest colleagues whose background fits the work.',
      icon: 'user',
      color: 'violet',
      details: ['Your profile', 'Research directory', 'Colleague suggestions'],
    },
  ],
  '0.1.8': [
    {
      title: 'Inspect the replay behind a study',
      description:
        'Open a Study Report to inspect the automatic replay. Validation uses the original inputs and preserves where each piece of evidence came from.',
      icon: 'play',
      color: 'blue',
      details: ['Original inputs', 'Automatic replay', 'Validation'],
    },
    {
      title: 'Keep evidence files distinct',
      description:
        'Outputs with the same filename stay separate, so you can trace each file back to the run that produced it.',
      icon: 'file',
      color: 'green',
      details: ['First run', 'Same filename', 'Second run'],
    },
    {
      title: 'See how agents are set up',
      description:
        'Read the full default reporting instructions in Agent Settings and see team assignments in an agent’s work history.',
      icon: 'team',
      color: 'violet',
      details: ['Agent Settings', 'Reporting instructions', 'Team history'],
    },
  ],
};

export const releaseHighlights = releases[version];

export function isNewerRelease(current: string, previous: string): boolean {
  const stable = /^\d+\.\d+\.\d+$/;
  if (!stable.test(current) || !stable.test(previous)) return false;
  const prior = previous.split('.').map(Number);
  const difference = current
    .split('.')
    .map((part, index) => Number(part) - prior[index])
    .find((part) => part !== 0);
  return (difference ?? 0) > 0;
}

const seenKey = (account: string) => `lykeion.releaseHighlights:${account}`;

// Shown once per account and device: when this version has cards and the
// account last dismissed an older version, or none. Unreadable storage shows
// nothing rather than showing on every visit.
export function shouldShowRelease(account: string): boolean {
  const previous = readText(seenKey(account));
  return (
    Boolean(releaseHighlights?.length) &&
    (previous === null || (previous !== undefined && isNewerRelease(version, previous)))
  );
}

// Records this version as seen: on dismissal, and when an account finishes
// onboarding, so new accounts start without a "What's new" for a release
// they never used the previous version of.
export function markReleaseSeen(account: string) {
  writeText(seenKey(account), version);
}
