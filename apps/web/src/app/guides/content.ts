// Guide pages. Mirrors compare/content.ts: same fields, same page template, same sourcing rule.
// Every statement about another product, paper or community must come from that source, listed in `sources`
// with the date it was checked. Lykeion's own claims come from its README and docs. Leave out anything that
// could not be confirmed there. Re-check every source before changing `modified`.
//
// Differences from Comparison, and nothing else:
//  - `name` + `kind` + `question` replace `name`/`maker`/`icon`: `name` is the dropdown label, `kind` is the small
//    line under it (where Compare shows "vs. Lykeion"), `icon` is a lucide-react icon name instead of a favicon URL.
//  - The "tool vs. Lykeion" art block is dropped from the page; everything else (kicker, H1, lede, overview,
//    optional table, sections, FAQ, sources) renders in the same order and with the same CSS as /compare/<slug>/.
//  - `table` is optional and has its own column headings (Compare's are always the tool and Lykeion).
//  - `related` is a short list of links (guides, compare pages, docs) shown above Sources. Section paragraphs are
//    plain strings, as in Compare, so links live here and not inside the text.

export type GuideSource = { label: string; url: string; checked: string; supports: string };

export type Guide = {
  /** Dropdown label (the bold line in the nav row). */
  name: string;
  /** The small line under the label in the nav row: Explainer or How-to. */
  kind: 'Explainer' | 'How-to';
  /** lucide-react icon name for the nav row, in the 20px mark where Compare shows the tool favicon. */
  icon: 'BookOpen' | 'FlaskConical' | 'Quote' | 'ListChecks' | 'ShieldCheck' | 'Server';
  /** The reader's question, in their words. Shown in the index table and used in the FAQ schema. */
  question: string;
  /** The on-page H1 and the Article headline. */
  title: string;
  /** Summary for the index list, llms.txt, WebMCP and the Article description. */
  intro: string;
  /** The <title>, og:title and twitter:title. Kept to 60 characters so search results show it whole. */
  seoTitle: string;
  /** The meta, og: and twitter: description. Kept to 155 characters so search results show it whole. */
  seoDescription: string;
  /** The first paragraph: a direct answer to the question, readable without the rest of the page. */
  lede: string;
  overviewTitle: string;
  summary: string;
  /** Optional table. `head` is the three column headings. */
  table?: { title: string; head: readonly [string, string, string]; rows: (readonly [string, string, string])[] };
  sections: (readonly [string, ...string[]])[];
  faq: (readonly [string, string])[];
  /** Links shown above Sources: other guides, comparison pages and docs. [label, path or URL] */
  related: (readonly [string, string])[];
  sources: GuideSource[];
  published: string;
  modified: string;
};

export const checked = '2026-12-10';
const published = '2026-12-10';
const modified = '2026-12-10';

const lykeionReadme: GuideSource = { label: 'Lykeion README', url: 'https://github.com/lykeion-tech/lykeion#readme', checked, supports: 'What Lykeion is, the four study stages, the sources server (OpenAlex, Europe PMC, arXiv), gates and review, the supported agent CLIs, the OS sandbox, self-hosting with Docker Compose and the AGPL-3.0 licence.' };

export const guides = {
  'what-is-an-ai-co-scientist': {
    name: 'What is an AI co-scientist?', kind: 'Explainer', icon: 'FlaskConical',
    question: 'What is an AI co-scientist, and how is it different from a chatbot?',
    title: 'What is an AI co-scientist? A plain explanation',
    intro: 'An AI co-scientist is a system of AI agents that works with researchers on literature, hypotheses and experiments while people set the question and decide what to believe.',
    seoTitle: 'What is an AI co-scientist? How it works, and what it isn’t',
    seoDescription: 'An AI co-scientist is a team of AI agents that works with researchers on literature, hypotheses and experiments. What it does, and what it doesn’t.',
    lede: 'An AI co-scientist is a system of AI agents that works alongside human researchers. It reads the literature, proposes hypotheses, plans experiments and checks results, while the people set the question, choose the direction and decide what counts as true. The term became widely known when Google introduced its own AI co-scientist in February 2025.',
    overviewTitle: 'The short answer.',
    summary: 'Three things set it apart from a chatbot. It is built around the steps of the scientific method rather than around conversation. It is made of several agents with different jobs, such as generating an idea, criticizing it and ranking it. And it is meant to work with a researcher, who gives feedback and keeps responsibility for the result. If a system tries to run the whole research cycle without a person at each step, that is usually called an AI scientist, not a co-scientist.',
    table: {
      title: 'Chatbot, literature tool, AI scientist, AI co-scientist.',
      head: ['Kind of tool', 'What it does', 'Who decides'],
      rows: [
        ['General chatbot', 'Answers questions, summarizes and drafts text. Not built for one field or one method.', 'You, on every answer'],
        ['Literature tool, for example Asta', 'Finds papers and writes cited reports from them.', 'You, on what to do with the report'],
        ['AI scientist, for example Sakana’s AI Scientist', 'Aims to run the whole cycle: idea, code, experiments, write-up and a review of its own paper.', 'The system runs the cycle without a person at each step'],
        ['AI co-scientist, for example Google’s', 'Proposes and refines hypotheses and research plans, taking feedback from the scientist.', 'The scientist sets the goal and keeps the judgment'],
      ],
    },
    sections: [
      ['What Google’s AI co-scientist does.', 'Google describes it as a multi-agent system built on Gemini. You state a research goal in plain language, and it is designed to produce hypotheses, a research overview and experimental protocols. Its agents are named for their jobs: Generation, Reflection, Ranking, Evolution, Proximity and Meta-review. They generate, criticize, rank and refine ideas in a loop, and the scientist can add seed ideas or give feedback. Google says the tool is meant to help experts gather research and refine their work, and is not meant to automate the scientific process.'],
      ['Why the word “co” matters.', 'A 2026 paper that tries to define the term says an AI co-scientist is an AI scientist that collaborates with human researchers, who decide the research direction, define what counts as a meaningful answer and keep responsibility for integrity and for consequential decisions. The same paper lists where AI scientists tend to fall short: ideas that sound plausible but lack evidence, missed practical constraints, experimental weaknesses nobody foresaw, and claims that the evidence does not actually support. Those are the points where a person has to stay involved.'],
      ['What an AI co-scientist is not.', 'It is not a replacement for a lab, and it is not a source of facts. It produces proposals and drafts. A hypothesis it ranks highly is still a hypothesis until someone tests it, and a citation it gives is still a claim until someone opens the paper.'],
      ['Where Lykeion fits.', 'Lykeion describes itself as an open-source AI co-scientist for research labs: AI research agents carry out scientific work and people steer it. It is free software under the GNU AGPL v3, and you can use the hosted app or run the whole stack yourself with Docker Compose. Every question becomes a study that moves through four stages: Grounding, Hypotheses, Experimentation and Validation. A study moves on only when its gate passes, and every claim an agent keeps must cite a recorded source. Lykeion does not ship a model. It drives the agent CLIs you already use, such as Claude Code and Codex, on a computer you control. For how it differs from Google’s system, see the comparison page.'],
    ],
    faq: [
      ['Is an AI co-scientist the same as an AI scientist?', 'Not quite. An AI scientist is a system that tries to do research on its own, from idea to write-up. An AI co-scientist works with researchers, who set the direction and keep responsibility. The two overlap: a co-scientist can automate a lot of the routine steps.'],
      ['Does an AI co-scientist replace researchers?', 'Its makers say no. Google says its system is not meant to automate the scientific process, and Sakana, which builds an end-to-end AI scientist, says it does not expect the role of the human scientist to shrink. Both describe the scientist’s role as changing.'],
      ['Is there an open-source AI co-scientist?', 'Yes. Lykeion is one, under the GNU AGPL v3. Other open-source projects exist too; check each one’s licence and what it actually runs.'],
      ['What can I ask an AI co-scientist to do?', 'The tasks the research describes are literature review, hypothesis generation, experimental design, data analysis and checking findings. Start with a question you can judge the answer to, so you can tell whether the output is any good.'],
    ],
    related: [['Lykeion vs. Google Co-Scientist', '/compare/google-co-scientist/'], ['Can AI agents do scientific research? What the evidence says', '/guides/can-ai-agents-do-scientific-research/'], ['How to run a research study with AI agents', '/guides/run-a-research-study-with-ai-agents/']],
    sources: [
      { label: 'Google Research: Accelerating scientific breakthroughs with an AI co-scientist', url: 'https://research.google/blog/accelerating-scientific-breakthroughs-with-an-ai-co-scientist/', checked, supports: 'Google’s description: a multi-agent system on Gemini 2.0, the six named agents, the research goal in natural language, and hypotheses, research overviews and protocols as the outputs.' },
      { label: 'Google: Google Research launches new scientific research tool, AI co-scientist', url: 'https://blog.google/feed/google-research-ai-co-scientist/', checked, supports: 'That it is a collaborative tool and is not meant to automate the scientific process.' },
      { label: 'SSRN: AI Co-Scientists', url: 'https://doi.org/10.2139/ssrn.7776618', checked, supports: 'The definition of an AI scientist and an AI co-scientist, and the listed weaknesses of AI scientists.' },
      { label: 'Communications of the ACM: Virtual Collaboration', url: 'https://dl.acm.org/doi/full/10.1145/3772377', checked, supports: 'That an AI co-scientist performs tasks such as hypothesis generation, experimental design, verification and literature review, and differs from a general-purpose assistant.' },
      { label: 'Sakana AI: The AI Scientist', url: 'https://sakana.ai/ai-scientist/', checked, supports: 'That it automates the research lifecycle from idea to manuscript, and Sakana’s statement that the scientist’s role will change rather than shrink.' },
      { label: 'Ai2: Asta getting started guide', url: 'https://allenai.org/papers/asta-guide', checked, supports: 'That Asta finds papers and generates cited reports.' },
      lykeionReadme,
    ],
    published, modified,
  },
  'can-ai-agents-do-scientific-research': {
    name: 'Can AI agents do research?', kind: 'Explainer', icon: 'ShieldCheck',
    question: 'Can AI agents do scientific research, or replace scientists?',
    title: 'Can AI agents do scientific research? What the evidence says',
    intro: 'AI agents can do parts of research well, but results left to run without a person are much less reliable. What the studies show, and how to use agents safely.',
    seoTitle: 'Can AI agents do scientific research? What the evidence says',
    seoDescription: 'AI agents can search papers, write analysis code and reproduce results, but unsupervised runs fail more often. What studies show and how to use them well.',
    lede: 'AI agents can do parts of scientific research: they search the literature, write and run analysis code, reproduce published analyses and draft reports. The evidence so far says they are far less reliable when left alone, so work that holds up keeps a researcher on the decisions that matter. They do not replace the judgment of a scientist.',
    overviewTitle: 'The short answer.',
    summary: 'In a 2026 study in PNAS, 288 researchers in 103 teams tried to reproduce published social-science results. Teams working without AI and teams using ChatGPT as an assistant reproduced 94% and 91% of results. Teams where ChatGPT ran with minimal human oversight reproduced 37%, found fewer errors and needed more time. The authors say the autonomous result is probably a lower bound of what AI can do. The lesson is not that agents are useless. It is that the person checking the work is doing real work.',
    table: {
      title: 'Where agents help, and what to check.',
      head: ['Task', 'What people report', 'What to check'],
      rows: [
        ['Finding papers', 'Good at searching by concept rather than by keyword, according to a r/labrats user. The same thread describes references that turned out to be made up.', 'Every reference exists and says what the text claims.'],
        ['Writing and running analysis code', 'Fast and usually correct, with one caveat from a r/bioinformatics reply: valid code can still use the wrong statistical method or miss a batch effect.', 'The method, the sample sizes and the code itself.'],
        ['Reproducing a published analysis', 'A 2026 pipeline paper reproduced a particle-physics result to within 0.1 percentage points, with a researcher reviewing at checkpoints.', 'Pitfalls that need domain knowledge, such as a dataset that leaks the answer.'],
        ['Choosing which question matters', 'A r/ResearchML user says agents are as keen to chase a meaningless gap as a good one, and lost time following their suggestions.', 'You decide. Treat suggestions as hypotheses.'],
        ['Interpreting results', 'Agents can state a conclusion more confidently than the evidence allows.', 'Whether the evidence supports the claim.'],
      ],
    },
    sections: [
      ['What the evidence says.', 'The PNAS result is one study of one kind of task, reproducing published quantitative social science, with one general-purpose model. It is still useful because it compared three setups on the same work. Human-only teams found significantly more major coding errors than the AI-assisted teams. AI assistance did not make the teams worse at most things, but it also did not make them measurably better at checking.'],
      ['Where agents go wrong.', 'A 2026 paper on auditing LLM-driven experiments found that agents often make what it calls methodological hallucinations. They quietly use a smaller dataset or training budget than the method needs, replace a part that failed with a stand-in, or draw conclusions from a setting where the method’s advantage disappears. Code that runs and numbers that look plausible are not evidence that the experiment tested the claim. A survey of autonomous research systems makes the same point from the other side: a pipeline is only as trustworthy as its weakest verification step.'],
      ['How to use agents well.', 'Give an agent a bounded task you can check, such as searching for papers that match written criteria or implementing an analysis you have already chosen. Write down the question and what a good answer looks like before it starts. Keep a record of what it did. Put a person at the decisions that change the study: the question, the method, the interpretation. A 2026 review of agentic AI in bioinformatics describes a good approval gate as one that names the decision, the reviewer, the evidence shown and the conditions for approving or rejecting.'],
      ['Where Lykeion fits.', 'Lykeion is built around that division of labor. Agents carry out the work inside a study, and every claim an agent keeps must cite a recorded source. A study moves to the next stage only when its gate passes: the server checks what it can check mechanically, and Jev’s review or the owner’s approval covers what needs judgment. Lykeion’s own documentation is direct about the limit: a completed hand-in is not sufficient evidence that a stage passed, so you still read the record.'],
    ],
    faq: [
      ['Can AI replace scientists?', 'Not on the current evidence. The PNAS study found that teams where AI ran with minimal oversight did much worse than teams with people involved. Makers of AI research tools describe their systems as helping scientists, not replacing them.'],
      ['Do AI agents hallucinate in research?', 'Yes. Researchers on Reddit describe invented citations, and the 2026 audit paper describes agents silently shrinking an experiment. Hallucination is a fact of the tools, so the answer is to check, not to avoid them.'],
      ['Which tasks should I hand to an agent first?', 'Tasks where you can verify the result quickly: searching for papers against written criteria, writing code for an analysis you chose, or reproducing a result you already know.'],
      ['Is human review enough?', 'Not on its own. Reviewers can share the agent’s blind spots or approve something familiar but unsuitable, so a good review step also records what was checked.'],
    ],
    related: [['How to check and reproduce results from AI research agents', '/guides/check-and-reproduce-ai-agent-results/'], ['What is an AI co-scientist?', '/guides/what-is-an-ai-co-scientist/'], ['Scientific stages and review in Lykeion', '/docs/scientific-stages/']],
    sources: [
      { label: 'PNAS: AI-assisted teams outperform AI-led teams but not human-only teams', url: 'https://www.pnas.org/doi/10.1073/pnas.2524747123', checked, supports: '288 researchers in 103 teams; 94% and 91% reproduction for human-only and AI-assisted teams; 37% for AI-led teams; fewer errors found; the lower-bound caveat.' },
      { label: 'arXiv: A Scientific Human-Agent Reproduction Pipeline', url: 'https://arxiv.org/html/2604.18752v2', checked, supports: 'Reproduction to within 0.1 percentage points with researcher checkpoints; the label-leakage failure that automated tests missed.' },
      { label: 'Beyond Execution: Auditing Experimental Fidelity in LLM-Driven Scientific Research', url: 'https://shuibing9420.github.io/assets/pdf/yu-arxiv26.pdf', checked, supports: 'Methodological hallucinations: reduced datasets or budgets, stand-in components, conclusions from limited settings.' },
      { label: 'arXiv: Autonomous Research Agents: A Survey of AI Scientists and the Verification Gap', url: 'https://arxiv.org/abs/2608.05179', checked, supports: 'That a pipeline inherits the reliability of its weakest verification stage.' },
      { label: 'Trustworthy Agentic AI in Bioinformatics', url: 'https://doi.org/10.3390/biology15171537', checked, supports: 'What a human approval gate should identify, that review is not infallible, and that agents can interpret results more confidently than the evidence allows.' },
      { label: 'Reddit: How much AI do you use for your research right now? (r/labrats)', url: 'https://www.reddit.com/r/labrats/comments/1m9vn4q/how_much_ai_do_you_use_for_your_research_right_now/', checked, supports: 'Researchers’ accounts of hallucinated citations and of using AI for concept-based literature search.' },
      { label: 'Reddit: Anyone using AI or AI agents for research? (r/ResearchML)', url: 'https://www.reddit.com/r/ResearchML/comments/1wf3cje/anyone_using_ai_or_ai_agents_for_research_how/', checked, supports: 'A researcher’s report that agents lack “taste” in choosing directions.' },
      { label: 'Reddit: Anyone using Claude Code for bioinformatics work? (r/bioinformatics)', url: 'https://www.reddit.com/r/bioinformatics/comments/1rmz5lm/anyone_using_claude_code_for_bioinformatics_work/', checked, supports: 'The caution about valid code with an inappropriate statistical method.' },
      { label: 'Lykeion docs: Evidence and results', url: 'https://app.lykeion.tech/docs/evidence-and-results/', checked, supports: 'That a finished attempt or a confident response is not by itself a scientific conclusion.' },
      { label: 'Lykeion docs: Scientific stages', url: 'https://app.lykeion.tech/docs/scientific-stages/', checked, supports: 'That a completed hand-in is not sufficient evidence that a stage passed.' },
      lykeionReadme,
    ],
    published, modified,
  },
  'ai-literature-review-without-fake-citations': {
    name: 'AI literature review, checked', kind: 'How-to', icon: 'Quote',
    question: 'How do I use AI for a literature review without made-up references?',
    title: 'How to run an AI literature review without fake citations',
    intro: 'Use a tool that retrieves papers instead of recalling them, write your criteria first, and check every reference three ways: it exists, it matches, and it supports the claim.',
    seoTitle: 'AI literature review without fake citations: how to check',
    seoDescription: 'Use AI for a literature review and check every reference: use retrieval, set criteria first, then confirm each citation exists and supports its claim.',
    lede: 'To use AI for a literature review without made-up references, use a tool that retrieves real papers instead of recalling them from memory, write your question and inclusion criteria before it starts, and then check every reference three ways: it exists, it matches what was cited, and it supports the claim it is attached to. The first two checks can run as code. The third needs you.',
    overviewTitle: 'The short answer.',
    summary: 'Researchers have complained about invented references since chat models appeared. A 2023 r/labrats thread describes DOIs and PMIDs that led to other articles, and a 2025 thread has users who still catch fabricated or garbled references. Retrieval makes invented papers much rarer, but a real paper can still be cited for something it does not say. So the method has two parts: get the papers from a search, and verify each one.',
    table: {
      title: 'The three citation checks.',
      head: ['Check', 'How', 'Who does it'],
      rows: [
        ['It exists', 'Look up the DOI at doi.org. This covers Crossref and DataCite, which includes arXiv.', 'A script'],
        ['It matches', 'Compare the registered title, authors and year with what the agent cited.', 'A script'],
        ['It supports the claim', 'Open the paper at the quoted passage and read it in context.', 'You'],
      ],
    },
    sections: [
      ['1. Use a tool that searches, not one that remembers.', 'The Kempner Institute handbook says that asking a chat model for references from memory is how fabricated citations happen, and cites a study in which 55% of references from GPT-3.5 and 18% from GPT-4 were fabricated. It recommends tools that search a literature database and cite what they retrieved. A terminal agent can do this too, with web access or a connected literature database.'],
      ['2. Write the question and criteria first.', 'Before the agent starts, write down the question, the years, the kinds of study you will accept, and the sources it should search. Ask it for the title, authors, year, DOI and one sentence on the finding, with a quoted passage that supports it. Ask it to say which papers it could only read as an abstract, and to list the papers it excluded with the reason.'],
      ['3. Test the search before you trust it.', 'List five to ten papers you already know belong, and see whether the agent finds them. If it misses several, the search is incomplete, whatever it says. Then read a few of the papers it included and a few it excluded, and compare its decisions with your criteria.'],
      ['4. Check every citation, with code where you can.', 'A short script can look up each DOI and compare the registered title with the cited title, and mark any lookup it cannot make for checking by hand. Run this as code, not as a question to the model: a script gives the same answer every time. For references without a DOI, Crossref’s Simple Text Query can find one. Then do the third check yourself.'],
      ['5. Write only from the verified list.', 'Ask the agent to write the summary using only the papers in the checked list, to cite a paper for every finding, and to mark any statement that rests on a single study. Check each finding against its quote before it goes anywhere, and disclose AI use as your journal or funder requires.'],
      ['Where Lykeion fits.', 'In Lykeion, a study starts in Grounding: agents find and read the literature and record every source they use. They search through Lykeion’s sources server, which covers OpenAlex, Europe PMC and arXiv, and every claim an agent keeps must cite a recorded source. The server checks mechanically whether a cited source resolves, and the Grounding review looks at whether the sources bear on your question, including a recall search for papers that may have been missed. Lykeion is not a dedicated screening-and-extraction tool. For a formal systematic review, a purpose-built review tool may suit you better, and the Elicit comparison page explains the difference.'],
    ],
    faq: [
      ['Why does AI make up references?', 'A chat model predicts text that sounds like a reference. It is not looking the paper up, so it can produce a plausible title, authors and DOI for a paper that does not exist.'],
      ['How do I check if an AI reference is real?', 'Look up its DOI at doi.org and compare the registered title with the one cited. For references without a DOI, try Crossref’s Simple Text Query. Then open the paper to confirm it says what the text claims.'],
      ['Does retrieval fix the problem?', 'It makes invented papers much rarer, but not impossible to mislead: a real paper can be cited for a claim it does not make. That is why the last check is to read the passage.'],
      ['Should I tell a journal I used AI?', 'Disclose it as your journal or funder requires. Rules differ, so read the author guidelines.'],
    ],
    related: [['Elicit and Lykeion', '/compare/elicit/'], ['How to run a research study with AI agents', '/guides/run-a-research-study-with-ai-agents/']],
    sources: [
      { label: 'Kempner Institute Computing Handbook: Literature review and data exploration', url: 'https://handbook.eng.kempnerinstitute.harvard.edu/s5b_agentic_ai_workflows/literature_review_and_data_exploration.html', checked, supports: 'The 55% and 18% fabrication figures (as cited from Walters and Wilder, 2023), the criteria prompt, seed papers, the three citation checks, the DOI script and Crossref’s Simple Text Query.' },
      { label: 'Reddit: Pro tips for using Chat GPT to search for articles? (r/labrats, 2023)', url: 'https://www.reddit.com/r/labrats/comments/12m7xg0/pro_tips_for_using_chat_gpt_to_search_for_articles/', checked, supports: 'A researcher reporting invented articles with wrong DOIs and PMIDs.' },
      { label: 'Reddit: How much AI do you use for your research right now? (r/labrats, 2025)', url: 'https://www.reddit.com/r/labrats/comments/1m9vn4q/how_much_ai_do_you_use_for_your_research_right_now/', checked, supports: 'Researchers describing hallucinated and garbled references, and using AI for concept-based searches.' },
      { label: 'Lykeion docs: Jev', url: 'https://app.lykeion.tech/docs/jev/', checked, supports: 'What the server checks mechanically, and what the Grounding review examines, including the recall search.' },
      { label: 'Lykeion docs: Scientific stages', url: 'https://app.lykeion.tech/docs/scientific-stages/', checked, supports: 'That a dedicated review tool may suit a stand-alone literature review better.' },
      lykeionReadme,
    ],
    published, modified,
  },
  'run-a-research-study-with-ai-agents': {
    name: 'Run a study with AI agents', kind: 'How-to', icon: 'ListChecks',
    question: 'How do I run a research project with AI agents, step by step?',
    title: 'How to run a research study with AI agents, step by step',
    intro: 'A step-by-step way to run a study with AI agents: write the question, ground it in sources, make testable hypotheses, run the experiment, validate it, and decide.',
    seoTitle: 'How to run a research study with AI agents, step by step',
    seoDescription: 'Run a study with AI agents in six steps: write the question, ground it in sources, test hypotheses, record runs, validate, decide. Includes a first study.',
    lede: 'To run a research study with AI agents, work in four stages and stop at the end of each one to check the work: ground the question in recorded sources, turn it into hypotheses that could be proven wrong, run the experiment with every run recorded, and validate the result by replaying it. You write the question at the start and make the decision at the end.',
    overviewTitle: 'The short answer.',
    summary: 'The order matters more than the tool. Agents are good at the middle of each stage and weak at knowing whether the stage is done. So the method puts a check at each boundary, and keeps the record of sources, code and runs attached to the study, where you can open it later. The steps below work with any agent. The last section shows how they map onto a Lykeion study.',
    table: {
      title: 'The four stages, and what you check at each.',
      head: ['Stage', 'What the agents do', 'What you check'],
      rows: [
        ['Grounding', 'Find and read the literature, and record every source used.', 'The sources exist and bear on your question.'],
        ['Hypotheses', 'Propose testable hypotheses, each with what would prove it wrong.', 'Each prediction can fail, and cites evidence.'],
        ['Experimentation', 'Plan and run the analysis on attached or public data, with recorded runs.', 'The method fits the question, and the numbers come from recorded code.'],
        ['Validation', 'Check each hypothesis against its recorded runs and sources, and reproduce the work.', 'The replay matches, and the conclusion is no stronger than the result.'],
      ],
    },
    sections: [
      ['1. Write the question, its limits and the output you want.', 'Before any agent runs, write down exactly what you want to learn, what is out of scope and what the deliverable is, for example a cited evidence summary. A university course on generative AI in research puts it plainly: without a clear question, an AI will give you an analysis, just not necessarily the right one. “Is there a relationship between X and Y?” beats “analyze my data”.'],
      ['2. Ground it in sources.', 'Have the agent find and read the literature, and record every source it uses. Ask it to report any source it could not access. Check that the references are real and relevant before anything is built on them. Our guide on AI literature reviews covers how.'],
      ['3. Turn it into hypotheses that could be wrong.', 'Each hypothesis should say what would prove it wrong. For a directional claim, such as “the filter reduces mean error”, decide before the experiment which statistical test you will use, and make the script record the result. For a deterministic claim, name the outcome or the numeric range you expect.'],
      ['4. Run the experiment and record every run.', 'Have the agent plan the analysis, run it on your data, and keep the code, the inputs and the outputs. Save any number it reports as a file output of the script, so a figure in the report can be traced to the line of code that produced it.'],
      ['5. Validate by replaying.', 'Check each hypothesis against the recorded runs and sources, and rerun the script that produced the number. If the replay does not regenerate the recorded value, you have found a problem before anyone else did. If the test is missing, a result that replays can still be inconclusive.'],
      ['6. You decide.', 'Read the report and the record. Decide what stands, what goes back for another pass and what you drop. An agent finishing is not the same as a result being correct.'],
      ['Doing this in Lykeion.', 'A Lykeion study follows these stages, and a study moves to the next one only when its gate passes. To run your first, open a workspace, connect a machine that has a supported agent CLI installed and signed in (the desktop app connects its own computer as a machine, and Windows can’t run agents yet), then create a study with a modest literature question, for example “How does sleep affect memory consolidation?”, and assign it to the Grounding Team. Ask for a cited evidence summary and for any inaccessible sources to be reported. Follow Activity to see the first hand-in with its sources, or a concrete blocker. A saved research runbook, called Autoresearch, can repeat the same work on a schedule or from a webhook, such as a weekly literature watch.'],
    ],
    faq: [
      ['Do I need to code to run a study?', 'You can sign in to the hosted lab at app.lykeion.tech without a terminal. The agents run on a computer you connect, which needs a supported agent CLI installed and signed in.'],
      ['What if a stage fails its check?', 'In Lykeion, failed items go back for a limited redo. If the redo still fails, the study is blocked and may ask its owner for a decision.'],
      ['Does a study have to cover all four stages?', 'No. A study can cover a configured part of the sequence, so check its scope and assignee first.'],
      ['Can a study run on a schedule?', 'Yes. Autoresearch runs a saved runbook on a schedule or from a webhook. Test the same work by hand first.'],
    ],
    related: [['Your first study (Lykeion quickstart)', '/docs/quickstart/'], ['How Lykeion works', '/docs/how-lykeion-works/'], ['How to check and reproduce results from AI research agents', '/guides/check-and-reproduce-ai-agent-results/']],
    sources: [
      { label: 'Lykeion docs: Your first study', url: 'https://app.lykeion.tech/docs/quickstart/', checked, supports: 'The setup steps, the sleep and memory example, assigning to the Grounding Team and following Activity.' },
      { label: 'Lykeion docs: Scientific stages', url: 'https://app.lykeion.tech/docs/scientific-stages/', checked, supports: 'The stages, planning a statistical test or a named outcome before Experimentation, and that a study can cover part of the sequence.' },
      { label: 'Lykeion docs: Autoresearch', url: 'https://app.lykeion.tech/docs/autoresearch/', checked, supports: 'Saved runbooks that run on a schedule or from a webhook.' },
      { label: 'Generative AI in Research course: Building your data analysis workflow', url: 'https://shocklab.github.io/Generative-AI-in-research-course/week-7/Building%20Your%20Data%20Analysis%20Workflow.html', checked, supports: 'Defining the question first, and why a specific question constrains the analysis.' },
      lykeionReadme,
    ],
    published, modified,
  },
  'check-and-reproduce-ai-agent-results': {
    name: 'Check AI agent results', kind: 'How-to', icon: 'ShieldCheck',
    question: 'How do I check and reproduce results that an AI agent produced?',
    title: 'How to check and reproduce results from AI research agents',
    intro: 'Keep the record, rerun from the top, look for silent shortcuts, test with known answers, and put a person at the decisions. A practical way to check AI agent research.',
    seoTitle: 'How to check and reproduce AI research agent results',
    seoDescription: 'Five ways to check results from AI research agents: keep a record, rerun from scratch, spot silent shortcuts, test on known answers and add approval gates.',
    lede: 'To check results from an AI research agent, keep a record of every run, rerun the work from the top on the recorded data, look for silent shortcuts such as a smaller dataset than the method needs, test the agent on problems with known answers, and put a person at each decision that could change the conclusion. A result you cannot replay is a claim, not a finding.',
    overviewTitle: 'The short answer.',
    summary: 'Agents fail in ways that are easy to miss because their output looks professional. A 2026 audit of LLM-driven experiments found agents silently shrinking datasets and training budgets, swapping a failed component for a stand-in, and drawing conclusions where the method’s benefit had vanished. A 2026 reproduction pipeline paper found a mistake that automated tests missed: a public dataset that contains the answer. The fix is a habit, not a tool: make every number traceable and replayable.',
    table: {
      title: 'What to look for.',
      head: ['Check', 'What you are looking for', 'A failure it catches'],
      rows: [
        ['Replay from the top', 'The same numbers, from a clean run, on the recorded version of the data.', 'Notebook cells run out of order that show results the code no longer produces.'],
        ['Size and budget', 'The dataset, training budget and baselines match what the method needs.', 'A silently reduced dataset.'],
        ['Stand-ins', 'No component was replaced with a lookup or a shortcut after it failed.', 'A method that appears to work because its hard part was skipped.'],
        ['Known answers', 'The agent recovers a result you planted or already know.', 'A parameterization bug, or a leaked label.'],
        ['Rows removed', 'Each cleaning step reports how many rows it removed, and why.', 'Data quietly dropped.'],
      ],
    },
    sections: [
      ['1. Keep the record.', 'Ask the agent to log every run with its configuration and result. Pin the environment. Keep the code, the inputs and the outputs together, so that any figure can be traced to the script and the data behind it. This is the basis for everything else here. Ai2’s Asta, for example, writes and runs Python for its data analysis, so the analysis is code you can inspect instead of an answer.'],
      ['2. Rerun from the top.', 'The Kempner handbook’s checklist for trusting a finding includes that each number comes from code you can rerun from the top on a recorded version of the data. In a notebook, that means restarting the kernel and running all cells. Cells run out of order can show results the code no longer produces.'],
      ['3. Look for silent shortcuts.', 'Do not accept “it ran” as evidence. Check the size of the data the agent actually used, the compute budget, the baselines and whether every part of the method was really implemented. The audit paper’s examples are a reduced dataset, a stand-in for a failed component, and conclusions drawn from a setting that was too small to show the effect.'],
      ['4. Test with known answers.', 'Simulate data with known parameters, fit the model, and confirm that the agent recovers them. Or plant known problems in a copy of your data, such as a duplicated row, a value in the wrong unit and a block of missing values, and see whether the agent’s profile finds them. This shows what the agent can catch before you rely on it.'],
      ['5. Put a person at the decisions that matter.', 'A review of agentic AI in bioinformatics says a human approval gate should name the decision, the reviewer, the evidence shown, the conditions for approval and any later override, and that it matters most where an action changes the study population, the model or the interpretation. It also notes that human review is not infallible, so check whether your gates catch real problems.'],
      ['Where Lykeion fits.', 'Lykeion records each run with its steps, tool calls, errors and hand-in, next to the files it produced. In Validation, it restores the helper files and inputs saved by the run that produced a cited script, replays the script, and checks whether it regenerates the recorded measurements. For a numeric hypothesis, the experiment script saves the number as a JSON output, and the hand-in cites the script run and the exact JSON field; the server checks that binding. If the measure or the test is missing, Validation can mark a replayed result inconclusive. Replaying shows that the number can be regenerated, not that the method was the right one. That is what Review and the study’s owner are for.'],
    ],
    faq: [
      ['What does it mean to reproduce an AI agent’s result?', 'To rerun the same code on the same recorded data, in a clean environment, and get the same numbers. It is a lower bar than showing the method was right, but a result that fails it cannot be trusted.'],
      ['Can an AI agent check another agent’s work?', 'It can help, for example by auditing a research trace. Treat it as one check, not the last. A script that gives the same answer every time is better for anything that can be checked as code.'],
      ['Is a passing test suite enough?', 'No. In one reproduction study, a dataset flaw that invalidated the task went undetected by automated tests and needed domain knowledge to spot.'],
      ['How is this different from a local provenance log?', 'A provenance log records what ran. Replay checks that a cited script regenerates the recorded values. Lykeion’s K-Dense BYOK comparison page covers the difference.'],
    ],
    related: [['K-Dense BYOK vs. Lykeion', '/compare/k-dense-byok/'], ['Evidence and results in Lykeion', '/docs/evidence-and-results/'], ['Can AI agents do scientific research? What the evidence says', '/guides/can-ai-agents-do-scientific-research/']],
    sources: [
      { label: 'Beyond Execution: Auditing Experimental Fidelity in LLM-Driven Scientific Research', url: 'https://shuibing9420.github.io/assets/pdf/yu-arxiv26.pdf', checked, supports: 'Silent dataset or budget reductions, stand-in components and conclusions from limited settings.' },
      { label: 'arXiv: A Scientific Human-Agent Reproduction Pipeline', url: 'https://arxiv.org/html/2604.18752v2', checked, supports: 'The label-leakage failure that automated tests did not catch, and that cross-checking prompts caught subtle implementation differences.' },
      { label: 'Kempner Institute Computing Handbook: Literature review and data exploration', url: 'https://handbook.eng.kempnerinstitute.harvard.edu/s5b_agentic_ai_workflows/literature_review_and_data_exploration.html', checked, supports: 'The checklist for trusting a finding, rerunning from the top, planting known problems and counting rows removed.' },
      { label: 'AI in Ecology: Claude Code Dos and Don’ts', url: 'https://taaltree.github.io/AI-in-Ecology/tutorials/claude-code-best-practices.html', checked, supports: 'Simulating data with known parameters and recovering them.' },
      { label: 'Trustworthy Agentic AI in Bioinformatics', url: 'https://doi.org/10.3390/biology15171537', checked, supports: 'What a human approval gate should identify, and that review is not infallible.' },
      { label: 'Ai2: Asta getting started guide', url: 'https://allenai.org/papers/asta-guide', checked, supports: 'That Asta’s data analysis writes and runs Python.' },
      { label: 'Lykeion docs: Evidence and results', url: 'https://app.lykeion.tech/docs/evidence-and-results/', checked, supports: 'Run records, Files, Notebook and Review, and how Validation replays a cited script.' },
      { label: 'Lykeion docs: Scientific stages', url: 'https://app.lykeion.tech/docs/scientific-stages/', checked, supports: 'Bound measurements, the JSON field citation, and inconclusive results when the test is missing.' },
      lykeionReadme,
    ],
    published, modified,
  },
  'self-hosted-ai-research-agents': {
    name: 'Self-hosted AI research agents', kind: 'Explainer', icon: 'Server',
    question: 'Can I run AI research agents on my own servers, and what stays private?',
    title: 'Self-hosted AI research agents: what stays on your servers',
    intro: 'What self-hosting an AI research lab covers and what it does not: the workspace, the machine that runs the agents, and the model service the agents call.',
    seoTitle: 'Self-hosted AI research agents: what stays on your servers',
    seoDescription: 'Self-hosting AI research agents covers three layers: the workspace, where agents run, and the model. What stays on your servers and what leaves.',
    lede: 'Self-hosting AI research agents means running the software yourself, but it covers three separate things: the workspace that stores studies and records, the computer that runs the agents, and the model service the agents call. You can host the first two. The third depends on which agent you use, so ask where it sends your data before you load anything sensitive.',
    overviewTitle: 'The short answer.',
    summary: 'People who ask about self-hosted research assistants are usually asking about privacy: unpublished data, patient data, or material received in confidence. The Kempner Institute handbook at Harvard says a literature search sends your question to the provider, and data exploration sends whatever the agent reads. So the useful question is not whether the app is self-hosted. It is where each piece of your data goes.',
    table: {
      title: 'The three layers, and where Lykeion puts them.',
      head: ['Layer', 'What it holds', 'In Lykeion'],
      rows: [
        ['The workspace', 'Studies, records, files, members and settings.', 'Hosted at app.lykeion.tech, or self-hosted on one server with Docker Compose: PostgreSQL 17, Redis, the Go server and Caddy. Each workspace is separated by row-level security in the database.'],
        ['Where agents run', 'The agent CLI, the code it executes and the data it reads.', 'On a computer you control, inside the operating system’s sandbox (Seatbelt on macOS, bubblewrap on Linux). If there is no sandbox, nothing runs.'],
        ['The model', 'The AI that reads your prompts and data.', 'Not supplied. Lykeion drives the agent CLIs you have signed in to, so the CLI’s own provider terms apply.'],
      ],
    },
    sections: [
      ['What self-hosting does cover.', 'If you self-host Lykeion, the studies, files and records live on your server, and you set the domain, the database passwords and the key that seals connector credentials. The code is open under the GNU AGPL v3, so you can read it. If you run a modified version as a network service, the licence requires you to offer its users the corresponding source code.'],
      ['What it does not cover.', 'Lykeion does not ship a model. Its daemon starts the agent CLI you have installed, and that CLI works with whatever model service it is signed in to. Running Lykeion yourself does not change where that CLI sends what it reads, so check that provider’s data terms. Other parts also reach outside: agents search the literature through a sources server that queries OpenAlex, Europe PMC and arXiv. And Jev, the review step, is run by TypeSafe. Under your own key, the content under review goes to TypeSafe; under Lykeion’s key on a Lab or Enterprise plan, it goes to TypeSafe in the United States. Without a key, no work is sent to TypeSafe and the study’s owner approves the stages instead.'],
      ['How to decide what to load.', 'Match the data to the tool. Kempner’s handbook sorts data into levels and says a cloud agent may work only with public data unless your institution has an agreement with the provider. Material you received in confidence, such as manuscripts and grant applications, belongs to its authors, and NIH treats uploading it to online generative AI tools as a breach of its peer-review confidentiality rules. When the data is above what your tool allows, give the agent the schema and a small synthetic sample, have it write the code, and run the code yourself.'],
      ['What self-hosting still gives you.', 'Even with an outside model, self-hosting keeps the record of what your lab did, who approved it and what it was based on on a server you control, under a licence that lets you inspect and change it. Researchers ask about this: a r/LocalLLM thread is titled “Building an AI research assistant for my research lab”. Whether self-hosting is enough depends on your data and your rules.'],
    ],
    faq: [
      ['Is Lykeion open source?', 'Yes. It is free software under the GNU AGPL v3 (AGPL-3.0-only).'],
      ['How do I self-host Lykeion?', 'Create an env file with your domain and secrets, then run docker compose from the deploy folder. The README has the exact steps and the settings you need.'],
      ['Can Lykeion run with local models or without internet access?', 'The README doesn’t describe an offline or air-gapped setup. Literature search uses OpenAlex, Europe PMC and arXiv, so plan for internet access.'],
      ['Does my data leave my machine?', 'What the agent reads goes to the model service behind the agent CLI you chose. Study records stay on the Lykeion server you use. If Jev review is on, the content under review goes to TypeSafe.'],
    ],
    related: [['Connect a machine to Lykeion', '/docs/connect-machine/'], ['Lykeion on GitHub', 'https://github.com/lykeion-tech/lykeion']],
    sources: [
      { label: 'Kempner Institute Computing Handbook: Literature review and data exploration', url: 'https://handbook.eng.kempnerinstitute.harvard.edu/s5b_agentic_ai_workflows/literature_review_and_data_exploration.html', checked, supports: 'What a literature search and data exploration send to the provider, the data levels, the NIH peer-review confidentiality note and the synthetic-sample approach.' },
      { label: 'Reddit: Building an AI research assistant for my research lab (r/LocalLLM)', url: 'https://www.reddit.com/r/LocalLLM/comments/1u0gi0y/building_an_ai_research_assistant_for_my_research/', checked, supports: 'That researchers ask about building an assistant for their own lab. Listed as evidence of the question, not for any claim about a product.' },
      { label: 'Lykeion docs: Jev', url: 'https://app.lykeion.tech/docs/jev/', checked, supports: 'That Jev is run by TypeSafe, what is sent under each key, and what happens without a key.' },
      { label: 'Lykeion docs: Connect a machine', url: 'https://app.lykeion.tech/docs/connect-machine/', checked, supports: 'Connecting a computer and its agent CLI.' },
      lykeionReadme,
    ],
    published, modified,
  },
} satisfies Record<string, Guide>;

export type GuideSlug = keyof typeof guides;

// The /guides/ index: the questions people bring, in the order a lab usually meets them.
export const guidesIndex = {
  title: 'AI agents in science: guides for researchers',
  h1: 'Guides to AI agents in science.',
  intro: 'Plain answers to what researchers ask about AI agents in science: what an AI co-scientist is, what agents can and cannot do, and how to run studies, check citations and keep results reproducible.',
  seoTitle: 'AI agents in science: guides for researchers and labs',
  seoDescription: 'Plain guides to AI agents in science: what an AI co-scientist is, what agents can do, checking citations and results, and self-hosting.',
  lede: 'These guides answer the questions researchers ask about AI agents in science. Each one answers first and stays useful if you never use Lykeion. Where Lykeion, the open-source (AGPL-3.0), self-hostable AI co-scientist, fits, the guide says so and keeps its claims to what the repository documents.',
  published: modified,
  modified,
  chooseTitle: 'Start with your question.',
  choose: [
    ['I keep seeing “AI co-scientist” and want to know what it means', 'What is an AI co-scientist?', 'what-is-an-ai-co-scientist'],
    ['I want to know if AI agents can really do research, and where they fail', 'Can AI agents do research?', 'can-ai-agents-do-scientific-research'],
    ['I need a literature review and can’t afford made-up references', 'AI literature review, checked', 'ai-literature-review-without-fake-citations'],
    ['I want to run a whole study with agents, step by step', 'Run a study with AI agents', 'run-a-research-study-with-ai-agents'],
    ['I need to trust and reproduce what an agent produced', 'Check AI agent results', 'check-and-reproduce-ai-agent-results'],
    ['My data is sensitive and I want to know what leaves my servers', 'Self-hosted AI research agents', 'self-hosted-ai-research-agents'],
  ] as const satisfies readonly (readonly [string, string, GuideSlug])[],
} as const;
