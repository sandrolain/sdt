#!/usr/bin/env bash
set -eo pipefail

usage() {
  echo "Usage: $0 staged | committed <base-ref>" >&2
  exit 2
}

[[ $# -ge 1 ]] || usage
git rev-parse --show-toplevel >/dev/null
mode=$1
case "$mode" in
  staged)
    [[ $# -eq 1 ]] || usage
    paths=()
    while IFS= read -r -d '' path; do paths+=("$path"); done < <(git diff --cached --no-renames --name-only --diff-filter=A -z)
    ;;
  committed)
    [[ $# -eq 2 ]] || usage
    git rev-parse --verify "$2^{commit}" >/dev/null
    paths=()
    head_commit=$(git rev-parse HEAD)
    head_line=$(git rev-list --parents -n 1 HEAD)
    if [[ "$head_line" == "$head_commit" ]]; then
      while IFS= read -r -d '' path; do paths+=("$path"); done < <(git diff-tree --no-commit-id --name-only --diff-filter=A --root -r -z HEAD)
    else
      while IFS= read -r -d '' path; do paths+=("$path"); done < <(git diff --no-renames --name-only --diff-filter=A -z "$2...HEAD")
    fi
    ;;
  *) usage ;;
esac

violations=()
for path in "${paths[@]}"; do
  case "$path" in
    context/.tmp/*|context/.trash/*) violations+=("$path") ;;
  esac
done

if ((${#violations[@]})); then
  printf 'Protected capture paths were added:\n' >&2
  printf '  %s\n' "${violations[@]}" >&2
  echo 'Keep disposable payloads out of commits; cite the remote source or source identity.' >&2
  exit 1
fi
