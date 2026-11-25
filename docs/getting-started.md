# First project with SDT

## Install and initialize

Install SDT with Go 1.27 or later. Run the setup from the directory you want to manage.

```sh
go install github.com/sandrolain/sdt@latest
cd your-project
sdt agent init --project my-project --group my-project --yes
```

The setup creates `.sdt.yaml`, `AGENTS.md`, and the `context/` directory. Review the generated instructions before using them with an agent.

## Record and deliver a change

Start an analysis with a specific question. Review the evidence and agree on a course of action before creating the plan.

```sh
analysis=$(sdt context new --type analysis --title "Evaluate project setup" \
  --category improvement --summary "Check the prerequisites for a new project.")
sdt context list --type analysis
# After reviewing and agreeing on the analysis:
plan=$(sdt context new --type plan --title "Record project setup" \
  --source "${analysis#context/}" --summary "Record and validate the project setup.")
```

Write the steps and acceptance criteria in the plan. Run the checks the plan calls for and record their results. Once the work is ready and closure is agreed, run:

```sh
sdt context lint
sdt context close "$plan"
```

## Browse the project

The CLI manages the project files. The optional viewer serves the corpus locally in your browser. If you have the SDT source checkout and Bun, build the viewer from that checkout with `task build-viewer`. Then run it with the project root:

```sh
/path/to/sdt/bin/sdtviewer serve --root /path/to/your-project --open
```

The viewer binds to loopback by default. Install or configure an ACP agent separately if you want to use the chat panel.

## Troubleshoot setup

- **The shell cannot find `sdt`.** Add the Go install directory to `PATH`. Go uses `GOBIN` when set and otherwise uses `$(go env GOPATH)/bin`.
- **SDT cannot find the project configuration.** Run the command from the project root or one of its subdirectories. Check that `.sdt.yaml` exists at the root.
- **Lint reports a broken source or link.** Pass corpus references such as `analysis/example.md` to `--source`. When using the output of `context new`, strip the leading `context/` as shown above.
- **The viewer shows the wrong corpus.** Pass the directory containing `.sdt.yaml` to `--root`.

Use `sdt context docs` to generate the full command reference under `context/sdtdocs/`.
