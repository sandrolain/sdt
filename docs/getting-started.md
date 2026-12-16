# First project with SDT

## Install and initialize

Install the matching Linux or macOS archive and `checksums.txt` from the
[latest release](https://github.com/sandrolain/sdt/releases/latest). Calculate the
archive's SHA-256 (`shasum -a 256 <archive>` on macOS, `sha256sum <archive>` on Linux)
and compare it with the matching filename in `checksums.txt`. Then unpack it and put
`sdt`, `sdtx`, `sdtkb`, `sdtagent` and `sdtviewer` together in a directory on `PATH`. The
archive also contains `sdtweb`, which can be installed and used by itself outside a
project; see the [standalone utility CLI guide](sdtx.md) and
[standalone web CLI guide](sdtweb.md) and [knowledge CLI guide](sdtkb.md).

To build and install from source, install Go 1.27.4 or later, Bun and Task (go-task).
Start from a clean checkout: the versioned install refuses a dirty working tree, so
commit or stash local changes first. This also installs `sdtx` and `sdtweb`
independently of project configuration.

```sh
git clone https://github.com/sandrolain/sdt
cd sdt
task build-and-install
cd your-project
sdt init --project my-project --group my-project --yes
```

The setup creates `.sdt.yaml`, `AGENTS.md`, and the `context/` directory. Review the
generated instructions before using them with an agent. Go is not required when using
an installed release. Confirm the project commands are on `PATH` with `sdt version`,
`sdtagent version` and `sdtviewer --version`. Confirm the standalone commands with
`sdtx version` and `sdtweb --version`.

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

The `sdt` CLI manages project documents and the corpus. `sdtviewer` serves the corpus locally in your browser, while `sdtagent` owns direct ACP sessions and delegated task execution. From the project root or a nested directory, start the viewer with:

```sh
sdtviewer serve --open
```

From another directory, select the project explicitly:

```sh
sdtviewer serve --root /path/to/your-project --open
```

The viewer binds to loopback by default. Configure the ACP command under
`agent.command` in `.sdt.yaml` to use the chat panel. An authorized state read may
start the `sdtagent` task broker; it does not start the provider. The provider starts
only when you activate it in the chat panel. Project discovery walks upward to the
nearest `.sdt.yaml`, stops at a nested `.git` boundary, and resolves symlinks before
deriving the project root.

After changing delegated ACP declarations in `.sdt.yaml`, activate them with `sdtagent task broker reload`. The broker stores an active revision and digest; editing the file does not reload the active configuration automatically.

## Troubleshoot setup

- **The shell cannot find one of the commands.** Add the release directory or Go install directory to `PATH`. The source task installs all three executables to `$(go env GOPATH)/bin`.
- **SDT cannot find the project configuration.** Run the command from the project root or one of its subdirectories. Check that `.sdt.yaml` exists at the root.
- **Lint reports a broken source or link.** Pass corpus references such as `analysis/example.md` to `--source`. When using the output of `context new`, strip the leading `context/` as shown above.
- **The viewer shows the wrong corpus.** Pass the directory containing `.sdt.yaml` to `--root`.

Use `sdt context docs` to generate the full command reference under `context/sdtdocs/`.
