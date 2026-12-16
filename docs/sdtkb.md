# The standalone knowledge CLI

`sdtkb` is a separately installable executable for knowledge work inside an
existing SDT project. Every command resolves the same nearest `.sdt.yaml` and
uses the existing `context/` corpus, search index and research run area. It does
not initialize a second project or migrate corpus data.

Build with `task build-sdtkb`; install only this executable with
`task install-sdtkb`, or install it with the SDT suite using
`task build-and-install`. Release archives include `sdtkb` alongside the other
SDT executables. Verify it with `sdtkb version`.

## Command inventory

| Knowledge CLI path | Existing SDT path |
|---|---|
| `sdtkb context wiki …` | `sdt context wiki …` |
| `sdtkb context ingest …` | `sdt context ingest …` |
| `sdtkb chunk search …` | `sdt chunk search …` |
| `sdtkb learn …` | `sdt learn …` |
| `sdtkb material …` | `sdt material …` |
| `sdtkb research …` | `sdt research …` |
| `sdtkb search <query>` | No previous equivalent; knowledge kinds are the default scope |

The full `research` tree is available from both executables, including
`init`, `inspect`, `search`, `fetch`, `verify`, `synthesize`, `resume`,
`archive` and `populate-wiki`. Wiki population remains explicit. `sdt context
search` keeps its existing corpus-wide default; `sdtkb search` defaults to wiki,
source and learning document kinds and accepts the same filters and output
formats.

The legacy SDT paths remain available and use the same command handlers. Existing
scripts can migrate one command at a time; they continue to work when only `sdt`
is installed. Both executables preserve the existing output formats, flags,
exit codes and file mutations for shared commands.

## Project resolution

Run `sdtkb` from the project root or any nested directory. It walks upward to
`.sdt.yaml`, as the corresponding SDT command does. Outside a configured project,
project commands report the same missing-project error. Initialization remains
owned by `sdt init`.
