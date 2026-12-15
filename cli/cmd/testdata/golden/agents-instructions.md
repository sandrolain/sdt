## Instructions

This project is managed with SDT: this block, and the write-once
`<!-- sdt:begin:project -->` block below for project conventions.
Project: p · Group: g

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
| two files | `sdtx diff <a> <b>` | `diff` |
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
| byte encodings and random bytes | `sdtx b32|b64|b64url|hex|bytes` | one-off byte conversion scripts |
| structured data conversion | `sdtx conv --in <format> --out <format>` | manual format conversion scripts |
| structured item extraction | `sdtx extract --type <type>` | one-off extraction scripts |
| JSON transforms | `sdtx json pretty|minify|valid` | manual JSON formatting and validation |
| HTML entity encoding | `sdtx html encode|decode` | manual HTML entity conversion |
| compression | `sdtx gzip|gunzip` | manual compression utilities |
| regular expression matching and replacement | `sdtx regexp|re replace` | one-off regular expression scripts |
| password hash and verification | `sdtx bcrypt [verify]` | ad hoc password hashing |
| HMAC generation | `sdtx hmac --key <secret>` | one-off HMAC scripts |
| JWT inspection and validation | `sdtx jwt parse|claims|valid` | manual JWT inspection |
| keypair and password generation | `sdtx keypair` and `sdtx password` | manual secret generation |
| sign and verify data | `sdtx sign` / `sdtx verify` | manual signing utilities |
| time-based one-time passwords | `sdtx totp code|verify|uri|image` | one-off TOTP scripts |
| QR code encode and read | `sdtx qrcode|qr [read]` | standalone QR utilities |
| semantic version operations | `sdtx vman|v` | manual semantic version parsing |
| template rendering and validation | `sdtx template [validate]` | one-off template scripts |
| token estimation and text truncation | `sdtx tokens` and `sdtx truncate` | manual token estimates |
| parse and edit dotenv files | `sdtx env parse|get|set|merge` | manual dotenv parsing and edits |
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
