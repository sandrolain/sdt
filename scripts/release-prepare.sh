#!/bin/sh
set -eu

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$repo_root/web"
bun install --frozen-lockfile
bun run build

cd "$repo_root"
rm -rf viewer/dist
mkdir -p viewer/dist
cp -R web/dist/. viewer/dist/
touch viewer/dist/.gitkeep
