#!/usr/bin/env bash
set -euo pipefail

repo_root=$(git rev-parse --show-toplevel)
check="$repo_root/scripts/check-capture-paths.sh"
mkdir -p "$repo_root/context/.tmp"
fixture_root=$(mktemp -d "$repo_root/context/.tmp/check-capture-paths-test.XXXXXX")
fixture="$fixture_root/history"
root_fixture="$fixture_root/root-commit"
mkdir -p "$fixture" "$root_fixture"
trap 'rm -rf "$fixture_root"' EXIT

git -C "$fixture" init -q
git -C "$fixture" config user.name "SDT check"
git -C "$fixture" config user.email "sdt-check@example.invalid"
printf 'context/.tmp/\ncontext/.trash/\n' > "$fixture/.gitignore"
printf 'ordinary\n' > "$fixture/README.md"
git -C "$fixture" add .
git -C "$fixture" commit -qm baseline

printf 'ordinary change\n' > "$fixture/README.md"
printf 'new ordinary file\n' > "$fixture/ordinary.txt"
git -C "$fixture" add README.md
git -C "$fixture" add ordinary.txt
(cd "$fixture" && "$check" staged)

mkdir -p "$fixture/context/.tmp"
printf 'forced payload\n' > "$fixture/context/.tmp/forced.bin"
git -C "$fixture" add -f context/.tmp/forced.bin
if (cd "$fixture" && "$check" staged); then
  echo 'FAIL: staged check accepted a force-added protected path' >&2
  exit 1
fi
git -C "$fixture" reset -q

mkdir -p "$fixture/context/.trash"
printf 'old payload\n' > "$fixture/context/.trash/old.bin"
git -C "$fixture" add -f context/.trash/old.bin
git -C "$fixture" commit -qm 'track an existing protected file'
git -C "$fixture" rm -q context/.trash/old.bin
(cd "$fixture" && "$check" staged)
git -C "$fixture" commit -qm 'remove the existing protected file'

base=$(git -C "$fixture" rev-parse HEAD)
mkdir -p "$fixture/context/.tmp"
printf 'committed payload\n' > "$fixture/context/.tmp/committed.bin"
git -C "$fixture" add -f context/.tmp/committed.bin
git -C "$fixture" commit -qm 'add a protected path'
if (cd "$fixture" && "$check" committed "$base"); then
  echo 'FAIL: committed check accepted an introduced protected path' >&2
  exit 1
fi

removal_base=$(git -C "$fixture" rev-parse HEAD)
git -C "$fixture" rm -q context/.tmp/committed.bin
git -C "$fixture" commit -qm 'remove a protected path'
(cd "$fixture" && "$check" committed "$removal_base")

git -C "$root_fixture" init -q
git -C "$root_fixture" config user.name "SDT check"
git -C "$root_fixture" config user.email "sdt-check@example.invalid"
mkdir -p "$root_fixture/context/.tmp"
printf 'root payload\n' > "$root_fixture/context/.tmp/root.bin"
git -C "$root_fixture" add -f context/.tmp/root.bin
git -C "$root_fixture" commit -qm 'root commit with a protected path'
root_commit=$(git -C "$root_fixture" rev-parse HEAD)
if (cd "$root_fixture" && "$check" committed "$root_commit"); then
  echo 'FAIL: committed check accepted a protected path in the root commit' >&2
  exit 1
fi
echo 'PASS: staged and committed protected-path cases'
