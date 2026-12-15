# AGENTS.md — SDT Project

<!-- sdt:begin:instructions -->

## Instructions

This project is managed with SDT: this block, and the write-once
`<!-- sdt:begin:project -->` block below for project conventions.
Project: sdt_44f24890 · Group: sdt_44f24890

### Toolbox — what goes through `sdt`

Pick by the operation; if the verb cannot, use the host tool and say so.

| Need | Verb | Instead of |
|---|---|---|
| corpus, by meaning | `sdt context search <q>` | `grep` |
| term meaning | `sdt context wiki glossary` | memory |
| inventory | `sdt context map` | guesswork |
| worklog | `sdt context worklog report` | manual report |
| book search | `sdt chunk search <artifact> <q>` | index |
| line read | `sdt read -p <ref> [--lines a:b] [--numbered] [--count]` | `cat`/`sed -n`/host reader |
| checksum | `sdtx sha256 <file> --hex` | `shasum` |
| listing | `sdt ls --stat` | `ls -la` |
| ingestion queue | `sdt context ingest list` | `ls` of context/ingestion |
| agent contracts | `sdtagent contracts list` | guesswork |
| paths by glob | `sdt find <glob>` | `find` |
| tree search, one file | `sdt grep <p> [--path <f>]` | `grep -r`/`grep -n` |
| JSON, API | `sdtx http` into `sdtx q get - <path>` | `curl`/`jq` |
| two files | `sdt diff <a> <b>` | `diff` |
| append, table row, fence | `sdt context edit --append/--row/--fence` | `cat >>`/`python3` |
| literal, pattern, batch or block | `sdt edit --old/--new [--regex] [--lines a:b] [--from-marker/--to-marker]` | `python3`/`sed -i` |
| document state | `sdt context check/status/close` | none |
| context storage migration | `sdt context migrate-dirs [--apply]` | manual directory moves |
| freeze a plan revision for agent import | `sdt context plan export <plan>` | manual task-set transcription |
| what SDT actually did | `sdt gain` | guesswork |
| track delegated work | `sdtagent task start --role <role> --brief <goal> --plan <ref> --phase <phase>` | manual agent handoffs and status polling |
| resume delegated work | `sdtagent task list` | manual task-state reconstruction |
| delegated worktree review | `sdtagent task inspect <id>` | Git status/diff |
| repository Git workflows | `sdt repo` | ad hoc Git |
| coordinate delegated work | `sdtagent task message send|list <task-id>` | untracked agent handoffs |
| apply accepted delegated changes | `sdtagent task apply preview|execute <task-id>` | manual worktree patch transfer |
| parallel commands | `sdtx parallel --cmd '<json argv>'` | shell job control |
| TLS certificate inspection and expiry | `sdtx cert inspect|expiry --host <host> | --file <pem>` | manual TLS certificate inspection |
| DNS lookup | `sdtx dns --host <host> [--type A|AAAA|MX|TXT|CNAME|NS|PTR]` | separate DNS lookup tools |
| TCP port availability | `sdtx port --host <host> --port <port> [--timeout 5s]` | manual TCP connection checks |
| colour contrast | `sdtx color contrast <fg> <bg>` | a calculator |
| image size and pixel diff | `sdtx image inspect|diff` | `magick`/`sharp` |
| manage recipient profiles | `sdt material profile create|check <id> <revision>` | manual YAML |
| export a syllabus ZIP | `sdt material package export <syllabus-id>` | manual ZIP |
| material/asset privacy | `sdt material privacy set|asset` | manual edits |
| manage source-linked briefs | `sdt material brief create|check|bind <material-id> <revision>` | manual YAML |

### HARD RULES (apply always)

1. **Intent gate — declare the chain, then proceed.** Classify work via
   `plan.md`. Standard or exploratory work starts with analysis; lightweight
   work gets one compact plan. Integrate into the current objective and answer
   trivial questions inline. Stop for commits, deletion, spending, consequential
   decisions, accepting an analysis option, or rule 4.
2. **Immutable past docs** — edit past analyses/plans only when the user names
   them; "integrate/modify" does not authorize edits.
3. **Temp files in `context/.tmp/`** — never write or run them in `/tmp` or the
   repo root.
4. **Ask before touching AGENTS.md** — request the user's confirmation before
   creating or modifying AGENTS.md.
   *Don't:* "improve" the rules while doing an unrelated task.
5. **Project block auto-fill** — after rule-4 approval, fill only missing or
   placeholder sections from project evidence. Never guess commands absent from a
   Taskfile or manifest.
6. **Frontmatter + `summary`** — every `context/` work file needs YAML frontmatter
   with the correct `kind` and mandatory `summary`; per-type instructions define
   its shape. Reindex and lint depend on it.
   *Don't:* hand-write CLI-scaffolded context files (`sdt context new`).
7. **Style & architecture agreed a priori.** State design and bounds in the plan;
   use existing conventions. Ask before changing expected behavior, scope, cost,
   significant dependencies, persistent data or hard-to-reverse consequences
   (`development.md`).
8. **Library-first** — search for maintained libraries and ask which fit before
   non-trivial code (`development.md`). Don't hand-roll parsing, HTTP or date logic.
9. **CLI-only document state** — `status`, `updated` and checklist markers are
   mutated only through the CLI: `sdt context status set`, `sdt context touch`
   for a body-only date refresh, and `sdt context check` / `sdt context task *`
   for checklist items. Do not hand-edit frontmatter state or tick `- [ ]`
   markers, and never touch the CLI-assigned `<!-- c<N> -->` id anchors.
   *Don't:* flip `status:`/`updated:` or a checkbox with the file-editing tool.
10. **Web capture via `sdtweb crawldown`** — read and keep web pages only through
    `sdtweb crawldown`: to **stdout** when the content is needed now, to a **file**
    under `context/.tmp/web/<topic>/` for disposable bodies or `context/.refs/`
    for approved evidence. Durable docs cite URLs, never temp/trash paths.
    Never use a host web-fetch tool. When
    it provably cannot fetch the page
    (auth wall, JavaScript-only, non-HTML, robots/rate limit), use the fallback
    Public HTTP(S) by default; pass `--allow-private-network` only for deliberately trusted local/private destinations. When
    capture fails, record `captured: <url> — crawldown failed: <reason>`; a claim resting on
    an uncaptured page is not *verified*. Git clones, package managers, JSON/API
    endpoints, authenticated pages and local files are not web pages.
    *Don't:* fetch a web page with a host tool, or cite an uncaptured page as fact.
11. **Local file work: the corpus is SDT's, code is the host's.** Corpus
    documents, document state, web capture and structured data go through `sdt`
    — the table picks the verb. Code editing stays the host's, except guarded
    edits (`sdt edit`: literal, pattern or hash-pinned block); interactive
    editing, patches, builds and processes stay host-side; use mapped SDT Git
    verbs, host Git otherwise. A corpus write goes through `context edit`/`set`/`check`, never a hand-edited file; `sdt write`
    is for bytes SDT produced.
    Learn a flag from `sdt schema`, never from `--help`.
    *Don't:* leave the corpus to a host tool, or hand-edit its state.
### Document ownership

- **`AGENTS.md`** — hard rules; its write-once `project` block holds conventions.
- **`context/instructions/<type>.md`** — per-type contract.

Change rules at their owner; link elsewhere. Corpus documents must use English
for titles, summaries, headings and body prose, regardless of request or project
language. Translate facts; preserve source captures and direct quotes
verbatim.

### SESSION START (always)

Read `context/essentials.md` first (~1,000-word cap). Read per-type instructions
on action. **When the entry point outgrows a session**, read the essential entries
inline, the rest as pointers; name the tier you omitted.

**Always read**: `context/essentials.md`; anything else is a lookup (`sdt context
list|search`).

**Due operations (opportunistic):** `sdt context memo due` at session start. When
something is due, surface it and ask whether to run it before or after the requested task — never block the task, and never run it silently (`memo.md`).

**On action** — read when you take that action:

| File or route | When to read |
|------|-------------|
| `context/instructions/project.md` | First time on the project |
| `context/instructions/analysis.md` | Creating or modifying an analysis |
| `context/instructions/draft.md`, `context/instructions/scope.md` | Notes or a vague goal into an analysis |
| `context/instructions/plan.md` | Creating or modifying a plan |
| `context/instructions/tasks.md` | Creating or modifying task files |
| `context/instructions/tasks-handoff.md`, `context/instructions/delegation.md` | Handoffs and CLI delegation |
| `context/instructions/tasks-review.md` | Closing a phase: verify-step, review |
| `context/instructions/decision.md` | Writing a decision record |
| `context/instructions/architecture.md` | Updating architecture docs |
| `context/instructions/worklog.md` | A final report |
| `context/instructions/notes.md`, `context/instructions/lessons.md` | A note; lessons and Do-Not-Repeat |
| `context/instructions/questions.md` | An open question |
| `context/instructions/proposal.md` | Writing a proposal |
| `context/instructions/research.md` | Running research |
| `context/instructions/sources.md` | Capturing a source |
| `context/instructions/source.md` | Cataloguing an external source |
| `context/instructions/ingestion.md` | The knowledge pipeline |
| `context/instructions/distillation.md` and `context/instructions/distillation-bridge.md` | Book-scale distillation and wiki bridge |
| `context/instructions/prompts.md` | Creating or running a tracked prompt |
| `context/instructions/reference.md` | Looking up a command |
| `context/instructions/cli.md` | Looking up usage examples |
| `sdt context get/set/unset`, `sdt q` | Frontmatter keys, JSON by gjson path |
| `context/scripts/`, `context/instructions/scripts.md` | Running or adding a bundled script |
| `context/instructions/wiki.md` | Writing wiki pages |
| `context/instructions/learning.md` | Quizzing and explaining |
| `context/instructions/lesson.md`, `context/instructions/material.md`, `context/instructions/practice.md` | Writing teaching material |
| `context/instructions/course.md` | Themes and syllabi |
| `context/instructions/briefing.md` | Writing or updating a briefing |
| `context/instructions/debugging.md` | Diagnosing a failure |
| `context/instructions/development.md` | Writing code |
| `context/instructions/authoring.md` | Instructions and agent-facing rules |
| `context/instructions/writing.md` | Editing or reviewing prose |
| `context/instructions/conversation.md` | A decision ask |
| `context/instructions/git.md` | Committing or branching |
| `context/instructions/browser.md` | Navigating or verifying a rendered layout |
| `context/instructions/browser-tools.md` | Choosing a browser tool |
| `context/instructions/vector.md` | A vector artefact: icon, logo, illustration |
| `context/instructions/vector-svg.md` | Writing or optimising SVG |
| `context/instructions/vector-tools.md` | An SVG render/verification tool |
| `context/instructions/ui.md` | Any UI/UX work |
| `context/instructions/ui-tokens.md` | Colour, spacing, type or radius tokens |
| `context/instructions/ui-components.md` | Building or changing a component |
| `context/instructions/ui-accessibility.md` | Any interactive or visual change |
| `context/instructions/ui-taste.md` | Visual direction and copy review |
| `context/instructions/ui-layout.md` | Arranging a surface, type scale |
| `context/instructions/ui-performance.md` | Performance and budgets |
| `context/instructions/ui-motion.md` | Animating, or reviewing motion |
| `context/instructions/ui-adapters.md` | A framework's idioms onto the doctrine |
| `context/instructions/ui-review.md` | Reviewing a change or a surface |
| `context/instructions/security.md` | "Is this safe?" — the audit vocabulary |
| `context/instructions/mindmap.md` | Authoring or reviewing a mind map |
| `context/instructions/mindmap-markmap.md` | The map markdown dialect |
| `context/instructions/slides.md` | Authoring or reviewing a slide deck |
| `context/instructions/slides-marp.md` | The Marp dialect |
| `context/instructions/diagram.md` | Authoring or reviewing a diagram |
| `context/instructions/diagram-mermaid.md` | The Mermaid dialect |
| `context/instructions/memo.md` | The planned-operation register and its due check |
| `context/instructions/todo.md` | The TODO inbox |
| `context/roles/` | Working as one of the SDT roles |
| `context/sdtdocs/README.md` | Per-command docs (`sdt context docs`) |

A contract with real invocation value ships as an **agent skill** under
`.agents/skills/` (e.g. `sdt-ingestion`): the skill carries the invocation-time
pipeline and points at its durable contract under `context/instructions/`.

Work directories under `context/`: `plan/`, `analysis/`, `architecture/`,
`decisions/`, `proposals/`, `research/`, `prompts/`, `worklog/`, `notes/`,
`tasks/`, `questions/`, `briefing/`, `tmp/`, `trash/`, `scripts/`,
`roles/` (and `wiki/`, `sdtdocs/`). Bundled scripts:
`context/scripts/index.md` (`scripts.md`).

### 5-stage development lifecycle

Choose the work path by reversibility, uncertainty, impact and acceptance
needs. Lightweight work uses one compact plan. Standard work uses analysis
and plan. Exploratory work investigates before implementation planning
(`plan.md`).

1. **Analysis** — integrate/modify the current analysis; type it first
   (`categories`, expected outcome: information or implementation). It carries
   context, evidence and decisions. Ask before decomposition changes scope.
   Every option ends accepted by the user,
   proposed, rejected or `postponed` (`analysis.md`).
2. **Plan** — carries implementation, maps each objective
   and its observable acceptance criteria to its phases; global final checks
   belong in Completion criteria (`plan.md`).
3. **Execution** — the plan is the ledger: phases carry the checklist
   (`sdt context check <plan> <id>`), and `## Review` the focused test
   verdicts. A task file exists only to split across parallel agents
   (`tasks.md`).
4. **Close** — run `sdt context close <plan>` with `--no-cascade` if intended
   outcomes remain unverified or required user acceptance is pending.
   Propose a Conventional Commits message and ask whether to commit (`git.md`).
5. **Final reports** — derive worklog from closeout and record reusable lessons.

Sub-agents and the no-silent-downgrade rule: `plan.md`.

Before closing a phase run the verify-step and focused tests for changed behavior;
CI/release retains its complete required suite (`development.md`). A document and the code disagreeing is `DISCREPANT`, reported
not resolved (`context/instructions/reconciliation.md`). Then `sdt context reindex` and
`sdt context lint` — with the baseline, the claim is **no new findings**, never
"clean". Record focused test verdicts under `## Review`.

At session end: note open tasks/questions in `context/tasks/` or `questions/`,
and run the bounded signal check (`worklog.md`, *Signal review*), recording a
routed capture or `none`. Substantive answers are filed into `context/`. Discover the build/test/lint commands from the project; record them in
`project.md` if none.

### Communication (default)

Code work: concise, direct, no filler or hedging, technical terms exact. Pattern:
`[thing] [action] [reason]. [next step].` Code first, three lines at most.

- **Lead with the do-able thing**: a command, path or snippet that answers the
  request comes first, prose after.
- **Number multi-step work** with the fewest bounded steps, and name one concrete
  next action when anything is left open. Finish the first issue, surface a second
  once, at the end. Restate state in one line across turns.
- **No preamble, no recap, no closer**: run the first-and-last-line test; keep a
  hedge that carries real uncertainty.
- **When to break it**: an explain request, a decision ask, a destructive action, a
  debug spiral, real ambiguity, or a rule that fights the task or the harness.

A turn the reader must decide from is its own register, in the user's language;
documents stay technical (`writing.md`) and the recipe is in
`context/instructions/conversation.md`.

### Open points (no open questions in analysis/plans)

Analysis and plans carry no open points. When a decision is missing, ask on the
fly or register it in `context/questions/` and prompt the user to answer. Every
questions document, and every document deriving from another (plan→analysis,
tasks→plan, decision→architecture, follow-up analysis), keeps a `sources`
reference for bidirectional traceability. Once answered, resolve the point in the
document and mark the question resolved.

### Patterns (keep updated)

An agreed style, architecture or workflow goes back into the project block and
`context/worklog/` (`development.md`).

### Document conventions

- **No H1 title** — bodies start at H2; the frontmatter title is the title.
- **Statuses** — per-type vocabularies (default, `draft`/`active`/`archived`
  semantics) live once in the type registry; `sdt context vocab` prints them with
  each kind's default and tier. Validate before setting.
- **Frontmatter lint families are always on.** `maturity`, `warrant`,
  `evidence_class`, `verified_at`/`verified_against`, `rigor`, `objective`, lesson
  `objectives`/`difficulty`/`minutes`, and `privacy` are checked for every project;
  older `instructions.frontmatter` settings are ignored. Base keys (`kind`, `id`,
  `title`, `summary`, `status`, `created`, `updated`) stay mandatory.
- **Create with the CLI first** — `sdt context new --type <t>` (or
  `sdt context task`); timestamps come from `sdtx time iso`. Hand-write only what
  the CLI lacks.
- **Form is grounded, not guessed.** A human-judged form no captured source states
  starts with scoped research (`development.md`, *Grounding a form*).

### Keep the chain

Follow HARD RULE 1 for work classification and approval gates.

<!-- sdt:end:instructions -->

<!-- sdt:begin:project -->

## Project

### Stack

Go (see `.tool-versions`; `go.mod` states the module requirement) · pure-Go, no CGO · cobra CLI + viper config.

Key dependencies:

- `github.com/spf13/cobra` — CLI framework
- `github.com/spf13/viper` — config file loading
- `github.com/goccy/go-yaml` — YAML marshal/unmarshal
- `github.com/pelletier/go-toml/v2` — TOML support
- `github.com/vmihailenco/msgpack/v5` — MessagePack support
- `github.com/golang-jwt/jwt/v5` — JWT parsing/validation
- `golang.org/x/crypto` — bcrypt
- `golang.org/x/text` — Unicode text transforms
- `github.com/JohannesKaufmann/html-to-markdown`, `github.com/gocolly/colly`,
  `codeberg.org/readeck/go-readability/v2` — (crawldown)
- `github.com/makiuchi-d/gozxing` — QR code encode/decode (qrcode)
- `github.com/pquerna/otp` — TOTP/HOTP generation (totp)
- `github.com/sethvargo/go-password` — password generation (password)
- `github.com/segmentio/ksuid`, `github.com/matoous/go-nanoid/v2`, stdlib `uuid` — ID generation (uid)
- `github.com/hashicorp/go-version` — version comparison (vman)
- `github.com/lmittmann/tint` — coloured `log/slog` handler
- `github.com/coder/acp-go-sdk` — ACP (Agent Client Protocol) client for the viewer's
  agent bridge (`internal/acpbridge`)
- `@assistant-ui/react` — the agent chat panel's runtime and primitives (`web/`)
- `yaml` — YAML frontmatter parsing in the viewer metadata panel (`web/`, lazy-loaded chunk)

### Build & Run

```bash
task build                        # CLI -> bin/sdt
task build-viewer                 # web SPA build + embed + sdtviewer -> bin/sdtviewer
task web-install                  # bun install in web/
```

Equal to `go build -o bin/sdt ./cli` for the CLI and
`bun run build` (in `web/`) → copy `web/dist` → `viewer/dist` → `go build -o
bin/sdtviewer ./viewer` for the standalone viewer (embedded SPA via
`//go:embed all:dist`; `viewer/dist` is gitignored except `.gitkeep`).

Module `github.com/sandrolain/sdt`. Entry `cli/main.go` (sets build-time vars);
`main.go` at repo root is a legacy duplicate. `web/` is Bun + Vite + React TS;
DOM tests use **jsdom** (happy-dom breaks DOMPurify).

A bare `go build ./...` fails: `context/` holds a clone with C files and broken
packages. Scope it — `go build $(go list -e ./... | grep -v /context/)` — or
build the package you touch (`go build ./cli ...`).

**Regenerating the generated surfaces** (after any `internal/templates/**` edit, in
this order): `go build -o bin/sdt ./cli`, then `sdt init --force` (instruction
modules + `AGENTS.md`), `sdt context roles init --force` (`context/roles/**`) and
`sdt context docs` (`context/sdtdocs/`). An edit to **this project block** needs only
the roles one: `roleProjectFacts` derives every role profile's `Conventions` from it, so
a line added here drifts all 8 profiles. Skipping the roles one leaves
`TestGeneratedRolesMatchTemplates` failing on a change that looked complete. For template or CLI-generated-surface changes, commit the implementation provisionally, run `task build-and-install`, then `sdt context refresh` and the required tests and checks; if a fix is needed, amend the commit and repeat build/install, refresh and verification. Two
goldens are **inline in tests** rather than on disk — `TestRoleSharedTemplateGolden`
and the head strings in `TestProjectTemplateIdentity` — so `UPDATE_GOLDEN=1` does
not reach them and the literal is edited by hand.

### Test

```bash
# Go: a bare `go test ./...` fails for the build's reason; exclude it:
go test $(go list -e ./... | grep -v /context/) -coverprofile=coverage.out
go tool cover -func=coverage.out

cd web && bun run test          # vitest (jsdom)
```

`task test` wraps the scoped Go command. Package-specific exceptions use the
explicit non-regression floors in README.md and scripts/verify.sh.

The agent bridge's wire is pinned from both sides: the Go tests write
`internal/acpbridge/testdata/wire/*.json` and a TS test reads them, so a renamed field
fails one half or the other. Regenerate with
`UPDATE_GOLDEN=1 go test ./internal/acpbridge/`, then run **both** suites — the Go test
compares the fixtures with what the bridge produces and the TS test compares the
browser's own builders with them.

### Lint & Format

```bash
golangci-lint run ./cli/... ./viewer/... ./internal/... .
gofmt -w ./cli ./internal ./viewer ./main.go
govulncheck ./...

cd web && bun run lint && bun run fmt:check    # oxlint + oxfmt
```

### Conventions

- **Check the installed CLI at session start.** Run `sdt version` and compare its `commit` with `git rev-parse HEAD`; if they differ, run `task build-and-install` from a clean checkout, then verify the commit again. The install task refuses a dirty checkout.
- **Codex tester runs use a disposable Git worktree.** Inspect and discard all tester changes without applying them to the main checkout; the worktree isolates changes but does not prevent edits inside it.

- **Language**: all code, comments, and documentation in English.
- **The instrument surfaces.** `--progress` narrates on stderr only and every
  invocation closes with one `sdt-done` line; exit 3 is a partial success and 4 a
  decision, defined once in `sdt --help`. `.sdt/usage/` records the command path,
  exit, duration, stdout bytes and an optional hit count — never an argument or any
  content — and `sdt gain` reports counted facts only (decision 0037).
- **The Toolbox table is data, not prose.** The map at the top of the
  always-loaded block lives in `internal/templates/toolbox.go`;
  `TestToolboxRowsExistInManifest` fails when a row names a command,
  subcommand or flag the binary lacks, and `TestToolboxSkillTableMatchesRows`
  keeps the `sdt-toolbox` skill's copy identical. A new verb adds its row in
  the same commit, so the table is never ahead of the binary.
- **The always-loaded ceiling is 2,440 words**, and the number is owned twice:
  `context/instructions/authoring.md` and the pin in
  `cli/cmd/instructions_budget_test.go`. Changing one without the other fails
  `TestInstructionBudgetCoversEveryModule`.
- **Colours**: `web/src/styles/tokens.css` owns every raw colour and the
  semantic aliases. Outside it, migrate a literal only when it is a semantic
  role (surface, border, text tone, state, focus ring, elevation); leave a
  categorical identity (graph cluster, edge or boundary colour) as a raw value
  with a one-line comment saying why.
  `web/src/styles/tokenMigration.test.ts` guards the elevation role.
- **Web frontend conventions** (`web/`, React + Vite + Bun + Vitest/jsdom):
  - **Derive during render.** Compute a value that depends on props or state in
    the render body — including resetting state during render, React's
    documented pattern — not in an effect; an effect that only derives state is
    a defect.
  - **Reset the store in `afterEach`.** A shared store or module-level state is
    reset between tests; a change to a shared component or store shape fans out
    to its tests, so budget for it.
  - **Await the exact node.** A DOM test waits on the node it asserts, not a
    sibling or a fixed sleep.
  - **Register a transition before the value changes.** A CSS transition enabled
    by the same render that changes the property never runs: set the enabling
    attribute and force a reflow before the change.
  - **One date formatter.** `web/src/lib/frontmatter.ts` owns date formatting;
    never format a date ad hoc in a component.
  - **An arrow function has no `arguments`.** Use a rest parameter instead.
  - **A custom property the stylesheet uses must exist, and a test says so.**
    `web/src/styles/tokenMigration.test.ts` asserts that every bare `var(--…)` in
    `index.css` is declared in the token layer, declared locally, or injected by a scope
    that documents its own names (the JSON Canvas container, the dockview theme). A `var()`
    with a fallback is exempt: it degrades to the fallback rather than rendering nothing,
    which is the defect the guard exists for — the agent panel once shipped transparent on
    `var(--bg)`, a name that only exists inside the canvas scope.
  - **Motion has one home.** `--motion-panel-duration` and `--motion-panel-easing` in
    `tokens.css` are the app's arrival: a slide-in hangs off the entering state
    `react-aria-components` computes (`[data-entering]`, set on mount — never a transition
    enabled by the same render that changes the property) under
    `@media (prefers-reduced-motion: no-preference)`. A second surface reuses both rather
    than inventing a curve.
  - **The web type gate is `bun run build`, not `tsc --noEmit`.** The build runs
    `tsc -b` through the project references, which is stricter: an ad-hoc
    `tsc --noEmit -p tsconfig.json` passes where the delivery build fails — it has
    already rejected a conditional return type and a parameter property that way. Run
    the build before claiming the web half is green.
  - **A kind change runs the full web gate.** `web/src/lib/kinds.ts` mirrors
    `cli/cmd/context_types.go`, so a `kind` change runs `bun run test` and the
    build, not only the Go tests.
- **Tests**: every new command must have a `_test.go` file; benchmark tests in a
  separate `_bench_test.go`.
- **Coverage**: minimum 70% per Go package.
- **Lint**: no `golangci-lint` issues before committing.
- **No CGO**: all dependencies must be pure-Go; no `cgo` usage.
- **Commands**: cobra, one file per command group under `cli/cmd/`. Follow the
  pattern: read input via `getInputString`/`getInputBytes`, read flags via
  `getStringFlag`/`getBoolFlag`/`getIntFlag`, output via `outputString`/`outputBytes`,
  errors via `exitWithError(cmd, err)`. Register with `rootCmd.AddCommand(myCmd)` in `init()`.
- **Global flags** (do not redefine): `--format text|json|yaml`, `--log-format text|json`, `--quiet`,
  `--no-color`, `--input`, `--inb64`, `--file`. Read `--format` with `getFormat(cmd)`.
- **Project-scoped commands** (e.g. `sdt context`) read identity from `--project`/`--group`
  flags, then `.sdt.yaml` (walking up from `$CWD` like `.git`); error if absent.
  Create with `sdt init --project … --group … --yes` or `sdt config init`.
- **Instruction-module portability** — the instructions `sdt init` writes
  into *every* bootstrapped project must be portable: the agent must not need, or
  know, this repository's own implementation. This rule is **this repository
  only** and is not shipped to bootstrapped projects. A new or edited module is
  judged by six tests — SUBJECT, PRESUPPOSITION, LOCATION, PRESCRIPTION, DELIVERY,
  BOUNDARY — defined in `context/instructions/authoring.md`. The
  viewer-independence invariant — no `viewer`/`sdtviewer` token, word-boundary
  matched — is enforced by `internal/templates/templates_test.go`
  (`TestGeneratedSetIsViewerFree`) over the templates, the AGENTS.md instructions
  block and the roles core layer. A mechanical constraint becomes a gate, not
  prose.
- **A capability that reaches outside the process is gated, not trusted.** A viewer
  surface that touches something beyond the browser — the document-state delegation to
  the CLI (decision 0027) and the agent bridge both do — is available only on a
  **loopback bind**, only after an **explicit act of the user**, and it accepts a request
  only from **its own origin**. A non-loopback bind disables it and says so; the agent
  endpoints are the stricter case, taking a missing `Origin` only with
  `Sec-Fetch-Site: same-origin`, which no page can forge. The detail lives in
  `context/architecture/agent-bridge-acp-chat-panel.md`.
  - **What counts as the user's act, and what never can.** For the agent bridge the act is
    the *config that declares the agent* (`agent.command` in `.sdt.yaml`, the project's own
    file) or the activation in the panel — both are the user speaking, once. A **request is
    never that act**: the activation endpoint carries no body, a body naming a command or a
    socket is refused rather than ignored, and the argv is executed directly with **no
    shell**, so nothing between a page and the spawn path can invent a command.
  - **The process the viewer starts is the viewer's to stop.** One agent per bridge,
    started idempotently, restarted within a bound when it dies while working, and taken
    down with its **process group** when the viewer goes: an agent that spawns helpers must
    not leave one behind. A reader's stop is not a death and is not restarted.
- **The agent wire log is opt-in and project-declared.** `agent.log` in `.sdt.yaml`
  (absent = off) names a path resolved inside the project root — `..`, an absolute path
  outside and a symlink escape are refused; it may carry `{timestamp}`/`{session}`
  placeholders. The bridge tees the raw ACP wire (`internal/acpbridge/trace.go`), the
  viewer owns the path and the files (`viewer/agent_trace.go`, mode 0600); a path that
  cannot be used turns the capture off with one sentence and never breaks the conversation.
- **Reusable workflow lessons** — during plan validation, create a `context/notes/` entry only when the run reveals a reusable lesson, repeated friction, or a workflow/instruction gap; route it through `context/instructions/worklog.md` (*Signal review*). If there is no reusable signal, record `none`; do not create a per-plan self-assessment note.

<!-- sdt:end:project -->
