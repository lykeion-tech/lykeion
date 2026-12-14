// Comparison pages. Every statement about another product must come from that maker's own page or repository,
// listed in `sources` with the date it was checked. Leave out anything that could not be confirmed there.
// Lykeion's own claims come from its README and docs. Re-check every source before changing `modified`.

export type ComparisonSource = { label: string; url: string; checked: string; supports: string };

export type Comparison = {
  name: string;
  maker: string;
  icon: string;
  /** The on-page H1 and the Article headline. */
  title: string;
  /** Summary for the index list, llms.txt, WebMCP and the Article description. */
  intro: string;
  /** The <title>, og:title and twitter:title. Kept to 60 characters so search results show it whole. */
  seoTitle: string;
  /** The meta, og: and twitter: description. Kept to 155 characters so search results show it whole. */
  seoDescription: string;
  /** The first paragraph: a direct answer that names both products and who each is for. */
  lede: string;
  overviewTitle: string;
  summary: string;
  tableTitle: string;
  rows: (readonly [string, string, string])[];
  sections: (readonly [string, ...string[]])[];
  faq: (readonly [string, string])[];
  /** The maker's main page; the full list is in `sources`. */
  source: string;
  sourceLabel: string;
  sources: ComparisonSource[];
  published: string;
  modified: string;
};

export const checked = '2026-12-09';
const published = '2026-11-16';
const modified = '2026-12-09';
const coScientistDate = '2026-12-10';
const labSoftwareDate = '2026-12-14';

const lykeionSources: ComparisonSource[] = [
  { label: 'Lykeion README', url: 'https://github.com/lykeion-tech/lykeion#readme', checked, supports: 'Lykeion’s licence (AGPL-3.0), self-hosting with Docker Compose, the desktop app for macOS and Linux, the supported agent CLIs and the missing Windows sandbox.' },
  { label: 'Lykeion releases', url: 'https://github.com/lykeion-tech/lykeion/releases', checked, supports: 'Lykeion’s current version (v0.2.5, released December 8, 2026).' },
];

// Re-read on labSoftwareDate: the README, and the latest release (v0.2.6, December 10, 2026).
const lykeionSourcesDec14: ComparisonSource[] = [
  { label: 'Lykeion README', url: 'https://github.com/lykeion-tech/lykeion#readme', checked: labSoftwareDate, supports: 'Lykeion’s licence (AGPL-3.0), self-hosting with Docker Compose, the desktop app for macOS and Linux, the supported agent CLIs, the missing Windows sandbox, and Coresearch projects with recorded runs and notebooks. It describes no LIMS, ELN, instrument connections or compliance certification.' },
  { label: 'Lykeion releases', url: 'https://github.com/lykeion-tech/lykeion/releases', checked: labSoftwareDate, supports: 'Lykeion’s current version (v0.2.6, released December 10, 2026).' },
];

const lykeionPrice = 'Open source: no licence fee to self-host; you pay for your agent CLI plans and your server. Hosted plans: $0 for one person, $39 a month ($390 a year) for up to 5 people, $79 a month ($790 a year) for up to 10, Enterprise custom';
const lykeionAgents = 'The agent CLIs you have signed in to: Claude Code, Codex, OpenCode, Kimi Code, Kiro, Devin, GitHub Copilot, Antigravity, Hermes Agent or Qwen Code';

export const comparisons = {
  'claude-science': {
    name: 'Claude Science', maker: 'Anthropic', icon: 'https://claude.com/favicon.ico',
    source: 'https://claude.com/science', sourceLabel: 'Claude: Claude Science (beta)',
    title: 'Claude Science vs. Lykeion: an open-source, self-hostable alternative',
    intro: 'Claude Science is Anthropic’s AI workbench, in beta on paid Claude plans. Lykeion is an open-source (AGPL-3.0), self-hostable alternative built around shared studies.',
    seoTitle: 'Open-source Claude Science alternative you can self-host',
    seoDescription: 'Want an AI science workbench you run yourself? Lykeion is open source (AGPL-3.0) and self-hosted, with Claude Code and other agents carrying gated studies.',
    lede: 'Claude Science is Anthropic’s AI workbench for scientists, available in beta on paid Claude plans (Pro, Max, Ultra, Team and Enterprise). Lykeion is the open-source (AGPL-3.0), self-hostable alternative: a shared research workspace where studies move through Grounding, Hypotheses, Experimentation and Validation, run by the agent CLIs you already use, such as Claude Code and Codex. Choose Claude Science for an integrated, Anthropic-hosted analysis workbench; choose Lykeion when your lab wants to run the software itself and steer agents through gated studies.',
    overviewTitle: 'A hosted workbench and an open-source lab.', tableTitle: 'How the tools compare.',
    summary: 'Claude Science runs in Claude. A coordinating agent works with specialist agents, analysis skills and scientific databases, and a reviewer agent checks citations and calculations. Lykeion organizes research around a shared workspace and a study board, where agents work across stages and people steer the work. Lykeion does not ship a model: its daemon drives agent CLIs, Claude Code included, inside the operating system’s sandbox.',
    rows: [
      ['Licence', 'Part of Claude, Anthropic’s commercial service', 'Open-source software under the GNU AGPL v3 (AGPL-3.0-only)'],
      ['Hosting', 'Runs in Claude; chats and files follow your Claude account’s data policies', 'Use the hosted app at app.lykeion.tech, or self-host the whole stack with Docker Compose'],
      ['Price', 'Included in Claude Pro, Max, Ultra, Team and Enterprise plans; it runs on the Claude models in your plan', 'Open source: no licence fee to self-host; you pay for your agent CLI plans and your server. Hosted plans: $0 for one person, $39 a month ($390 a year) for up to 5 people, $79 a month ($790 a year) for up to 10, Enterprise custom'],
      ['Platforms', 'Used through Claude. Code can run on your computer, in Anthropic’s cloud, on a lab Linux box, an HPC login node or your own cluster', 'Web app, plus a desktop app for macOS and Linux. Agents run on macOS or Linux machines; Windows can’t run agents yet'],
      ['Maturity', 'Public beta since June 30, 2026; moved from a standalone desktop app into Claude (updated December 3, 2026)', 'Pre-1.0: v0.2.5, released December 8, 2026'],
      ['Models and agents', 'Claude models: a coordinating agent plus specialist agents', 'The agent CLIs you have signed in to: Claude Code, Codex, OpenCode, Kimi Code, Kiro, Devin, GitHub Copilot, Antigravity, Hermes Agent or Qwen Code'],
      ['Research work', 'Literature, multi-step analysis, figures and manuscripts in one session', 'Studies on a shared board, alongside shared Experiment and Cowrite projects'],
      ['Review', 'A reviewer agent checks citations and calculations and flags untraceable numbers', 'Stage gates: server checks, then Jev’s review, or the owner’s approval'],
    ],
    sections: [
      ['What Claude Science does better', 'Claude Science is further along as a life-science analysis bench. It natively renders 3D protein structures, genome browser tracks and chemical structures, ships a life sciences plugin for genomics, single-cell, proteomics, structural biology and cheminformatics, and can query 60+ scientific databases. It manages compute for you, including in Anthropic’s cloud, and you can fork a session to compare two approaches. Lykeion has no comparable built-in scientific viewers or life-science plugin; for domain tools it relies on the agent CLI and the software on the machine you connect.'],
      ['Where Lykeion is different', 'Lykeion is open-source software you can run on your own server, so a lab can keep the workspace, studies and evidence on infrastructure it controls. Work is organized as studies on a board shared by the workspace: Grounding, Hypotheses, Experimentation and Validation give it a visible structure, and a stage advances only when its gate passes. Because it drives agent CLIs instead of one model, a lab can use Claude Code, Codex or another supported CLI in the same workspace.'],
      ['Which to choose', 'Choose Claude Science if you want an integrated, Claude-centred analysis session with scientific viewers, database access and managed compute, and you already pay for a Claude plan that includes it. Choose Lykeion if you need an open-source, self-hostable lab where several people and agents share studies, review gates decide when work moves on, and you pick the agent CLI. Note that Lykeion needs a macOS or Linux machine with a supported agent CLI signed in.'],
    ],
    faq: [
      ['Is there an open-source alternative to Claude Science?', 'Yes. Lykeion is open-source software under the GNU AGPL v3 and its source is on GitHub. It is not a one-for-one replacement: it has no comparable built-in scientific viewers or life-science plugin, and it organizes work as shared, gated studies.'],
      ['Can I self-host Lykeion?', 'Yes. The repository’s deploy/compose.yml runs the whole stack on one server with Docker Compose: PostgreSQL, Redis, the Go server and Caddy, which serves the website and dashboard.'],
      ['Does Lykeion need Claude?', 'No. Lykeion drives whichever supported agent CLI you have installed and signed in to on a macOS or Linux machine. Claude Code is one option; Codex, OpenCode, GitHub Copilot and others also work.'],
      ['How much does Claude Science cost?', 'Anthropic lists no separate price. Claude Science is in beta on Claude Pro, Max, Ultra, Team and Enterprise plans and runs on the Claude models included in your plan. Team and Enterprise admins must enable it first.'],
      ['How does review work in each?', 'In Claude Science, a reviewer agent checks citations and calculations and flags what it can’t trace. In Lykeion, the server runs deterministic checks at each stage gate, then Jev reviews under the owner’s own TypeSafe key, or without one on the Lab and Enterprise plans; otherwise the owner approves each stage.'],
    ],
    sources: [
      { label: 'Anthropic: Introducing Claude Science', url: 'https://www.anthropic.com/news/claude-science-ai-workbench', checked, supports: 'Launch on June 30, 2026 and the December 3, 2026 update; beta on Pro, Max, Ultra, Team and Enterprise plans; where code can run; the coordinating, specialist and reviewer agents; native rendering of protein structures, genome browser tracks and chemical structures; managed compute; session forking.' },
      { label: 'Claude: Claude Science (beta)', url: 'https://claude.com/science', checked, supports: 'Public beta; runs on the Claude models already in your plan; 60+ scientific databases; data stored under your Claude account’s policies; the move from the standalone desktop app into Claude; Team and Enterprise admins enable it.' },
      ...lykeionSources,
      { label: 'Lykeion docs: Jev', url: 'https://app.lykeion.tech/docs/jev/', checked, supports: 'How Lykeion’s stage review works, and whose TypeSafe key it runs under.' },
    ],
    published, modified,
  },
  'google-co-scientist': {
    name: 'Google Co-Scientist', maker: 'Google', icon: 'https://www.gstatic.com/images/branding/googleg/1x/googleg_standard_color_128dp.png',
    source: 'https://docs.cloud.google.com/gemini/enterprise/docs/co-scientist', sourceLabel: 'Google Cloud: Co-Scientist agent (preview)',
    title: 'Google Co-Scientist vs. Lykeion: from hypotheses to the whole study',
    intro: 'Google Co-Scientist is a Gemini-based multi-agent system that generates and ranks hypotheses. Lykeion is an open-source (AGPL-3.0), self-hostable lab where agents carry the whole study.',
    seoTitle: 'Open-source Google Co-Scientist alternative for labs',
    seoDescription: 'Google Co-Scientist ranks new hypotheses with Gemini. Lykeion is open source (AGPL-3.0), self-hostable and takes a study on to experiments and validation.',
    lede: 'Google Co-Scientist is a multi-agent system, built with Gemini, that turns a research goal into ranked hypotheses and a research proposal. Access is by request. Lykeion is an open-source (AGPL-3.0), self-hostable workspace where agents carry a study through Grounding, Hypotheses, Experimentation and Validation. Choose Co-Scientist to widen and rank the ideas worth testing; choose Lykeion to run the study around an idea, with recorded evidence and a review at every stage.',
    overviewTitle: 'A hypothesis engine and a lab.', tableTitle: 'How the tools compare.',
    summary: 'In Co-Scientist, a supervisor agent plans the work and directs specialist agents that propose, review, rank and refine hypotheses. In Lykeion, forming hypotheses is one of four stages on a shared study board: agents first ground the question in recorded sources, and later test the predictions and check the results.',
    rows: [
      ['Licence', 'Google’s hosted service, under Google Cloud’s pre-GA terms in Gemini Enterprise', 'Open-source software under the GNU AGPL v3 (AGPL-3.0-only)'],
      ['Hosting', 'Hosted by Google', 'Hosted app at app.lykeion.tech or self-hosted with Docker Compose'],
      ['Access', 'Restricted: ask your Google account team for Gemini Enterprise, or register interest at labs.google/science', 'Use the hosted app, or run it from the public repository'],
      ['Price', 'No price on the Co-Scientist pages we checked', 'Open source: no licence fee to self-host; you pay for your agent CLI plans and your server. Hosted plans: $0 for one person, $39 a month ($390 a year) for up to 5 people, $79 a month ($790 a year) for up to 10, Enterprise custom'],
      ['Maturity', 'Preview in Gemini Enterprise; experimental in Google Labs. First announced in February 2025', 'Pre-1.0: v0.2.5, released December 8, 2026'],
      ['Models and agents', 'Gemini: a supervisor and six specialist agents', 'The agent CLIs you have signed in to, such as Claude Code, Codex, OpenCode or GitHub Copilot'],
      ['Starting point', 'A research goal in plain language, with your own seed ideas if you have them', 'A research question, opened as a study on a shared board'],
      ['Evidence', 'Web search and databases such as ChEMBL and UniProt; AlphaFold in select collaborations', 'OpenAlex, Europe PMC and arXiv, plus files you attach. Every claim an agent keeps cites a recorded source'],
      ['Review', 'Agents critique each other’s ideas and rank them in a tournament of simulated debates', 'Stage gates: server checks, then Jev’s review, or the owner’s approval'],
      ['Where it ends', 'A research proposal for the scientist to review', 'Computational experiments with recorded runs, then validation of each hypothesis'],
    ],
    sections: [
      ['What Co-Scientist does better', 'Co-Scientist goes deeper on the hypothesis itself. Its agents can explore thousands of directions, debate them in pairs and keep improving the strongest, and Google says most of the computation goes into verifying them. Lykeion has no such tournament: its review asks whether each hypothesis can be proved wrong, rests on cited evidence and has already been tested.', 'Its ideas have also been tested at the bench. Google’s collaborators confirmed that drugs it proposed for acute myeloid leukaemia inhibit tumour viability in cell lines. Liver fibrosis work with Stanford found a repurposing candidate that blocked 91% of a scarring-linked response in lab tests. With Imperial College London, it independently proposed a gene-transfer mechanism that the researchers had already found but not yet published.', 'Google also ran independent evaluations of chemical, biological, radiological and nuclear misuse, and built safety classifiers from the findings.'],
      ['Where Lykeion is different', 'Lykeion keeps going after the hypothesis. Agents plan and run the analysis on attached or public data, the runs are recorded, and Validation checks each prediction against them. A stage advances only when its gate passes, so you can see what was checked and why the study moved on. Lykeion does not run a wet lab either: bench experiments stay with your team.', 'You also choose what it runs on. Co-Scientist is built with Gemini and hosted by Google. Lykeion is open-source software you can put on your own server, and it drives the agent CLIs you already use, so a lab can change agents without changing its workspace.'],
      ['Google’s Co-Scientist Workbench', 'Google Labs is inviting researchers to an early access program for Co-Scientist Workbench, an experiment that brings its science tools together. Google describes shared projects with a steerable agent, provenance features for checking claims, and work that ranges from a quick literature scan to an in-silico experiment. That is closer to what Lykeion does than the Co-Scientist agent compared here, so it is worth watching if you already work with Google’s tools.'],
      ['Which to choose', 'Choose Co-Scientist if your team has its own lab, can get access and wants a broad, hard-argued set of hypotheses to test. Choose Lykeion if you want an open-source lab where several people and agents share studies and the evidence stays attached. You can also use both: take a hypothesis from Co-Scientist and open it as a Lykeion study. Lykeion needs a macOS or Linux machine with a supported agent CLI signed in.'],
    ],
    faq: [
      ['Is there an open-source alternative to Google Co-Scientist?', 'Lykeion is open-source software under the GNU AGPL v3, and its agents form and test hypotheses inside a study. It is not a one-for-one replacement: it has no tournament that ranks thousands of ideas against each other.'],
      ['How do I get access to Google Co-Scientist?', 'Access is restricted. Organizations ask their Google account team about the preview in Gemini Enterprise. Individual researchers can register interest in Hypothesis Generation, the Google Labs tool built with Co-Scientist, at labs.google/science.'],
      ['Does Google Co-Scientist run experiments?', 'The Co-Scientist agent returns hypotheses and a research proposal, and the lab results Google reports came from experiments run with its collaborators. Google Labs’ Co-Scientist Workbench, in early access, mentions in-silico experiments. Lykeion’s agents run computational experiments and record each run; neither replaces a wet lab.'],
      ['Can I use Co-Scientist and Lykeion together?', 'Yes, by hand: there is no integration between them. Attach a Co-Scientist proposal to a new Lykeion study, and agents can ground it in recorded sources, test its predictions on data and validate the result.'],
    ],
    sources: [
      { label: 'Google Cloud: Co-Scientist agent', url: 'https://docs.cloud.google.com/gemini/enterprise/docs/co-scientist', checked: coScientistDate, supports: 'The preview in Gemini Enterprise and its pre-GA terms, restricted access through a Google account team, the supervisor and six specialist agents, and the use of Gemini.' },
      { label: 'Google DeepMind: Co-Scientist', url: 'https://deepmind.google/blog/co-scientist-a-multi-agent-ai-partner-to-accelerate-research/', checked: coScientistDate, supports: 'The tournament of ideas, web search, ChEMBL, UniProt and AlphaFold, the liver fibrosis result, the misuse evaluations and safety classifiers, and the Hypothesis Generation tool (May 19, 2026).' },
      { label: 'Google Research: AI co-scientist', url: 'https://research.google/blog/accelerating-scientific-breakthroughs-with-an-ai-co-scientist/', checked: coScientistDate, supports: 'The first announcement (February 19, 2025), seed ideas and feedback from scientists, and the leukaemia, liver fibrosis and gene-transfer studies.' },
      { label: 'Google Labs: science experiments', url: 'https://labs.google/science/', checked: coScientistDate, supports: 'Hypothesis Generation, and the early access program for Co-Scientist Workbench with shared projects, provenance features and in-silico experiments.' },
      ...lykeionSources,
    ],
    published: coScientistDate, modified: coScientistDate,
  },
  openscience: {
    name: 'OpenScience', maker: 'Synthetic Sciences', icon: 'https://www.openscience.sh/favicon.svg',
    source: 'https://github.com/synthetic-sciences/OpenScience', sourceLabel: 'OpenScience (synthetic-sciences/OpenScience): repository and README',
    title: 'OpenScience vs. Lykeion: two open-source research workspaces',
    intro: 'OpenScience (openscience.sh) is an Apache 2.0 AI research workbench that runs on your machine. Lykeion is an AGPL-3.0, self-hostable lab where agents share studies.',
    seoTitle: 'OpenScience vs Lykeion: open-source AI research agents',
    seoDescription: 'Both are open source. Pick OpenScience for an agent bench on your own machine, or Lykeion for a shared, self-hosted lab where agents carry gated studies.',
    lede: 'Both are open source. OpenScience, made by Synthetic Sciences at openscience.sh, is released under the Apache License 2.0; Lykeion is released under the GNU AGPL v3 (AGPL-3.0). OpenScience is an agent workbench that runs on your machine against a project folder, with a wide choice of models. Lykeion is a shared, self-hostable workspace where a lab coordinates several agents through studies with review gates.',
    overviewTitle: 'Which OpenScience this page means.', tableTitle: 'Workspaces side by side.',
    summary: 'This page compares the OpenScience workbench from Synthetic Sciences, published at openscience.sh with its source at github.com/synthetic-sciences/OpenScience. Other projects use similar names; they are not covered here. OpenScience describes itself as a research agent with a workbench around it: it plans, gathers evidence, runs code and experiments, and hands back results you can check. Lykeion brings agents and researchers together in a workspace where studies move through research stages.',
    rows: [
      ['Licence', 'Apache License 2.0', 'GNU AGPL v3 (AGPL-3.0-only)'],
      ['Hosting', 'Desktop app (macOS, Windows, Linux), browser workspace or terminal command, on your machine against your files', 'Hosted app at app.lykeion.tech or self-hosted with Docker Compose; desktop app for macOS and Linux'],
      ['Model access', 'Your own API keys, a supported provider sign-in, a local model (Ollama, LM Studio), or Ace, a pay-as-you-go option', 'The agent CLIs you have signed in to, such as Claude Code and Codex'],
      ['Collaboration', 'A lead agent delegates to parallel workers; its README describes no shared team workspace', 'A shared workspace with members and roles, a study board, agent Teams and lab memory'],
      ['Review and gates', 'Permission prompts for risky actions; every step is visible in the trace', 'Stage gates: server checks, then Jev’s review, or the owner’s approval'],
      ['Compute', 'Local kernels; Modal, SSH hosts, or Slurm and PBS clusters, approved before they run', 'Agent CLIs on connected macOS or Linux machines, in the operating system’s sandbox'],
    ],
    sections: [
      ['Two ways to organize research', 'OpenScience is project-centred: a conversation works in the project’s connected folder, with shell, Python and R kernels, notebooks and remote compute when a laptop is not enough. Hundreds of bundled skills and connectors to databases such as ChEMBL, UniProt, PubMed and arXiv come with it.', 'Lykeion centres a workspace on studies. The board makes stage progression visible, Teams of agents work on the stages, and Aristotle keeps the lab’s knowledge searchable.'],
      ['Models and machines', 'OpenScience connects directly to model providers, local models or its pay-as-you-go Ace option, so you choose the model in the workbench.', 'Lykeion does not ship a model or connect to providers itself. It drives supported agent CLIs on a connected machine, so the choice is between runtimes such as Claude Code and Codex.'],
      ['Choosing a research workspace', 'Choose OpenScience for an open-source workbench on your own machine with broad model choice, bundled scientific skills and flexible compute. Choose Lykeion if your lab wants a shared, self-hostable workspace where studies, stage Teams and review gates are the organizing layer.'],
    ],
    faq: [
      ['Which OpenScience is compared here?', 'The OpenScience workbench by Synthetic Sciences, at openscience.sh, with its source at github.com/synthetic-sciences/OpenScience. Other projects with similar names are not covered.'],
      ['Are OpenScience and Lykeion both open source?', 'Yes. OpenScience is released under the Apache License 2.0 and Lykeion under the GNU AGPL v3. The AGPL also requires anyone who runs a modified Lykeion as a network service to offer its users the source.'],
      ['Which suits a whole lab?', 'Lykeion is built for a shared workspace where members, agents and studies live together. OpenScience’s README describes one agent and its workers on a project folder on your machine.'],
      ['Can I use my own models with both?', 'OpenScience takes your own API keys, a supported provider sign-in or a local model. Lykeion uses the agent CLI you have signed in to, so the model is whatever that CLI runs.'],
    ],
    sources: [
      { label: 'OpenScience README (synthetic-sciences/OpenScience)', url: 'https://github.com/synthetic-sciences/OpenScience#readme', checked, supports: 'What OpenScience is; the desktop app for macOS, Windows and Linux, browser workspace and terminal; model access options and Ace; compute options; permissions; bundled skills and database connectors; delegation to workers.' },
      { label: 'OpenScience LICENSE', url: 'https://github.com/synthetic-sciences/OpenScience/blob/main/LICENSE', checked, supports: 'Apache License 2.0.' },
      { label: 'openscience.sh', url: 'https://www.openscience.sh/', checked, supports: 'The maker, Synthetic Sciences, and the link from the site to the synthetic-sciences/OpenScience repository.' },
      ...lykeionSources,
    ],
    published, modified,
  },
  'k-dense-byok': {
    name: 'K-Dense BYOK', maker: 'K-Dense', icon: 'https://www.k-dense.ai/icon.png?icon.faa65dbb.png',
    source: 'https://github.com/K-Dense-AI/k-dense-byok', sourceLabel: 'K-Dense BYOK: repository and README',
    title: 'K-Dense BYOK vs. Lykeion: a local co-scientist and a shared lab',
    intro: 'K-Dense BYOK is an MIT-licensed AI co-scientist that runs on your own computer. Lykeion is an AGPL-3.0, self-hostable lab where agents and people share studies.',
    seoTitle: 'K-Dense BYOK vs Lykeion: local co-scientist or shared lab',
    seoDescription: 'K-Dense BYOK is a private AI co-scientist for one researcher. Lykeion is an open-source, self-hostable lab where your team steers agents through studies.',
    lede: 'Both are open source. K-Dense BYOK, from K-Dense, is an MIT-licensed desktop research assistant called Kady that runs on your own computer with the model you choose, and keeps a provenance record the agent cannot write to. Lykeion, under the AGPL-3.0, is a shared, self-hostable workspace that runs the agent CLIs you already use and moves studies through review gates. Choose BYOK for a private, single-researcher bench; choose Lykeion for a lab that shares studies.',
    overviewTitle: 'A local co-scientist and a connected lab.', tableTitle: 'Comparing hosting, teamwork and review.',
    summary: 'K-Dense BYOK runs its Kady research assistant locally and supports provider keys, AI subscriptions and local models. Projects, conversations and results live in ordinary folders on your machine. Lykeion connects agent CLIs on machines to a shared workspace and organizes research as studies.',
    rows: [
      ['Licence', 'MIT', 'GNU AGPL v3 (AGPL-3.0-only)'],
      ['Hosting', 'Runs on your computer (macOS, Linux or Windows 10/11) and opens in your browser at localhost; K-Dense does not host your projects', 'Hosted app at app.lykeion.tech or self-hosted with Docker Compose'],
      ['Model access', 'OpenRouter, provider keys, supported AI subscriptions, or local models through Ollama or an OpenAI-compatible server', 'The agent CLIs you have signed in to, such as Claude Code and Codex'],
      ['Collaboration', 'One person’s projects on one computer', 'A shared workspace with members and roles, a study board and agent Teams'],
      ['Review and provenance', 'A lab notebook the agents write, plus a separate provenance log recorded from tool activity that the agent has no tool to write; frozen analysis plans', 'Recorded runs, notebook records and files; stage gates with server checks and Jev’s review or the owner’s approval'],
      ['Compute', 'Your computer; Modal cloud compute for robustness runs, approved with an estimated cost', 'Agent CLIs on connected macOS or Linux machines, in the operating system’s sandbox'],
      ['Maturity', 'Beta (per its README); v0.15.0, released October 1, 2026', 'Pre-1.0: v0.2.5, released December 8, 2026'],
    ],
    sections: [
      ['Reproducibility: how each records what ran', 'K-Dense BYOK keeps two records. The Living Lab Notebook holds hypotheses, methods, observations and decisions that Kady and its specialists write; corrections are added as new entries. Separately, Kady records what actually ran by watching its own tool activity, and it has no tool for writing to that provenance record, so you can trace a figure back to the inputs, model and environment that produced it. Analysis plans can be frozen before results, with revisions chained by a cryptographic digest.', 'Lykeion records each agent run, its notebook (code, printed output and standard error) and the files it produced, all attached to the study. In Validation, Lykeion restores the inputs a cited script saved and replays it to check whether it regenerates the recorded measurements. Lykeion does not claim an agent-unwritable log like BYOK’s; its check is the replay and the review gate.'],
      ['K-Dense BYOK is not K-Dense Web', 'K-Dense makes several products. K-Dense BYOK is the free, open-source app you run yourself. K-Dense Web is K-Dense’s hosted research agent, which its README recommends for managed infrastructure and team collaboration. This page compares BYOK only.'],
      ['Choosing how your agents work', 'Choose K-Dense BYOK for a private bench on your own computer, broad model choice and a provenance record the agent can’t edit. Choose Lykeion for a shared lab: several people and agents on the same studies, with review gates deciding when work moves on. Both leave you responsible for the model and compute services you connect.'],
    ],
    faq: [
      ['Is K-Dense BYOK open source?', 'Yes. Its repository is released under the MIT License. Lykeion is released under the GNU AGPL v3.'],
      ['What is the difference between K-Dense BYOK and K-Dense Web?', 'K-Dense BYOK is the open-source app that runs on your computer with your own model access. K-Dense Web is K-Dense’s hosted research agent, which K-Dense points to for managed infrastructure and team collaboration.'],
      ['Which keeps a stronger record of what ran?', 'K-Dense BYOK keeps a provenance log recorded from tool activity that the agent cannot write to, plus a hash-chained record of frozen analysis plans. Lykeion records runs, notebooks and files, and Validation replays a cited script to check that it regenerates the recorded measurements.'],
      ['Can a whole lab share either one?', 'Lykeion is built as a shared workspace with members and roles. K-Dense BYOK keeps projects in folders on one computer; K-Dense points teams to K-Dense Web.'],
    ],
    sources: [
      { label: 'K-Dense BYOK README', url: 'https://github.com/K-Dense-AI/k-dense-byok#readme', checked, supports: 'Kady; local workspace folders; model access options; supported operating systems; the lab notebook, the provenance record the agent has no tool to write, frozen analysis plans and Modal robustness runs; beta status; the pointer to K-Dense Web for managed infrastructure and team collaboration.' },
      { label: 'K-Dense BYOK LICENSE', url: 'https://github.com/K-Dense-AI/k-dense-byok/blob/main/LICENSE', checked, supports: 'MIT License.' },
      { label: 'K-Dense BYOK releases', url: 'https://github.com/K-Dense-AI/k-dense-byok/releases', checked, supports: 'v0.15.0, released October 1, 2026.' },
      { label: 'K-Dense', url: 'https://www.k-dense.ai/', checked, supports: 'K-Dense Web as K-Dense’s hosted research agent, separate from K-Dense BYOK.' },
      ...lykeionSources,
      { label: 'Lykeion docs: Evidence and results', url: 'https://app.lykeion.tech/docs/evidence-and-results/', checked, supports: 'Lykeion’s run, notebook and file records, and Validation replay.' },
    ],
    published, modified,
  },
  elicit: {
    name: 'Elicit', maker: 'Elicit', icon: 'https://elicit.com/favicon.ico',
    source: 'https://elicit.com/pricing', sourceLabel: 'Elicit: pricing and plans',
    title: 'Elicit and Lykeion: literature review and agent-led studies',
    intro: 'Elicit is a hosted tool for paper search and systematic reviews. Lykeion is an open-source (AGPL-3.0), self-hostable workspace where agents carry a whole study.',
    seoTitle: 'Elicit alternative for full studies (open source) | Lykeion',
    seoDescription: 'Open source, self-hostable and runs the full study, not just the review. See what Lykeion does after Elicit: ground, test and validate your question.',
    lede: 'Elicit and Lykeion do different jobs, so most labs would use them together rather than pick one. Elicit is a hosted research assistant for searching papers, writing reports and running systematic reviews with screening and data extraction. Lykeion is an open-source (AGPL-3.0), self-hostable workspace where agents carry a study from grounding through hypotheses and experiments to validation. Use Elicit for the review; use Lykeion for the study that follows.',
    overviewTitle: 'From published evidence to a study.', tableTitle: 'Evidence workflows side by side.',
    summary: 'Elicit offers paper search, research reports, a research agent and a dedicated systematic review workflow. Lykeion organizes agent work across a study board, with shared projects for experiments and writing.',
    rows: [
      ['Licence', 'Commercial hosted service', 'GNU AGPL v3 (AGPL-3.0-only)'],
      ['Hosting', 'Hosted web app at elicit.com; Enterprise adds custom deployments such as single-tenancy', 'Hosted app at app.lykeion.tech or self-hosted with Docker Compose'],
      ['Price', 'Industry, billed yearly: Basic free; Pro $49 per user/month ($588 a year); Scale $229 per user/month ($2,748 a year); Enterprise custom. Academic, billed yearly: Plus $11, Pro $39, Scale $89 per user/month', 'Open source: no licence fee to self-host; you pay for your agent CLI plans and your server. Hosted plans: $0 for one person, $39 a month ($390 a year) for up to 5 people, $79 a month ($790 a year) for up to 10, Enterprise custom'],
      ['Starting point', 'Paper search, research reports and systematic reviews', 'A study on a shared research board'],
      ['Literature review', 'A dedicated systematic review workflow that can screen 5,000 papers on Pro', 'Grounding work with recorded sources and citations, checked at the stage gate'],
      ['Beyond literature', 'A research agent and reports with data extraction', 'Agents work across study stages; shared Experiment and Cowrite projects'],
    ],
    sections: [
      ['Evidence synthesis is Elicit’s focus', 'Elicit searches across more than 138 million papers and offers research reports, a research agent and a dedicated systematic review workflow with screening and data extraction. When a structured synthesis of existing evidence is the task, it is built for exactly that.', 'Lykeion’s Grounding stage is the first part of a wider study: agents gather and cite sources, the server checks that they resolve, and the work then moves on to hypotheses, experiments and validation.'],
      ['Using them together', 'A lab can run its systematic review in Elicit, then start a Lykeion study from the question that review leaves open. Lykeion brings together studies, Teams, Aristotle’s lab memory and shared Coresearch projects: Experiment mode provides files, kernels and recorded runs, and Cowrite provides a shared LaTeX writing environment.'],
      ['Choosing where to start', 'For a systematic review with explicit screening and extraction, start with Elicit’s dedicated workflow. For a shared lab that coordinates agents across a study and connects that work with experiments and writing, use Lykeion. Lykeion is not a systematic review tool and does not replace one.'],
    ],
    faq: [
      ['Can Lykeion replace Elicit?', 'No. Elicit is built for paper search and systematic reviews with screening and extraction; Lykeion is built for running a whole study with agents. They complement each other.'],
      ['Can I use Elicit and Lykeion together?', 'Yes. A common split is a review in Elicit, then a Lykeion study that grounds, tests and validates the question the review leaves open.'],
      ['How much does Elicit cost?', 'On Elicit’s pricing page, checked December 9, 2026, industry plans billed yearly were Basic free, Pro $49 and Scale $229 per user per month, with Enterprise on request. Academic plans billed yearly were Plus $11, Pro $39 and Scale $89 per user per month. Check elicit.com/pricing for current prices.'],
      ['Is Lykeion open source?', 'Yes. Lykeion is open-source software under the GNU AGPL v3, and you can self-host it with Docker Compose.'],
    ],
    sources: [
      { label: 'Elicit: pricing', url: 'https://elicit.com/pricing', checked, supports: 'Plans and yearly-billed prices for the Industry and Academic views; the systematic review workflow that screens 5,000 papers on Pro; search across more than 138 million papers; research agent and reports; Enterprise custom deployments.' },
      ...lykeionSources,
    ],
    published, modified,
  },
  multica: {
    name: 'Multica', maker: 'Multica', icon: 'https://multica.ai/favicon.svg',
    source: 'https://github.com/multica-ai/multica', sourceLabel: 'Multica: repository and README',
    title: 'Multica vs. Lykeion: a coding-agent workspace and a research lab',
    intro: 'Multica is a team workspace for coding agents. Lykeion is an open-source (AGPL-3.0), self-hostable workspace where agents carry scientific studies.',
    seoTitle: 'Multica vs Lykeion: agent teamwork for science, not code',
    seoDescription: 'Like Multica’s shared agent board but doing research? Lykeion brings it to science: open source, self-hosted, with citation checks and review gates.',
    lede: 'Multica and Lykeion share an idea: a team board where the agent CLIs you already use pick up work on your own machines. Multica is built for engineering teams running coding agents on issues, pull requests and scheduled checks. Lykeion, open source (AGPL-3.0) and self-hostable, applies the idea to science: agents carry studies through Grounding, Hypotheses, Experimentation and Validation, with citation checks and review gates. If you are shipping software, look at Multica; if you are running research, look at Lykeion.',
    overviewTitle: 'The same shape, a different job.', tableTitle: 'Workspaces side by side.',
    summary: 'Multica connects coding agents such as Claude Code, Codex and Antigravity to a shared board. Issues move through statuses, and moving an issue hands it to that step’s agent or teammate. Lykeion connects supported agent CLIs to a shared research workspace, where studies move through scientific stages and a stage advances only when its gate passes.',
    rows: [
      ['Built for', 'Engineering teams running coding agents', 'Research labs running scientific studies with agents'],
      ['Licence', 'Multica License: Apache 2.0 with additional conditions; source available. Free for use inside your organization; offering it to outsiders as a hosted service needs a commercial licence', 'GNU AGPL v3 (AGPL-3.0-only)'],
      ['Hosting', 'Multica Cloud, or self-hosted with Docker Compose or Helm', 'Hosted app at app.lykeion.tech, or self-hosted with Docker Compose'],
      ['Agents', '31 coding tools, detected by a daemon on your machines, or managed cloud sandboxes', '10 supported agent CLIs on connected macOS or Linux machines, in the operating system’s sandbox'],
      ['Unit of work', 'Issues that move through workflow statuses to a pull request', 'Studies that move through Grounding, Hypotheses, Experimentation and Validation'],
      ['Review', 'Work lands in review, and a person decides what ships', 'Stage gates: server checks such as source resolution, then Jev’s review or the owner’s approval'],
      ['Platforms', 'Web, desktop for macOS, Windows and Linux, and an iOS app built from source', 'Web app and desktop app for macOS and Linux'],
    ],
    sections: [
      ['What is the same', 'Both give a team one board for agents and people, run the agent CLIs you already have on machines you connect, and keep agent work visible to everyone in the workspace. Both can be self-hosted.'],
      ['What is different', 'Multica is about shipping software: issues, pull requests, Git hosts, scheduled Autopilots and review before code lands. Lykeion is about running research: studies with scientific stages, sources that the server checks, recorded runs and notebooks, Validation that replays a cited script, and stage gates that decide when work moves on.'],
      ['Multica for science?', 'Multica does not describe itself as a research tool; its site says it is built for engineering teams running coding agents. If you want a Multica-style shared board for scientific work, that is what Lykeion is designed to be.'],
    ],
    faq: [
      ['Is Lykeion “Multica for science”?', 'In spirit, yes: both are shared boards for agent CLIs on your own machines. Lykeion replaces issues and pull requests with studies, scientific stages, source checks and review gates.'],
      ['Is Multica open source?', 'Multica’s source is public under the Multica License, which is the Apache License 2.0 with additional conditions. Using it inside your organization is free; offering it to people outside it as a hosted service needs a commercial licence. Lykeion is under the GNU AGPL v3.'],
      ['Can I self-host both?', 'Yes. Multica self-hosts with Docker Compose or Helm, and Lykeion runs on one server with Docker Compose.'],
      ['Which agents do they support?', 'Multica lists 31 coding tools, including Claude Code, Codex and Antigravity. Lykeion supports 10 agent CLIs, including Claude Code, Codex, OpenCode, GitHub Copilot and Antigravity.'],
    ],
    sources: [
      { label: 'Multica', url: 'https://multica.ai/', checked, supports: 'Built for engineering teams running coding agents; 31 coding tools; runs on your machines or in cloud sandboxes; workflow handoffs; self-hosting or the hosted cloud.' },
      { label: 'Multica README', url: 'https://github.com/multica-ai/multica#readme', checked, supports: 'Self-hosting with Docker Compose or Helm; review gates; Autopilots; web, desktop (macOS, Windows, Linux) and the iOS app built from source.' },
      { label: 'Multica: licensing', url: 'https://multica.ai/licensing', checked, supports: 'The Multica License (Apache 2.0 with additional conditions) and when a commercial licence is needed.' },
      ...lykeionSources,
    ],
    published: modified, modified,
  },
  uncountable: {
    name: 'Uncountable', maker: 'Uncountable', icon: 'https://cdn.prod.website-files.com/5dd1e506c5a7edfbd95f37e2/6a030c8ed53f85cf4e161bcd_5de5368334c83b4405ae515b_webclip.png',
    source: 'https://www.uncountable.com/cloud-platform', sourceLabel: 'Uncountable: the platform',
    title: 'Uncountable vs. Lykeion: an open-source alternative for AI-led research',
    intro: 'Uncountable is a commercial R&D and quality platform for product development, with an AI agent called Bodie. Lykeion is an open-source (AGPL-3.0), self-hostable workspace where agents carry scientific studies.',
    seoTitle: 'Uncountable alternative: open-source AI co-scientist',
    seoDescription: 'Uncountable is a commercial R&D and QC platform. Lykeion is the open-source, self-hostable AI co-scientist where agents carry studies through review gates.',
    lede: 'Uncountable and Lykeion both put an AI agent on top of research records, but they start from different places. Uncountable is a commercial platform that keeps R&D, quality, product lifecycle, regulatory, manufacturing and portfolio work on one data model for product-development teams, with Bodie, an AI agent, across its suites. Lykeion is the open-source (AGPL-3.0), self-hostable alternative for agent-led research: a shared workspace where studies move through Grounding, Hypotheses, Experimentation and Validation, run by the agent CLIs you already use. Choose Uncountable to run formulation, test and product records in one governed system; choose Lykeion when your lab wants to run open-source software and steer agents through gated studies.',
    overviewTitle: 'A product-development system and a research lab.', tableTitle: 'How the tools compare.',
    summary: 'Uncountable describes itself as an AI platform for end-to-end product development. Its suites (Research & Development, Quality, Product Lifecycle, Regulatory Management, Manufacturing and Project Portfolio Management) share one data model, and Bodie, an agent in the sidebar of every page, searches past work, builds charts, drafts notebooks and creates records from it. Lykeion organizes research around a shared workspace and a study board, where agents work across stages and people steer the work. Lykeion does not ship a model: its daemon drives agent CLIs inside the operating system’s sandbox.',
    rows: [
      ['Licence', 'Commercial platform: you buy the platform and turn on the suites you need', 'Open-source software under the GNU AGPL v3 (AGPL-3.0-only)'],
      ['Hosting', 'Runs on AWS with deployments in the United States, the European Union and Japan. Multi-tenant by default; single-tenant, or inside your own virtual private cloud, where a customer requires it', 'Use the hosted app at app.lykeion.tech, or self-host the whole stack with Docker Compose'],
      ['Price', 'No price on the pages we checked', lykeionPrice],
      ['Built for', 'R&D, quality, regulatory and manufacturing teams developing products, from specialty chemicals and advanced materials to food, cosmetics and pharma', 'Research labs running scientific studies with agents'],
      ['Records', 'ELN, LIMS, formulation, design of experiments, inventory, quality, product lifecycle and regulatory records on one platform', 'Studies on a shared board, alongside shared Experiment and Cowrite projects with files, notebook kernels and recorded runs'],
      ['AI', 'Bodie, available with the Gen AI module: it searches past work, builds charts, drafts notebooks, sets up designed experiments and creates records, and shows the records it used. It sends your prompt and the data it needs to the AI provider your company chooses', lykeionAgents],
      ['Review', 'Gate reviews link to the experiments, formulations and QC results behind each project', 'Stage gates: server checks, then Jev’s review, or the owner’s approval'],
      ['Compliance', 'SOC 2 Type II and ISO 27001 certified; e-signatures and audit trails aligned to 21 CFR Part 11 and EU Annex 11', 'No certification is claimed in the README'],
      ['Platforms', 'Web, in all modern browsers, including mobile browsers on iOS and Android', 'Web app, plus a desktop app for macOS and Linux. Agents run on macOS or Linux machines; Windows can’t run agents yet'],
      ['Maturity', 'Over 200 enterprise teams, according to its site', 'Pre-1.0: v0.2.6, released December 10, 2026'],
    ],
    sections: [
      ['What Uncountable does better', 'Uncountable is a full system of record for product development. It combines an ELN, LIMS, formulation records, design-of-experiments and predictive tools and inventory with quality, product lifecycle, regulatory and manufacturing suites, so a formulation carries its test results and history from the lab to production. It checks ingredient amounts against market limits such as EU and US thresholds while you formulate, connects to lab instruments, ERP systems and data warehouses through a REST API, webhooks and bulk ingestion, and lets contract labs and suppliers submit data through a portal without a seat. It also holds SOC 2 Type II and ISO 27001 certifications and offers single-tenant and customer-VPC deployments. Lykeion’s README describes none of this: no LIMS, instrument connections, regulatory checks or compliance certification.'],
      ['Where Lykeion is different', 'Lykeion is open-source software you can run on your own server, so a lab can keep the workspace, studies and evidence on infrastructure it controls. Work is organized as studies on a board shared by the workspace: Grounding, Hypotheses, Experimentation and Validation give it a visible structure, and a stage advances only when its gate passes. Because it drives agent CLIs instead of one agent, a lab can use Claude Code, Codex or another supported CLI in the same workspace.'],
      ['Bodie and Lykeion’s agents', 'Bodie works inside Uncountable on your project’s records: you ask in plain language and it finds, charts, drafts and creates, while you keep the review and the decisions. Lykeion’s agents are the CLIs you already use, working on a study you open from a research question, with recorded sources and runs that the stage gates check.'],
      ['Which to choose', 'Choose Uncountable if you develop formulated products, need one governed system for R&D, quality and regulatory records, and want an AI agent working on that data. Choose Lykeion if you need an open-source, self-hostable lab where several people and agents share studies, review gates decide when work moves on, and you pick the agent CLI. Note that Lykeion needs a macOS or Linux machine with a supported agent CLI signed in.'],
    ],
    faq: [
      ['Is there an open-source alternative to Uncountable?', 'Yes. Lykeion is open-source software under the GNU AGPL v3 and its source is on GitHub. It is not a one-for-one replacement: it is not a LIMS or quality system, and it organizes work as shared, gated research studies.'],
      ['Is Lykeion an ELN or a LIMS?', 'No. Lykeion does not describe itself as an ELN or a LIMS. Its studies and shared Experiment projects keep files, notebooks and recorded runs, but it has no instrument connections, regulatory checks or compliance certification.'],
      ['Can I self-host Uncountable?', 'Uncountable runs on AWS and is multi-tenant by default. Its security page lists a single-tenant deployment, and a deployment inside your own virtual private cloud. Lykeion runs the whole stack on one server with Docker Compose.'],
      ['What is Bodie?', 'Bodie is Uncountable’s AI agent, in the sidebar of every page and available with the Gen AI module. It searches past experiments and files, builds charts, drafts notebooks, sets up designed experiments and creates records, and shows the records it used.'],
      ['How much does Uncountable cost?', 'Uncountable lists no prices on the pages we checked, and says you buy the platform and turn on the suites you need. Ask Uncountable for a quote.'],
    ],
    sources: [
      { label: 'Uncountable', url: 'https://www.uncountable.com/', checked: labSoftwareDate, supports: 'The AI platform for end-to-end product development; 200+ enterprise teams; the industries it serves; Bodie.' },
      { label: 'Uncountable: the platform', url: 'https://www.uncountable.com/cloud-platform', checked: labSoftwareDate, supports: 'The six suites on one data model; buying the platform and turning on suites; ELN, LIMS, formulation, DOE and predictive tools, inventory, QMS and PLM; market-limit checks; audit trails and e-signatures aligned to 21 CFR Part 11 and EU Annex 11; REST API, webhooks and bulk ingestion.' },
      { label: 'Uncountable: R&D suite', url: 'https://www.uncountable.com/r-d', checked: labSoftwareDate, supports: 'ELN, LIMS and DOE on one record; searching past experiments, including failed ones; instrument-agnostic ingestion; partner portal; REST API, webhooks, SSO and SCIM.' },
      { label: 'Uncountable: Bodie', url: 'https://www.uncountable.com/bodie', checked: labSoftwareDate, supports: 'What Bodie does, that it is available with the Gen AI module, that it shows the records it used, and which AI provider receives your prompt.' },
      { label: 'Uncountable: security', url: 'https://www.uncountable.com/uncountable-security', checked: labSoftwareDate, supports: 'SOC 2 Type II and ISO 27001; AWS regions in the United States, the European Union and Japan; multi-tenant by default with single-tenant and customer-VPC options; browser support.' },
      ...lykeionSourcesDec14,
    ],
    published: labSoftwareDate, modified: labSoftwareDate,
  },
  'sapio-sciences': {
    name: 'Sapio Sciences', maker: 'Sapio Sciences', icon: 'https://www.sapiosciences.com/wp-content/uploads/2023/09/sapio-sciences-logo-color.png',
    source: 'https://www.sapiosciences.com/products/elain-ai-coscientist/', sourceLabel: 'Sapio Sciences: Elain, the AI co-scientist',
    title: 'Sapio Sciences vs. Lykeion: an open-source alternative for AI-led research',
    intro: 'Sapio Sciences makes a commercial LIMS and ELN platform with Elain, an AI co-scientist. Lykeion is an open-source (AGPL-3.0), self-hostable workspace where agents carry scientific studies.',
    seoTitle: 'Sapio Sciences alternative: open-source AI co-scientist',
    seoDescription: 'Sapio is a commercial LIMS and ELN with the Elain AI co-scientist. Lykeion is open source, self-hostable and lets agents carry a study through gates.',
    lede: 'Sapio Sciences and Lykeion both offer an AI co-scientist, for different jobs. Sapio is a commercial lab informatics platform, a no-code LIMS and ELN with a scientific data cloud for life-science labs, and Elain is the AI co-scientist inside its ELN. Lykeion is the open-source (AGPL-3.0), self-hostable alternative for agent-led research: a shared workspace where studies move through Grounding, Hypotheses, Experimentation and Validation, run by the agent CLIs you already use. Choose Sapio for a configurable LIMS and ELN as the lab’s system of record; choose Lykeion when your lab wants open-source software and gated, agent-led studies.',
    overviewTitle: 'A lab informatics platform and a research lab.', tableTitle: 'How the tools compare.',
    summary: 'Sapio unites a LIMS, an ELN and a scientific data cloud, and describes Elain as an AI co-scientist that builds experiments from prompts, searches data, runs analyses and calls integrated scientific tools, keeping the results in one experimental record. Lykeion organizes research around a shared workspace and a study board, where agents work across stages and people steer the work. Lykeion does not ship a model: its daemon drives agent CLIs inside the operating system’s sandbox.',
    rows: [
      ['Licence', 'Commercial software; Sapio quotes a pricing proposal for your needs', 'Open-source software under the GNU AGPL v3 (AGPL-3.0-only)'],
      ['Hosting', 'Sapio’s Elain page names AWS for secure cloud hosting and Bedrock-managed models; the pages we checked list no other deployment options', 'Use the hosted app at app.lykeion.tech, or self-host the whole stack with Docker Compose'],
      ['Price', 'No list prices: Sapio asks you for a requirements-based proposal for ELN, LIMS or ELN + LIMS, plus add-ons and bundles', lykeionPrice],
      ['Built for', 'Life-science labs, from biopharma R&D to clinical diagnostics and manufacturing', 'Research labs running scientific studies with agents'],
      ['Records', 'A configurable, no-code LIMS and ELN with a scientific data cloud', 'Studies on a shared board, alongside shared Experiment and Cowrite projects with files, notebook kernels and recorded runs'],
      ['AI', 'Elain, built on LLMs, agentic AI and natural-language processing, inside Sapio ELN', lykeionAgents],
      ['Starting point', 'A prompt in the ELN: build an experiment from an SOP, find data, run an analysis', 'A research question, opened as a study on a shared board'],
      ['Science tools', 'Built in: CRISPR design, genome browsing, vector and plasmid design, compound design. Elain also calls partner tools such as NVIDIA DiffDock, Schrödinger and Reaxys', 'None built in: for domain tools it relies on the agent CLI and the software on the machine you connect'],
      ['Review', 'Full audit trails; GxP-compliant templated solutions', 'Stage gates: server checks, then Jev’s review, or the owner’s approval'],
      ['Platforms', 'Not stated on the pages we checked', 'Web app, plus a desktop app for macOS and Linux. Agents run on macOS or Linux machines; Windows can’t run agents yet'],
    ],
    sections: [
      ['What Sapio does better', 'Sapio is a lab’s system of record. Its LIMS and ELN track samples and automate workflows from experiment design or physician orders through to analysis and reporting, and its no-code and low-code tools let a lab configure them with workflow designers, rule engines and APIs. It offers GxP-compliant templated solutions for research, clinical diagnostics and manufacturing, and built-in scientific tools for CRISPR design, genome browsing, plasmid design and compound design. Elain also calls partner tools, from NVIDIA DiffDock to Schrödinger and Reaxys, and keeps the results in the experimental record. Lykeion’s README describes no LIMS, sample tracking or built-in scientific tools.'],
      ['Where Lykeion is different', 'Lykeion is open-source software you can run on your own server, so a lab can keep the workspace, studies and evidence on infrastructure it controls. Work is organized as studies on a board shared by the workspace: Grounding, Hypotheses, Experimentation and Validation give it a visible structure, and a stage advances only when its gate passes. Because it drives agent CLIs instead of one assistant, a lab can use Claude Code, Codex or another supported CLI in the same workspace.'],
      ['Elain and Lykeion’s agents', 'Elain works inside the ELN: a scientist prompts it, and it builds experiments, searches the LIMS and ELN data and analyzes results. Lykeion’s agents are the CLIs you already use, working on a study you open from a research question, with recorded sources and runs that the stage gates check.'],
      ['Which to choose', 'Choose Sapio if you need a configurable LIMS and ELN to run your lab’s samples, workflows and compliance, with an AI co-scientist built on that data. Choose Lykeion if you need an open-source, self-hostable lab where several people and agents share studies, review gates decide when work moves on, and you pick the agent CLI. Note that Lykeion needs a macOS or Linux machine with a supported agent CLI signed in.'],
    ],
    faq: [
      ['Is there an open-source alternative to Sapio Sciences?', 'Yes. Lykeion is open-source software under the GNU AGPL v3 and its source is on GitHub. It is not a one-for-one replacement: it is not a LIMS or ELN, and it organizes work as shared, gated research studies.'],
      ['What is Sapio’s Elain?', 'Elain is the AI co-scientist in Sapio ELN. Scientists prompt it to build experiments from SOPs, search data, run analyses and call integrated partner tools, and the results stay in one experimental record.'],
      ['Is Lykeion a LIMS or an ELN?', 'No. Lykeion does not describe itself as a LIMS or an ELN. Its studies and shared Experiment projects keep files, notebooks and recorded runs, but it has no sample tracking, instrument connections or compliance certification.'],
      ['How much does Sapio cost?', 'Sapio publishes no prices. Its pricing page asks you to request a proposal tailored to your needs, and lists the ELN, LIMS and ELN + LIMS applications with optional add-ons and bundles.'],
      ['Can I use Sapio and Lykeion together?', 'By hand, yes: neither product’s pages that we checked describe an integration. Open a Lykeion study from a question your Sapio data raises, and agents can ground it in recorded sources and test it.'],
    ],
    sources: [
      { label: 'Sapio Sciences', url: 'https://www.sapiosciences.com/', checked: labSoftwareDate, supports: 'The LIMS, ELN and scientific data cloud; Elain as the AI co-scientist; the life-science fields it serves; no-code and low-code configuration; GxP-compliant templated solutions; built-in tools for CRISPR design, genome browsing, vector and plasmid design and compound design.' },
      { label: 'Sapio Sciences: Elain', url: 'https://www.sapiosciences.com/products/elain-ai-coscientist/', checked: labSoftwareDate, supports: 'What Elain does, its partner ecosystem (AWS, NVIDIA, Schrödinger, Elsevier and others), AWS cloud hosting with Bedrock-managed models, and audit trails.' },
      { label: 'Sapio Sciences: ELN', url: 'https://www.sapiosciences.com/products/electronic-lab-notebook/', checked: labSoftwareDate, supports: 'Prompt examples for building experiments from SOPs, searching data, analysis, docking and retrosynthesis, and the results kept in the experimental record.' },
      { label: 'Sapio Sciences: pricing', url: 'https://www.sapiosciences.com/pricing/', checked: labSoftwareDate, supports: 'No list prices; pricing proposals; the ELN, LIMS and ELN + LIMS applications and bundles.' },
      ...lykeionSourcesDec14,
    ],
    published: labSoftwareDate, modified: labSoftwareDate,
  },
} satisfies Record<string, Comparison>;

export type ComparisonSlug = keyof typeof comparisons;

// The /compare/ index: what each tool is for, in the order a lab usually meets the question.
export const compareIndex = {
  title: 'Compare AI research tools: how to choose',
  intro: 'How the open-source (AGPL-3.0), self-hostable Lykeion compares with Claude Science, Google Co-Scientist, OpenScience, K-Dense BYOK, Elicit, Multica, Uncountable and Sapio Sciences, and which to choose.',
  seoTitle: 'Compare AI research agent tools: which one to choose',
  seoDescription: 'Lykeion, the open-source AI co-scientist, vs Claude Science, Google Co-Scientist, OpenScience, K-Dense BYOK, Elicit and Multica: which fits your lab.',
  published: modified,
  modified: labSoftwareDate,
  labSoftware: {
    title: 'Lab software alternatives.',
    text: 'Searching for an alternative to a lab or R&D software platform? Uncountable and Sapio Sciences are commercial platforms with their own AI agents; Lykeion is the open-source, self-hostable option for agent-led research studies.',
    slugs: ['uncountable', 'sapio-sciences'],
  },
  choose: [
    ['A systematic literature review with screening and extraction', 'Elicit', 'elicit'],
    ['An integrated life-science analysis bench in Claude, with scientific viewers and managed compute', 'Claude Science', 'claude-science'],
    ['A wide, ranked set of new hypotheses to test in your own lab', 'Google Co-Scientist', 'google-co-scientist'],
    ['An open-source agent workbench on your own machine, with a wide choice of models', 'OpenScience', 'openscience'],
    ['A private bench on your own computer with a provenance log the agent can’t edit', 'K-Dense BYOK', 'k-dense-byok'],
    ['A shared board for coding agents in a software team', 'Multica', 'multica'],
    ['One governed system for R&D, quality and regulatory records in formulation-led product development', 'Uncountable', 'uncountable'],
    ['A configurable LIMS and ELN for a life-science lab, with an AI co-scientist', 'Sapio Sciences', 'sapio-sciences'],
    ['A shared, self-hostable lab where agents carry studies through review gates', 'Lykeion', null],
  ] as const satisfies readonly (readonly [string, string, ComparisonSlug | null])[],
} as const;

/** One line per tool for the index table: who makes it, its licence and where it runs. */
export const toolFacts: Record<ComparisonSlug | 'lykeion', { licence: string; hosting: string }> = {
  lykeion: { licence: 'Open source (AGPL-3.0)', hosting: 'Hosted or self-hosted' },
  'claude-science': { licence: 'Part of Claude (commercial)', hosting: 'In Claude; beta on paid plans' },
  'google-co-scientist': { licence: 'Google service (preview)', hosting: 'Hosted by Google; access by request' },
  openscience: { licence: 'Open source (Apache 2.0)', hosting: 'Desktop, browser or terminal on your machine' },
  'k-dense-byok': { licence: 'Open source (MIT)', hosting: 'On your computer' },
  elicit: { licence: 'Commercial', hosting: 'Hosted web app' },
  multica: { licence: 'Source available (Multica License)', hosting: 'Cloud or self-hosted' },
  uncountable: { licence: 'Commercial', hosting: 'Cloud (AWS); single-tenant or your own VPC available' },
  'sapio-sciences': { licence: 'Commercial', hosting: 'Not stated on the pages we checked' },
};
