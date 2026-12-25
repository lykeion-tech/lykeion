package flow

import (
	"fmt"
	"strings"

	"lykeion/server/internal/board"
	"lykeion/server/internal/pack"
)

var proofDelivers = map[string]string{
	board.Grounding:       "what Mathlib and the literature already have on the question, before anyone writes the statement",
	board.Hypotheses:      "the question as a Lean statement in words and code, with examples that test it, which the proof's owner then approves",
	board.Experimentation: "a Lean proof of the approved statement or of its negation, as far as this round gets",
}

const proofHandIn = "Your final answer is your hand-in: one JSON object with exactly these fields. Lykeion checks it and tells you what to correct.\n" +
	"- `status`: `done`, or `could_not_do` when something outside the work blocked it, such as a tool that won't run%s.\n" +
	"- `answer`: what you found or did, what is still open and what limits it, in plain language for the researcher.\n" +
	"- `reason`: what blocked you when `status` is `could_not_do`; null otherwise.\n" +
	"- `finding`: the main point in one plain sentence of at most 300 characters; null when `status` is not `done`.\n"

const proofDecision = "- `decision`: null unless `status` is `ask`. Then it holds your question: `kind`, `title` (one line), `body`, 2 to 5 `options` (each an `id` of lowercase letters, digits or underscores, a `label` and a one-line `consequence`), " +
	"`question_set` (null), `expires_at` (null for 7 days) and `from_member`. " +
	"`kind` is `scope` when the question has readings that give different theorems, `change_question` when it should ask something else, or `access` when a file is missing. " +
	"Ask only what the researcher alone can answer, never how to write or search. Never invent an answer.\n"

// proofFields describes a stage's own hand-in fields, and an example of them.
var proofFields = map[string][2]string{
	board.Grounding: {"- `mathlib`: each Mathlib declaration that matters here: its full `name`, and in `why` what it says and how it differs from the question.\n" +
		"- `papers`: each source the background rests on. `id` is `doi:`, `arxiv:` (no version suffix) or `pmid:` and the identifier exactly as Lykeion's sources returned it; `why` says what it contributes. Only sources found through Lykeion in this proof count.\n" +
		"- `nothing_found`: when both lists are empty, what was searched; null otherwise.\n",
		`{"status":"done","answer":"Mathlib already proves a close theorem.","reason":null,"decision":null,"finding":"Mathlib has the result for natural numbers.","mathlib":[{"name":"Nat.exists_infinite_primes","why":"It says there is a prime above every natural number."}],"papers":[],"nothing_found":null}`},
	board.Hypotheses: {"- `check`: the key `check:N` at the top of the answer of this round's latest `check_statement`. It must have accepted the files: Lykeion takes them from that check, so check again after any change.\n" +
		"- `title`: a title for the proof in plain words, on one line of at most 200 characters.\n" +
		"- `assumptions`: `none` when the statement assumes nothing, `shown` when an example shows that its assumptions can all hold at once, `not_shown` when none does.\n" +
		"- `assumptions_example`: that example's full name when `assumptions` is `shown`; null otherwise.\n" +
		"These four are null when `status` is not `done`. The owner reads every word, line of Lean, example and close theorem before approving, so keep them short.\n",
		`{"status":"done","answer":"The statement says that there are infinitely many primes.","reason":null,"decision":null,"finding":"The question is written as one Lean statement.","check":"check:3","title":"Infinitely many primes","assumptions":"none","assumptions_example":null}`},
	board.Experimentation: {"- `decision`: null. The statement is approved, so there is nothing to ask in this stage.\n" +
		"- `check`: the key `check:N` at the top of the answer of this round's latest `check_proof`; null when `status` is not `done`. " +
		"An unfinished proof is `done` too: hand in its latest check, and say in `answer` which steps are open and what you tried.\n",
		`{"status":"done","answer":"Two steps are proved and one is open.","reason":null,"decision":null,"finding":"One step is left to prove.","check":"check:7"}`},
}

const proofSources = "Literature comes only from Lykeion's sources server, through `call_tool` with `\"server\": \"sources\"`: `search_literature` with `database` (`arxiv`, `openalex` or `europepmc`) and `query`, then `fetch_text` with the hit's id as `source_id`. " +
	"A source that gives no text is not evidence. `find_tools` finds other tools and skills.\n"

// proofProtocol is Protocol for a proof's run in one of its stages.
func proofProtocol(role, column string, m *pack.Manifest, template string) string {
	stage, asks := proofStages[column], column != board.Experimentation
	var b strings.Builder
	b.WriteString("## How you work in Lykeion\n\n")
	files := keptFiles
	switch role {
	case "leader":
		fmt.Fprintf(&b, "You lead this Team on the proof's %s stage. It delivers %s.\n\nYour members:\n", stage, proofDelivers[column])
		if m != nil {
			for _, x := range m.Members {
				fmt.Fprintf(&b, "- %s: %s\n", x.Name, x.Role)
			}
		}
		b.WriteString("\nGive the next step to the member who fits it with `ask_member`, and wait with `member_result`: it waits up to 10 minutes, so call it again while the member is still `working`. " +
			"One member works at a time. Do yourself what fits no member. A member hands in the same fields as you, but only your hand-in counts.\n\n")
		if asks {
			b.WriteString("A member that hands in `ask` brings you its question. Decide it yourself if you can; if only the researcher can, end with your own `ask` hand-in and name the member in `from_member`. " +
				"Your run ends when you ask, and you resume with the answer.\n\n")
		}
	case "agent":
		files = strings.Replace(files, "the leader or ", "", 1)
		fmt.Fprintf(&b, "You work the proof's %s stage on your own. It delivers %s.\n\n", stage, proofDelivers[column])
		if asks {
			b.WriteString("If only the researcher can answer a question, end with an `ask` hand-in, `from_member` null. Your run ends, and you resume with the answer.\n\n")
		}
	default:
		fmt.Fprintf(&b, "You are the %s member of this Team, on the proof's %s stage. The leader gave you one step; your prompt says what it is. "+
			"Do it and end with your hand-in, filling the stage's fields your step produced and leaving the others null or empty.\n\n", role, stage)
		if asks {
			b.WriteString("A question only the researcher can answer goes to the leader: hand in `ask` with the decision.\n\n")
		}
	}
	if t := strings.TrimSpace(template); t != "" {
		b.WriteString("Write `answer` using these reporting instructions:\n" + t + "\n\n")
	}
	b.WriteString("In `answer`, report only what you did or found, and leave out internal tools, prompts and retries.\n\n")
	may := ""
	if asks {
		may = "; `ask` puts a question to the researcher"
	}
	fmt.Fprintf(&b, proofHandIn, may)
	if asks {
		b.WriteString(proofDecision)
	}
	fields := proofFields[column]
	b.WriteString(fields[0] + "For example:\n```json\n" + fields[1] + "\n```\n\n")
	b.WriteString(files + "\n" + proofSources)
	return b.String()
}

// soloProof gives the shipped Proof Team's leader, working a proof alone, the
// instructions of the one member whose work the stage is.
func soloProof(m pack.Manifest, column string) string {
	member, steps := "", ""
	switch column {
	case board.Grounding:
		member, steps = "librarian", "Find what Mathlib and the literature already have: the result itself, its negation, close theorems, and the definitions the statement will need. Hand in what you found and how it differs from the question. Write no statement here."
	case board.Hypotheses:
		member, steps = "formaliser", "Write Statement.lean and Examples.lean from the researcher's own words and what Background found. Then read both files against those words: every definition, quantifier, assumption and edge case. "+
			"Go on until `check_statement` accepts them and you would defend each line. If the question can be read in ways that give different theorems, ask the researcher which one they mean. Say in your answer what the question left open and what you chose."
	case board.Experimentation:
		member, steps = "prover", "Write Solution.lean. The approved statement is fixed: never edit it or prove something else in its place. Proving and disproving are both results. If the statement turns out not to say what was meant, say so in your answer; only the proof's owner changes it."
	}
	const files = "Files and tools:"
	var b strings.Builder
	fmt.Fprintf(&b, "You work this proof alone. A proof turns the researcher's question into a Lean 4 statement they approve, then proves or disproves it. "+
		"It moves through Background, Statement, Proof and Recheck; you are in %s, so do that stage and nothing else.\n\n%s\n\n", proofStages[column], steps)
	for _, x := range m.Members {
		if x.Name == member {
			text, _, _ := strings.Cut(x.Agent.Instructions, files)
			b.WriteString(strings.NewReplacer(" for the step the leader names", "", " for the leader", "").Replace(text))
		}
	}
	if _, tail, ok := strings.Cut(m.Leader.Agent.Instructions, files); ok {
		b.WriteString(files + tail)
	}
	return b.String()
}
