# Repository Instructions

Lykeion is a research lab where agents carry out scientific work and people steer it. These instructions apply to coding agents working in this repository. Follow the user's current instructions when they differ from this file.

## Product and architecture

- A workspace contains studies. Studies can move through Grounding, Hypotheses, Experimentation and Validation; server checks and Jev review (under the owner's own TypeSafe key, or the server's where the plan includes Jev and an owner turned it on) or the owner's approval govern progression. A study can use stage Teams or a single agent. Preserve stage, gate, review and completion behavior when changing adjacent features.
- A study can name a work model (`card.work_model`): one OpenRouter model for its leader and members, or its single agent. Runs queued under it are marked `agent_run.own_machine`, and only the study owner's own OpenCode that lists the model may claim them; otherwise they wait. Auditors keep their own model and machine. Proofs take none.
- Saved study proposals are idle workspace records. Starting one creates a study through ordinary card creation. Run history groups executions by study, stage and round. Aristotle in Coresearch can propose a study, which starts only when the researcher starts it; the Aristotle window answers researchers' questions from the lab's context, including studies in progress. Mobile app code and its CI belong in the separate private repository. Public server tests own the wire fixtures.
- Evidence and provenance are part of the product: use the sources server and recorded sources, attachments and outputs where the existing workflow requires them. Do not invent citations or bypass evidence checks.
- `check_lean` lets an agent in Experimentation check a saved Lean 4 file on its machine. That quick check is never final: only Validation's recheck lets the interface say "Lean checked this file".
- A proof is its own kind of card, listed apart from studies. Its stages are Background, Statement, Proof and Recheck, stored in the study columns. Only its owner approves or changes the statement; a workspace owner or admin may only once that person has left. "Proved", "Disproved" and "Checked by Lean" need the daemon's accepted recheck of the approved text; a quick check says "Builds in Lean". A machine problem is never a rejection. Proofs don't use Jev.
- `proof` is a stage of Teams and agents, not one of the four study stages: those that have it work only on proofs, and no others do. Decide for every new query on `card` whether it includes proofs.
- The Go server owns workspace data and authorization. PostgreSQL row-level security isolates workspaces; Redis supports realtime and other services. The `lyk` CLI and local daemon run supported agent CLIs on users' machines.
- A colleague's run on a shared machine never uses the machine owner's sign-in or subscription, only an API key the owner saved there for Claude Code or Codex (`lyk daemon key`), or the one in their Hermes setup. The daemon holds that key: the run gets a made-up one that works only at the daemon's own address and while the run is open, and the server learns only that there is a key (`runtime.has_api_key`). Without one the run waits and says why. A key that is refused or spent never marks the machine signed out.
- Claude Code and Codex run inside the operating system sandbox. Preserve the no-sandbox, no-run boundary and the distinction between a user's machine and shared-machine access.
- Autoresearch, Aristotle, Decisions, Teams and Coresearch are connected parts of the lab. Check their callers and affected data when changing shared contracts.

## Repository map

| Location | Responsibility |
| --- | --- |
| `server/cmd/server/` | HTTP, WebSocket and MCP server |
| `server/cmd/lyk/` | CLI and daemon entry point |
| `server/internal/` | Server, daemon, scientific workflows, authorization and storage |
| `server/pkg/agent/` | Agent CLI adapters and execution isolation |
| `server/migrations/` | PostgreSQL migrations |
| `server/pkg/db/queries/` and `server/pkg/db/generated/` | sqlc queries and generated Go code |
| `apps/dashboard/` | Vue 3, Vite and TypeScript application |
| `apps/desktop/` | Electron shell, local daemon management and desktop integration |
| `apps/web/` | Next.js landing page and public documentation |
| `packages/cli-icons.ts`, `packages/providers.ts` | CLI icon paths and provider metadata, imported by relative path |
| `packages/model-catalog/` | Open-weight flags, context sizes and list prices the model picker shows, from models.dev. The same script writes the prices the server charges for OpenRouter models when a CLI reports no cost (`server/internal/pricing/openrouter.gen.json`). Refresh both with `npm run models:sync` before a release |
| `packages/plugins/` | The plugin catalog: app manifests, `catalog.json` and generated typed files. Edit `apps/*.json`, then run `npm run plugins:sync` |
| `tests/`, `scripts/`, `deploy/` | Cross-cutting tests, development tooling and deployment |

Use `README.md`, `server/README.md`, `apps/desktop/README.md` and the relevant package scripts for setup and current commands. Some historical documentation can lag the implementation; verify consequential claims against the owning code and tests.

## Boundaries and security

- Scope workspace reads, writes, events and cache keys to the correct workspace. Keep membership and authorization checks at the server boundary; UI restrictions alone do not grant or deny access.
- Preserve the workspace transaction and RLS model. The server's serving role must not own tables or bypass RLS; migrations use separate credentials. See `server/README.md` before changing database roles or migration handling.
- Jev runs under the study owner's own TypeSafe key, or under the server's key for a Lab or Enterprise workspace whose owner turned Jev on; both stay on the server and never reach agents or clients. A person's OpenRouter key is sealed on the server too, and is the one key a daemon may fetch: only its owner's, only for the OpenCode process of their own runs, whose requests to OpenRouter the daemon passes on to count what they cost, keeping neither the key nor their content; never for a guest's run, another CLI, the door's commands, a log or a page. A file that holds it is not saved to the workspace. Connector secrets are sealed on the server. Never pass a person's own `lyk_` token to an agent, print credentials, or commit secrets.
- Preserve sandboxing, machine ownership, shared-run isolation and evidence boundaries. Do not widen access or weaken isolation as a convenience for a UI change.
- Inspect data deletion, cancellation and revocation paths together. Avoid irreversible actions against the user's data or services without authorization.
- Respect licenses when using third-party assets or code; check `NOTICE` and the upstream license before adding or copying material.

## State, APIs and UI

- Server data is fetched and cached through the dashboard's API and TanStack Query layers in `apps/dashboard/src/api/`. Keep workspace IDs in workspace-scoped keys and update realtime invalidation when mutations or events change cached data.
- Keep client-owned drafts, preferences and navigation state in the existing state and storage modules. Preserve their scope across account and workspace switches, and do not persist secrets in browser storage.
- Preserve API compatibility for installed desktop clients. When a response or request changes, update affected types, consumers and tests; handle absent or unknown values where mixed versions can encounter them.
- Reuse existing Vue components, styles, icons, routes and desktop bridges. Keep Electron-specific behavior in the desktop layer and web-specific behavior in `apps/web/`.
- Preserve keyboard access, focus, accessible names, loading and error states, and layouts at narrow widths. Keep user-facing descriptions focused on information needed to make a decision.
- Update public documentation in `apps/web/src/app/docs/` when a user-visible change makes it inaccurate. `docs/` and `research/` are currently ignored local directories; don't force-add local material without the user's direction.

## Database changes

- Add migrations under `server/migrations/` using the next available number after checking the current tree. Consider upgrades, rollback and existing data before changing a schema or constraint.
- For changes to sqlc queries or schemas, run `GOMAXPROCS=2 go tool sqlc generate` from `server/` and include the relevant generated changes. Review the generated diff.
- Maintain workspace predicates, transactions and RLS policies. Test cross-workspace access and the relevant failure paths when changing data boundaries.

## Development and verification

Use the existing checkout and preserve unrelated changes. Start with the narrowest meaningful tests, then broaden where the change warrants it. Report actual results and any checks not run.

| Scope | Useful checks |
| --- | --- |
| Dashboard and desktop types | `npm run typecheck` |
| Frontend unit tests | `npm test` runs every `*.test.ts(x)`; use `npx vitest run <file>` while iterating and `npm run test:coverage` to measure |
| Frontend lint | `npm run lint` |
| Browser flows | `npm run test:e2e`; use the relevant Playwright config for focused work |
| Dashboard and desktop build | `npm run build` |
| Website | `npm --prefix apps/web run lint`, `npm --prefix apps/web run typecheck`, `npm run web:build`, then `npm run test:web-export` |
| Go server | From `server/`: `GOMAXPROCS=2 go vet ./...` and `GOMAXPROCS=2 go test -p 1 ./... -count=1` |

Go integration tests can start disposable PostgreSQL and Redis containers or use `LYK_TEST_PG` and `LYK_TEST_REDIS`. They create and drop test databases, modify the test app role and flush Redis: use isolated test services, never production or an unrelated existing container. See `server/README.md` and `server/internal/testutil/`.

Add tests with every change that adds TypeScript, Vue or Go code. Coverage sits about one point above its floors, so new code without tests can fail CI even when every existing test passes. CI fails when statement coverage drops below its floor: `coverage.thresholds` in `vitest.config.ts` for the frontend (Vue files have their own), `FLOOR` in `.github/workflows/ci.yml` for Go. Raise a floor when coverage grows; never lower one to pass. Test a dashboard screen as a person uses it with `tests/lab.ts`, which plays only the server.

Use test-created fake or missing agent CLI paths in ordinary tests. Run a real agent CLI, connect a real account, deploy, push, publish or send messages only when the user has authorized that action. Never stop or remove containers or services belonging to another task.

## Changes and delivery

- Before publishing any Lykeion release, design and review the centered release cards and their content for that version. Add one card per new feature to `apps/dashboard/src/features/workspace/release-highlights.ts` and check the experience on desktop and web.
- Keep changes scoped and use existing patterns before adding dependencies or abstractions. Read the connected code, tests and callers before changing behavior.
- Test behavior that can fail, including authorization and data isolation where relevant. Do not claim a test, deployment or live check passed without evidence.
- Keep comments concise and useful for non-obvious constraints; remove stale comments when changing behavior. Keep generated files and their source in sync.
- Respect the user's requested branch, commit and delivery workflow. Preserve unrelated work, and do not push or deploy without authorization.
- `main` is protected: changes reach it only through pull requests whose required checks pass (`frontend`, `website`, `go`, `go-macos` and `license/cla`, defined in `.github/workflows/ci.yml` and by CLA assistant). The `e2e` shards run on every pull request but are not required yet. Direct pushes and force-pushes to `main` are refused.
- Keep these instructions current when architecture, commands or boundaries change. `CLAUDE.md` imports this file so the shared rules have one source of truth.
