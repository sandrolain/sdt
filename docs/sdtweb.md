# sdtweb

`sdtweb` is an independently installable command for web search and Markdown
capture. It does not look for `.sdt.yaml`, a project directory or a daemon.

## Install

Release archives include `sdtweb` alongside the SDT commands. Verify the archive
against `checksums.txt`, unpack it, and put only `sdtweb` on `PATH` when the
standalone command is all you need. From a clean source checkout, use
`task build-sdtweb` to build it, `task install-sdtweb` to install only `sdtweb`,
or `task install` to install `sdt`, `sdtx` and `sdtweb` together.

## Search

Search requires an explicit ordered provider list in a config file or
`--provider`. An empty result is a successful search and does not trigger a
fallback. Fallback continues only after a provider is unavailable or returns an
error. If a requested filter is unsupported by the configured providers, the
command reports that instead of silently dropping the filter.

```sh
sdtweb search "embedded vector stores" \
  --provider searxng --endpoint http://127.0.0.1:8888 \
  --category general --engine google --time-range month

sdtweb search "Go HTML extraction" --config ./sdtweb.yml --format json
```

Supported time ranges are `day`, `month` and `year`. Structured search output
uses schema version 1 and includes the original result URL, canonical URL,
title, snippet and provider attempts. A successful search with no results exits
0 and emits an empty results array.

## Capture

Positional URLs or `--urls-file` can supply URLs. Use `-` as the file name to
read standard input. Multiple URLs and every URL-list input are individual
captures, including a one-item list. A single positional URL with `--output`
starts a recursive crawl.

```sh
sdtweb crawldown https://example.org/article
sdtweb crawldown --urls-file urls.txt --output captures/
cat urls.txt | sdtweb crawldown --urls-file - --format json
sdtweb crawldown https://example.org/ --output site/ --depth 2
sdtweb crawldown --javascript https://example.org/app
```

Without an output path, Markdown goes to stdout. `--output-file` writes one
capture, while `--output` writes one Markdown file per URL. Progress and errors
go to stderr. Structured capture receipts use schema version 1. Mixed batch
results preserve successful files and receipts, report failed entries, and exit
3. Exit 0 means every requested operation succeeded; exit 1 means none
produced a usable result or the command could not run.

Running a capture again into the same `--output` directory refreshes its pages.
Linked documents are named by the server, so they never replace different
content: an identical file is reused, otherwise a numeric suffix is added
(`report-2.pdf`). Two outputs of one run never share a page name, and a symlink
inside the output directory is never written through.

Capture uses a public-web policy by default: it accepts HTTP(S), rejects
non-public destinations, checks resolved addresses when connecting, pins the
connection to a validated address, and rechecks redirects. Recursive crawl also
supports depth, path and domain filters, robots.txt, sitemap seeding, request
delay, user agent, page limits and linked-document downloads. It applies bounded
request deadlines and response sizes. For a deliberately trusted local or
private destination, pass `--allow-private-network`; the flag applies to seeds,
discovered URLs, redirects and linked documents while continuing to reject
unsupported schemes and embedded credentials.

For client-rendered pages, opt in with `--javascript`. This mode requires a
Chrome or Chromium executable installed on the host; `sdtweb` does not download
or bundle a browser. One headless browser process is started per command
invocation and reused for URL batches, with a fresh browser context for each
URL. Browser requests pass through an embedded loopback proxy that applies the
same public-address checks and DNS pinning; `--allow-private-network` also
applies to browser subrequests. WebRTC APIs are disabled in rendered documents
because Chromium can otherwise send STUN UDP outside an HTTP proxy; QUIC is
disabled as well. Sites that require WebRTC cannot use that feature in this
mode. JavaScript rendering supports single-page and batch capture, not
recursive crawls or `--download-docs`.

## Configuration

The config file is selected explicitly with `--config` or `SDTWEB_CONFIG`; no
implicit file in the current directory is loaded. It contains provider order,
endpoints, credential variable names and non-secret defaults, never credential
values:

```yaml
providers:
  - name: searxng
    endpoint: http://127.0.0.1:8888
  - name: tavily
    api_key_env: TAVILY_API_KEY
timeout_seconds: 30
result_limit: 10
language: en
categories: [general]
engines: [google]
time_range: month
```

For non-secret options, precedence is command-line flags, `SDTWEB_*`
environment variables, the explicit config file, then defaults. Provider order
uses `--provider`, `SDTWEB_PROVIDERS`, then the config list. An endpoint override
uses `--endpoint`, `SDTWEB_ENDPOINT`, then the matching provider entry. API keys
are read only from the named environment variables (or a provider's standard
environment variable); the config parser rejects literal key fields. SearXNG
must be configured explicitly. Firecrawl, Tavily and Exa use their provider
defaults unless an endpoint override is supplied.

## Output and progress

`--format` accepts `text`, `json` or `yaml`. `--progress` accepts `auto`,
`human`, `json` or `none`; progress is written only to stderr and ends with an
`sdt-done` line when enabled. `--quiet` suppresses automatic progress.
