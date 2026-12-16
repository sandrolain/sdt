# sdt

[![CI](https://github.com/sandrolain/sdt/workflows/CI/badge.svg)](https://github.com/sandrolain/sdt/actions/workflows/ci.yml)
[![Security](https://github.com/sandrolain/sdt/workflows/Security/badge.svg)](https://github.com/sandrolain/sdt/actions/workflows/security.yml)
[![Release](https://img.shields.io/github/v/release/sandrolain/sdt)](https://github.com/sandrolain/sdt/releases)
[![Go Report Card](https://goreportcard.com/badge/github.com/sandrolain/sdt)](https://goreportcard.com/report/github.com/sandrolain/sdt)
[![License](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

**Your agent's reasoning, kept in the repository — not in the chat.**

<img src="./web/public/sdt-lockup.svg" alt="SDT — local-first project memory for AI-assisted development" width="460" />

<img src="./docs/assets/readme/viewer-graph.png" alt="The sdtviewer knowledge graph over a project corpus: clustered nodes, labelled concepts and relation filters" width="100%" />

`context/` graph of a real corpus — every node a document, every edge a checked relation.

## What you get

| You get | How it works |
|---|---|
| **Reasoning that survives the session** — analyses, plans, decisions and tasks live as Markdown under `context/`, next to the code | A five-stage loop enforced by the binary: intent → analysis → plan → tasks → reports. Status is a state machine in the CLI, not a habit (`sdt context status set` validates against per-kind vocabularies) |
| **A viewer over the whole corpus** — tree, search, wiki graph (2D/3D), mindmaps, board and a live agent chat beside the page | `sdtviewer` serves your `context/` read-only on loopback — no database, no hosted service |
| **Evidence over claims** — unfinished work cannot pass as done | Focused tests cover changed behavior; CI runs the complete required suite |

## Quickstart

Download the archive for your macOS or Linux architecture and `checksums.txt` from the
[latest release](https://github.com/sandrolain/sdt/releases/latest). Calculate the
archive's SHA-256 (`shasum -a 256 <archive>` on macOS, `sha256sum <archive>` on Linux)
and compare it with the matching filename in `checksums.txt`. Then unpack the archive
and place `sdt`, `sdtx`, `sdtkb`, `sdtagent` and `sdtviewer` in a directory on
`PATH`. The archive also includes the project-independent `sdtweb` executable;
install only that binary when you need standalone web search and capture.

Confirm the installed executables are reachable:

```bash
sdt version
sdtx version
sdtagent version
sdtviewer --version
sdtweb --version
sdtkb version
```

To build and install all five from source, install Go 1.27.4 or later,
[Bun](https://bun.sh/), and Task (go-task). Start from a clean checkout: the
versioned install refuses a dirty working tree, so commit or stash local changes
first.

```bash
git clone https://github.com/sandrolain/sdt
cd sdt
task build-and-install # installs sdt, sdtx, sdtweb, sdtkb, sdtagent and sdtviewer to GOPATH/bin
```

Then initialize a project:

```bash
cd your-project
sdt init --project my-project --group my-project --yes
```

Bootstrap writes `.sdt.yaml`, `AGENTS.md` and the `context/` skeleton — conventions
agents read first (`--project`/`--group` name the project and its grouping scope;
`--yes` takes the defaults). Go is not needed to use an installed release. Then put
one real question in:

```bash
sdt context new --type analysis --title "Why checkout drops sessions on Safari" \
  --summary "Reproduce the Safari session drop and decide the fix."
sdt context list --type analysis
# context/analysis/20261112-115842-why-checkout-drops-sessions-on-safari.md
```

That file now carries sources, links and a status your linter and your agents can check. See it in the browser:

```bash
sdtviewer serve --open
```

## Executable ownership

| Executable | Owns |
|---|---|
| `sdt` | Project setup, document and corpus commands, generated project assets |
| `sdtx` | Project-independent utilities such as hashing, JSON queries, time, colour, URL, ID, string and image tools |
| `sdtweb` | Project-independent web search and Markdown capture |
| `sdtkb` | Project-scoped wiki, ingestion, search, research, learning and material workflows |
| `sdtagent` | ACP sessions, task execution and management, and the project Coordinator service |
| `sdtviewer` | Browser UI, corpus HTTP API and same-origin browser boundary; proxies agent chat to `sdtagent` over the project socket |

See [the standalone web CLI guide](docs/sdtweb.md) for provider configuration,
URL-list capture, output formats and exit codes.

See [the knowledge CLI guide](docs/sdtkb.md) for its command inventory and the
legacy `sdt` paths retained during migration.

Install only the utility CLI from a tagged release with
`go install github.com/sandrolain/sdt/cmd/sdtx@latest`. Utility commands that
formerly lived under `sdt` now live under `sdtx`; see the [utility CLI migration
guide](docs/sdtx.md) for the path map.

The project Coordinator broker and timer commands are owned by `sdtagent`
under `sdtagent coordinator`. The service processes durable project events
and due schedules independently of `sdtviewer`.

## Keep the project Coordinator running on macOS

Run the supervised Coordinator with `sdtagent coordinator broker supervised`. The
process stays in the foreground; launchd restarts it after an unexpected exit, with a
30-second throttle.

The Coordinator service consumes durable project events and due schedules even while
`sdtviewer` is closed. Configure `agent.command` and at least one role under
`delegation.agents` in the project's `.sdt.yaml`, then install a per-user LaunchAgent.

Create `~/Library/LaunchAgents/com.sdt.coordinator.project.plist`, replacing the
example paths with absolute paths for the installed `sdtagent` executable and project.
Ensure `PATH` includes the directory containing the configured ACP provider, or use
an absolute provider path in `.sdt.yaml`:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>com.sdt.coordinator.project</string>
  <key>ProgramArguments</key>
  <array>
    <string>/absolute/path/to/sdtagent</string>
    <string>coordinator</string><string>broker</string><string>supervised</string>
  </array>
  <key>WorkingDirectory</key><string>/absolute/path/to/project</string>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>30</integer>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key><string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
  </dict>
  <key>StandardOutPath</key><string>/absolute/path/to/project/.sdt/agent/coordinator-launchd.log</string>
  <key>StandardErrorPath</key><string>/absolute/path/to/project/.sdt/agent/coordinator-launchd-error.log</string>
</dict>
</plist>
```

Load and inspect it for the current macOS user:

```bash
mkdir -p "$HOME/Library/LaunchAgents" /absolute/path/to/project/.sdt/agent
launchctl bootstrap "gui/$(id -u)" "$HOME/Library/LaunchAgents/com.sdt.coordinator.project.plist"
launchctl print "gui/$(id -u)/com.sdt.coordinator.project"
cd /absolute/path/to/project
sdtagent coordinator broker status
```

The viewer reports broker health and whether each handoff is waiting or has a native
task receipt. `sdtagent coordinator broker start` does not create a second consumer
while the supervised service is live. Stop it by unloading the LaunchAgent; a manual
`broker stop` is refused while launchd owns the service:

```bash
launchctl bootout "gui/$(id -u)/com.sdt.coordinator.project"
cd /absolute/path/to/project
sdtagent coordinator broker status
```

To remove the setup, unload it first and then remove the plist. These commands affect
only this user's project service; they do not stop the interactive viewer.

## What sdt is not

- **Not a hosted service** — everything runs locally from your repository; no hosted account, remote server or cloud sync.
- **Not a chat-memory plugin** — it is a workflow with gates; the agent's reasoning lands in reviewable files, not in a prompt side-channel.
- **Not an all-or-nothing framework** — bootstrap once, then each command works standalone in pipelines and scripts.

## How it compares

| What you need | sdt | Spec-driven template kits | Note-taking knowledge bases |
|---|---|---|---|
| Intent → analysis → plan → task trail the agent cannot skip | Enforced: status machine + lint + gate in the binary | Templates and prompts — enforcement is the agent's goodwill | Not their concern |
| Provenance on every claim | `sources`/`links` frontmatter, lint-checked | Partial | Good — but outside the repository |
| A browsable corpus: graph, mindmaps, search, agent beside the page | Local viewer over the same files | None | Their app, hosted or desktop |
| Where the knowledge lives | Your repo — plain Markdown your `git` already versions | Your repo (templates) | An external store |

## Orientation

SDT is **local-first, agent-aware and evidence-driven**:

- **Local-first** — knowledge stays in the repository as readable files; the workflow works offline, with no database or remote service.
- **Agent-aware** — commands, schemas, generated instructions and role profiles are designed for human and machine consumers, with explicit contracts and deterministic output (`--format json|yaml|text`).
- **Evidence-driven** — documents carry their sources and provenance; focused tests and CI provide checkable evidence, and `git blame` disciplines memory the same way it disciplines code.

### The lifecycle

```mermaid
flowchart TD
    A[Non-trivial intent] --> AN["1 · Analysis<br/>context/analysis/*"]
    AN --> P["2 · Plan<br/>context/plan/*"]
    P --> T["3 · Task files, one per phase<br/>context/tasks/*"]
    T --> E["4 · Execution<br/>architecture/ + decisions/ as needed"]
    E --> W["5 · Verify step + reindex/lint<br/>then final reports"]
    W -->|issues| E
    W --> WL["worklog/ · notes/<br/>append-only closeout"]
    TG["Intent gate: get user approval"] -.-> P
```

Three principles behind it: **files are the source of truth** (plain Markdown with YAML frontmatter — diffable, reviewable, greppable; the file is always canonical); **evidence over authority** (analyses feed plans, plans produce task files, tasks close only through the verify-step, and every conclusion can be walked back to its sources); **humans stay in control** (the plan is approved by the user, and decisions that change the project remain human decisions).

## The viewer

<img src="./docs/assets/readme/viewer-document.png" alt="The sdtviewer document page: the wiki page rendered with its tree, metadata panel and links panel" width="100%" />

Standalone `sdtviewer` (source-built, see Quickstart) serves the corpus read-only: document tree with state filters, fulltext and hybrid lexical+semantic search, the wiki graph above, per-page mindmaps, a JSON Canvas board — and, optionally, an agent chat.

**Status: beta.** The CLI is stable for daily use; all three executables now ship in macOS and Linux release archives, and the wiki knowledge engine is a pilot over one domain.

<img src="./docs/assets/readme/viewer-agent-chat.png" alt="The agent chat panel over the graph view: the ACP agent summarising the plan in progress, with the model picker and composer" width="100%" />

### Agent chat (optional)

The project declares its ACP agent in `.sdt.yaml`. An authorized state read can start
or attach to the per-project `sdtagent` task broker; that does not start the configured
provider. Open the chat panel and choose its explicit start action to launch the
provider:

```yaml
# .sdt.yaml
agent:
  command: ["opencode", "acp"]   # an argv list, executed directly — no shell
  model: "opencode/big-pickle"   # optional: absent means the agent's own default
```

`sdtviewer` proxies chat through a private, versioned Unix socket and keeps the browser-facing API on loopback with same-origin checks. The ACP bridge asks for approval on tool requests, confines file callbacks to the project root and refuses terminals. Architecture: `context/architecture/agent-bridge-acp-chat-panel.md`.

## Features

- **Typed document registry** — create, list, search, reindex and lint the corpus through one uniform CLI (`sdt context …`); statuses are validated per kind, and 18 document kinds cover analyses, plans, decisions, wiki, research, worklog and more (`sdt context status vocab`).
- **Search that reaches meaning** — ranked section-level search fusing a lexical index with semantic embeddings (RRF) from built-in pure-Go models: no downloads, no network (`sdt context search --semantic`).
- **Agent instructions as generated artefacts** — `AGENTS.md`, per-command docs, instruction files and role profiles are generated from templates and verified against the binary (`sdt context verify`, `sdt context doctor`).
- **Wiki pipeline** — ingestion converts sources (docling / markitdown / OCR) into wiki pages with checked relations; `refs/` keeps the immutable evidence (`sdt context ingest`, `sdt context wiki lint`).
- **A developer toolbox on the side** — deterministic commands for encoding, hashing and cryptography, JWT handling, conversions, templating and network diagnostics, all pipe-friendly with machine-readable output.
- **Zero CGO** — pure Go. The three-binary release targets Linux and macOS; Windows support is limited to commands that do not require the Unix-socket agent services.

2,191 Go tests at 85% coverage (`go tool cover -func`), a security workflow (`.github/workflows/security.yml`) and golden tests pin the behaviour the gates certify.

## Installation

Release archives contain all five executables for Linux and macOS. Put `sdt`,
`sdtx`, `sdtagent` and `sdtviewer` together in a directory on `PATH`; `sdtviewer`
locates its companion `sdtagent` beside itself before searching `PATH`. Install
only `sdtx` when you need the standalone utility CLI.

Build and install from a clean source checkout (Go 1.27.4+ and Bun required):

```bash
git clone https://github.com/sandrolain/sdt
cd sdt
task build-and-install                # build and install sdt, sdtx, sdtweb, sdtkb, sdtagent, sdtviewer
```

## Documentation

- `docs/` — [project guides](docs/getting-started.md), assets and public schemas
- `context/instructions/cli.md` — curated CLI usage and examples for agents
- `context/wiki/` — curated project knowledge distilled from source material
- `AGENTS.md` — conventions for agents working on this repository
- [CONTRIBUTING.md](./CONTRIBUTING.md) — contribution guidelines

## Development

```bash
# Optional full local check (CI runs the required groups automatically):
task check

# Individual read-only checks (one product scope, excluding context/):
sh scripts/verify.sh packages
sh scripts/verify.sh fmt
sh scripts/verify.sh modules
sh scripts/verify.sh build
sh scripts/verify.sh vet
sh scripts/verify.sh lint
sh scripts/verify.sh test
sh scripts/verify.sh coverage    # consumes coverage.out from the test step
sh scripts/verify.sh vuln
cd web && bun run lint && bun run fmt:check && bun run test && bun run build
```

Coverage requires 70% per Go package by default. Existing exceptions have non-regression
floors: `cli/utils` 18.1%, `internal/acpfixture` 66.7%, `internal/feedback` 77.7%,
and `internal/figure` 77.0%. Root, `./cli` and `./agent` are entry points checked
by build, installation and version metadata checks. `internal/acpbridge/acptest`
is a test peer excluded from standalone coverage; its consumer tests remain required.
An absent package profile fails the
coverage check. Frontend coverage is measured separately; no frontend threshold
is enforced.

Local implementation work runs focused tests for the changed behavior and its
direct consumers. CI and release workflows run the complete required suite.

## Context & Knowledge

Project knowledge lives under `context/` as versioned Markdown files. The directories that matter most:

- `analysis/`, `plan/`, `tasks/` — the intent-to-execution chain
- `decisions/` — Architecture Decision Records (ADRs), append-only
- `architecture/`, `research/`, `proposals/` — living docs, investigations, RFCs
- `wiki/`, `refs/` — curated knowledge pages with checked relations, and the immutable sources behind them
- `worklog/`, `notes/`, `questions/` — append-only reports, lessons and open questions
- `instructions/`, `roles/` — generated agent instructions and role profiles
- `index.md` — generated knowledge index (entry point; `sdt context reindex`)

```mermaid
flowchart LR
    subgraph INPUT["Evidence"]
      SRC[source material<br/>docs · report · URL · PDF] --> CV[convert<br/>docling / markitdown / OCR]
    end
    CV --> REFS[refs/ — immutable sources]
    REFS --> WIKI[wiki/ — curated pages + relations]
    WIKI --> WL[wiki lint<br/>links · markers · schema]
    WIKI --> VB[viewer — graph · relations · mindmap]
    subgraph WORK["Workflow files"]
      AN[analysis/] --> PL[plan/] --> TK[tasks/] --> WL2[worklog/]
    end
    WL2 --> IDX[context/index.md · reindex]
```

Use `sdt context reindex` to regenerate the index and `sdt context lint` /
`sdt context wiki lint` to validate document structure. Full reference:
`sdt context --help`.

In your project the knowledge lives in `context/` as Markdown your `git` already versions — `git diff`, `git blame` and review work on it unchanged.

## License

[MIT License](LICENSE) — Copyright (c) 2025 Sandro Lain
