# The standalone utility CLI

`sdtx` provides general-purpose utilities inside an SDT project. Every
operational command resolves the nearest `.sdt.yaml`; bootstrap and informational
commands remain available outside a project. `sdtx` does not load corpus data.
The release archive includes it alongside `sdt`, `sdtweb`, `sdtkb`, `sdtagent` and
`sdtviewer`. To install only this executable from a tagged release:

```bash
go install github.com/sandrolain/sdt/cmd/sdtx@latest
```

## Command migration

The table lists command transfers and parallel filesystem variants. For a
transferred command, existing scripts must use the new executable and the old
`sdt` path is no longer registered. Filesystem rows are available in both
executables, with the SDT form retaining project and corpus behavior.

| Previous path | Replacement |
|---|---|
| `sdt sha1`, `sdt sha256`, `sdt sha384`, `sdt sha512`, `sdt md5` | same path under `sdtx` |
| `sdt q get`, `sdt q set`, `sdt q del` | same path under `sdtx` |
| `sdt time` / `sdt tm`, `unix`, `iso`, `http` | same path under `sdtx` |
| `sdt color contrast` | `sdtx color contrast` |
| `sdt url encode`, `formencode`, `decode` | same path under `sdtx` |
| `sdt uid v4`, `v7`, `nano`, `ks` | same path under `sdtx` |
| `sdt string uppercase`, `lowercase`, `titlecase`, `escape`, `unescape`, `replacespace`, `count` | same path under `sdtx` |
| `sdt image inspect`, `sdt image diff` | same path under `sdtx` |
| `sdt parallel` | `sdtx parallel` |
| `sdt http` / `request` / `req` | same path and aliases under `sdtx` |
| `sdt ipinfo` / `ip` | same path and alias under `sdtx` |
| `sdt cert inspect`, `sdt cert expiry` | same paths under `sdtx` |
| `sdt dns` | `sdtx dns` |
| `sdt port` | `sdtx port` |
| `sdt b32`, `sdt b32 dec` | same path under `sdtx` |
| `sdt b64`, `sdt b64 dec`, `sdt b64url`, `sdt b64url dec` | same path under `sdtx` |
| `sdt bytes`, `sdt bytes dec`, `sdt hex`, `sdt hex dec` | same path under `sdtx` |
| `sdt html encode` (`enc`), `sdt html decode` (`dec`) | same paths and aliases under `sdtx` |
| `sdt conv` | `sdtx conv` |
| `sdt extract` | `sdtx extract` |
| `sdt json pretty`, `sdt json minify`, `sdt json valid` | same paths under `sdtx` |
| `sdt regexp` (`re`), `sdt regexp replace` | same paths and alias under `sdtx` |
| `sdt gzip` (`gz`), `sdt gunzip` (`guz`) | same paths and aliases under `sdtx` |
| `sdt bcrypt`, `sdt bcrypt verify` (`check`, `compare`) | same paths and aliases under `sdtx` |
| `sdt hmac`, `sdt jwt parse|claims|valid` | same paths under `sdtx` |
| `sdt keypair` (`kp`), `sdt password` (`pwd`) | same paths and aliases under `sdtx` |
| `sdt sign`, `sdt verify` | same paths under `sdtx` |
| `sdt totp code|verify|uri|image` | same paths under `sdtx` |
| `sdt qrcode` (`qr`), `sdt qrcode read` | same paths and alias under `sdtx` |
| `sdt vman` (`v`) and its version component aliases | same paths and aliases under `sdtx` |
| `sdt template`, `sdt template validate` | same paths under `sdtx` |
| `sdt tokens`, `sdt truncate` | same paths under `sdtx` |
| `sdt env parse|get|set|merge` | same paths under `sdtx` |
| `sdt diff <a> <b>` | `sdtx diff <a> <b>`; `sdt repo diff` remains in `sdt` |
| `sdt read`, `write`, `edit`, `find`, `grep`, `ls` | same filesystem operations under `sdtx`; SDT keeps its project-aware variants |

Subcommand aliases and command flags are unchanged for migrated command families.
Project and knowledge commands, including `sdt repo` and `sdt context`, remain
under `sdt`. `sdtx census` reads normalized JSONL and supported agent transcript
events, filters by project, and reports incomplete or unsupported records. Use
`--workspace` with Copilot CLI extracts when the event stream lacks a command
working directory.

`parallel`, `http` and `ipinfo`
(including their aliases) load the nearest `.env` from the working directory
upward; existing environment values win, and `--no-env` disables that load.
Other `sdtx` commands do not read `.env`. Its `schema` command and Cobra shell
completion describe the standalone command tree.
