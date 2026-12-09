#!/usr/bin/env bash
# Usage: unpack-runs.sh <records-repo> <out-dir>
# Unpacks the review and discussion records of each archive tag in runs.txt into <out-dir>/<slug>,
# the layout judge-brief.md describes.
set -euo pipefail
records=$1
out=$2
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
while read -r tag; do
  slug=$(echo "$tag" | cut -d/ -f2)
  mkdir -p "$out/$slug"
  paths=$(git -C "$records" ls-tree -d --name-only "$tag" _lym/reviews _lym/discussion _lym/plan _lym/shed _lym/kept | tr '\n' ' ')
  # shellcheck disable=SC2086
  git -C "$records" archive "$tag" $paths | tar -x -C "$out/$slug"
done < "$here/runs.txt"
