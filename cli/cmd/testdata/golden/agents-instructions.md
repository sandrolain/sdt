## Instructions

This project is managed with SDT: this block, and the write-once
`<!-- sdt:begin:project -->` block below for project conventions.
Project: p · Group: g

### Toolbox — what goes through `sdt`

Pick by the operation; if the verb cannot, use the host tool and say so.

| Need | Verb | Instead of |
|---|---|---|
| corpus, by meaning | `sdt context search <q>` | `grep` |
| term meaning | `sdt context wiki glossary` | recalling a definition |
| a cold corpus: what it holds | `sdt context map` | guessing from `ls` |
| a book, by meaning, without an index | `sdt chunk search <artifact> <q>` | a throwaway search index |
| corpus text, line range, numbered | `sdt read -p <ref> [--lines a:b] [--numbered] [--count]` | `cat`/`sed -n`/host reader |
| checksum of a file | `sdt sha256 <file> --hex` | `shasum` |
| listing, sizes | `sdt ls --stat` | `ls -la` |
| ingestion queue | `sdt context ingest list` | `ls` of context/ingestion |
| paths by glob | `sdt find <glob>` | `find` |
| tree search, one file | `sdt grep <p> [--path <f>]` | `grep -r`/`grep -n` |
| web page | `sdt crawldown <url>` | fetcher |
| JSON, API | `sdt http` into `sdt q get - <path>` | `curl`/`jq` |
| two files | `sdt diff <a> <b>` | `diff` |
| append, table row, fence | `sdt context edit --append/--row/--fence` | `cat >>`/`python3` |
| literal, pattern, batch or block | `sdt edit --old/--new [--regex] [--lines a:b] [--from-marker/--to-marker]` | `python3`/`sed -i` |
| document state | `sdt context check/status/close` | none |
| what SDT actually did | `sdt gain` | guesswork |
| track delegated work | `sdt agent task start --role <role> --brief <goal> --plan <ref> --phase <phase>` | manual agent handoffs and status polling |
| resume delegated work | `sdt agent task list` | manual task-state reconstruction |
| coordinate delegated work | `sdt agent task message send|list <task-id>` | untracked agent handoffs |
| apply accepted delegated changes | `sdt agent task apply preview|execute <task-id>` | manual worktree patch transfer |
| several commands at once | `sdt parallel --cmd '<json argv>'` | shell job control |
| colour contrast from two values | `sdt color contrast <fg> <bg>` | a calculator |
| image size and pixel diff | `sdt image inspect|diff` | `magick`/`sharp` |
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
2. **Immutable past docs** — touch past analyses/plans only when the user points
   to them. "Integrate/modify" never authorizes editing them.
3. **Temp files in `context/tmp/`** — never write or run them in `/tmp` or the
   repo root.
4. **Ask before touching AGENTS.md** — request the user's confirmation before
   creating or modifying AGENTS.md.
   *Don't:* "improve" the rules while doing an unrelated task.
5. **Project block auto-fill** — after rule-4 approval, fill only missing or
   placeholder sections from project evidence. Never guess commands absent from a
   Taskfile or manifest.
6. **Frontmatter + `summary`** — every work file under `context/` starts with
   YAML frontmatter (kind correct for the file type, mandatory `summary`); the
   index (`sdt context reindex`) and lint depend on it. Each per-type
   instruction file specifies the exact frontmatter for that kind.
   *Don't:* hand-write a `context/` file the CLI scaffolds (`sdt context new`).
7. **Style & architecture agreed a priori.** State the design and bounds in the plan.
   Apply existing conventions autonomously. Ask before changes to expected
   behavior, scope, cost, significant dependencies, persistent data or
   consequences that are difficult to reverse (`development.md`).
8. **Library-first** — evaluate existing libraries (search + local docs), present
   a shortlist and ask which to use (`development.md`).
   *Don't:* hand-roll parsing, HTTP or date logic a maintained library covers.
9. **CLI-only document state** — `status`, `updated` and checklist markers are
   mutated only through the CLI: `sdt context status set`, `sdt context touch`
   for a body-only date refresh, and `sdt context check` / `sdt context task *`
   for checklist items. Do not hand-edit frontmatter state or tick `- [ ]`
   markers, and never touch the CLI-assigned `<!-- c<N> -->` id anchors.
   *Don't:* flip `status:`/`updated:` or a checkbox with the file-editing tool.
10. **Web capture via `sdt crawldown`** — read and keep web pages only through
    `sdt crawldown`: to **stdout** when the content is needed now, to a **file**
    under `context/refs/<topic>/` when it must be kept or cited. A host web-fetch
    tool is never used for a web page. When it provably cannot fetch the page
    (auth wall, JavaScript-only, non-HTML, robots/rate limit), use the fallback
    and record `captured: <url> — crawldown failed: <reason>`; a claim resting on
    an uncaptured page is not *verified*. Git clones, package managers, JSON/API
    endpoints, authenticated pages and local files are not web pages.
    *Don't:* fetch a web page with a host tool, or cite an uncaptured page as fact.
11. **Local file work: the corpus is SDT's, code is the host's.** Corpus
    documents, document state, web capture and structured data go through `sdt`
    — the table picks the verb. Code editing stays the host's, except guarded
    edits (`sdt edit`: literal, pattern or hash-pinned block); interactive
    editing, patches, git, builds and processes stay the host's. A corpus write goes
    through `context edit`/`set`/`check`, never a hand-edited file; `sdt write`
    is for bytes SDT produced.
    Learn a flag from `sdt schema`, never from `--help`.
    *Don't:* leave the corpus to a host tool, or hand-edit its state.
12. **Agent permissions are host-enforced.** Treat prompt-only scopes as advisory;
    verify actual sandbox/tool limits before delegation (`delegation.md`).

### Document ownership

- **`AGENTS.md`** — the hard rules and this block; the write-once `project` block
  holds project conventions.
- **`context/instructions/<type>.md`** — the per-type contract for one kind or
  activity.

Change a rule where it is owned; link from the others, never duplicate.

### SESSION START (always)

Read `context/essentials.md` first — generated, capped at ~1,000 words. Per-type
instruction files are **on-demand**: read one when you act. **When the entry
point outgrows a session**, read the essential entries inline, the rest as
pointers; name the tier you omitted.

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
| `context/instructions/distillation.md` | A source too large to read whole |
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
   and its observable acceptance criteria
   to its phase and ends with a **Validation phase** (`plan.md`).
3. **Execution** — the plan is the ledger: phases carry the checklist
   (`sdt context check <plan> <id>`), `## Review` the verdicts, `### Gate` the
   runs. A task file exists only to split across parallel agents
   (`tasks.md`).
4. **Close** — run `sdt context close <plan>` with `--no-cascade` if intended
   outcomes remain unverified or required user acceptance is pending.
   Propose a Conventional Commits message and ask whether to commit (`git.md`).
5. **Final reports** — derive worklog from closeout and record reusable lessons.

Sub-agents and the no-silent-downgrade rule: `plan.md`.

Before closing a phase run the verify-step; at local delivery use the project's
change-aware checks when available, while CI/release retains its complete
required suite (`development.md`). A document and the code disagreeing is `DISCREPANT`, reported
not resolved (`context/instructions/reconciliation.md`). Then `sdt context reindex` and
`sdt context lint` — with the baseline, the claim is **no new findings**, never
"clean" — and `sdt agent gate` for a hard gate (`--record --plan <ref>` appends
to `## Review`).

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
- **Optional frontmatter is declared, not assumed.** `maturity`, `warrant`,
  `evidence_class`, `verified_at`/`verified_against`, `rigor` and the `objective`
  key with its checklist are families a project turns on in `.sdt.yaml`
  (`instructions.frontmatter`); an undeclared family produces no lint finding, so
  "0 findings" keeps its meaning. Base keys (`kind`, `id`, `title`, `summary`,
  `status`, `created`, `updated`) stay mandatory.
- **Create with the CLI first** — `sdt context new --type <t>` (or
  `sdt context task`); timestamps come from `sdt time iso`. Hand-write only what
  the CLI lacks.
- **Form is grounded, not guessed.** A human-judged form no captured source states
  starts with scoped research (`development.md`, *Grounding a form*).

### Keep the chain

Follow HARD RULE 1 for work classification and approval gates.
