#!/usr/bin/env bash
# Usage: retro.sh <out-dir> <slug>...
#        retro.sh <out-dir> --from <file>
# Reads the records and the Claude Code transcripts of the named landed runs and writes the retro figures to <out-dir>.
# With --from the runs are those <file> lists, one per line of the form "- `<slug>`, landed <time>"; other lines are skipped.
#   sessions.jsonl  one object per session and fork: slug session kind title row model cost
#                   turns calls lookup_turns serial_saved refusals gate_runs gate_fails
#   refusals.jsonl  one object per refused call: slug session kind turn tool refusal
#   rows.jsonl      one object per recipe row a run went through: slug idx producer outcome
#                   gate_attempts verify_runs verify_reworks routed_to
#   facts.jsonl     one object per review round cell: slug perch round column value
#   keys.jsonl      one object per ledger key that recurred across a perch's rounds: slug perch key rounds
#   missing.jsonl   one object per record a run lacks or that could not be read: slug what, and session for a transcript
#   usage.jsonl     one object per usage record of a session: slug session row role model cost
#   runs.jsonl      one object per run, the sums runs.jq makes of the files above: slug sessions forks turns cost
#                   unpriced refusals serial_saved gate_runs gate_fails verify_runs verify_reworks gate_fixers rounds perches
#   figures.md      the tables figures.jq renders from the files above; a long table is cut and names the file with the rest
# A run's records are read at its newest archive tag, under the shallowest _lym directory of its tree;
# its transcripts from its worktree's directory under every transcript root, merged.
# When the usage records, the shed status or the review facts of a run cannot be read,
# none of that kind enters the tables, and the run's other records and transcripts are still read.
# A transcript found under several roots is read once, as its most recently written copy.
# The transcript layout is Claude Code's:
# a run on another agent engine has no such transcript and is listed in missing.jsonl.
# A session's row, model and cost come from the run's usage record of that session.
# For a fork row and model are empty and cost is null;
# cost is also null for a session with no usage record or whose record holds no price.
# Prints the number of runs and sessions read and the seconds it took.
# Exits 1 when no named run has a transcript, with the files written from the records alone.
# Environment: PROJECTS names the transcript roots, separated by colons
# (default ~/.claude/projects and the projects directory of every numbered account, ~/.claude-account<n>);
# HUB the directory holding the runs' worktrees (default: the parent of the prime worktree);
# RECORDS the records repository holding the archive tags (default: the prime worktree's path with -weft appended);
# JOBS how many runs are read at once (default: half the processors).
# Needs bash 4.3 or later, jq, awk and git; writes only under <out-dir>.
set -euo pipefail
# The records' paths, relative to the records directory of an archive tag.
USAGE_DIR=usage
SHED_DIR=shed
REVIEWS_DIR=reviews
# The files each run is read into, and which are then joined over the runs.
TABLES=(sessions refusals rows facts keys missing usage)
if [ $# -lt 2 ] || { [ "$2" = --from ] && [ $# -ne 3 ]; }; then
  echo "usage: retro.sh <out-dir> <slug>... | retro.sh <out-dir> --from <file>" >&2
  exit 2
fi
out=$1
shift
if [ "$1" = --from ]; then
  if [ ! -r "$2" ]; then
    echo "retro.sh: cannot read the list of runs $2" >&2
    exit 2
  fi
  mapfile -t slugs < <(sed -n 's/^- `\([^`]*\)`, landed [0-9].*$/\1/p' "$2" | awk '!seen[$0]++')
  if [ ${#slugs[@]} -eq 0 ]; then
    echo "retro.sh: $2 lists no run: expected lines of the form \"- \`<slug>\`, landed <time>\"" >&2
    exit 2
  fi
else
  slugs=("$@")
fi
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
if [ -n "${PROJECTS:-}" ]; then
  IFS=: read -r -a roots <<< "$PROJECTS"
else
  roots=("$HOME/.claude/projects" "$HOME"/.claude-account[0-9]*/projects)
fi
if [ -z "${HUB:-}" ] || [ -z "${RECORDS:-}" ]; then
  prime=$(git -C "$here" worktree list --porcelain | awk 'NR == 1 { print $2 }')
fi
hub=${HUB:-$(dirname "$prime")}
records=${RECORDS:-$prime-weft}
jobs=${JOBS:-$((($(getconf _NPROCESSORS_ONLN) + 1) / 2))}

mkdir -p "$out"
parts=$(mktemp -d "$out/parts.XXXXXX")
trap 'rm -rf "$parts"' EXIT

# encode turns a worktree path into the name of its directory under the transcript root.
encode() { printf '%s' "$1" | sed 's/[^A-Za-z0-9]/-/g'; }

# transcript_files prints the transcripts of a worktree, each session before its forks:
# the path relative to the worktree's transcript directory, a tab and the path of the newest copy.
transcript_files() { # worktree
  local name root file relative newest
  name=$(encode "$1")
  for root in "${roots[@]}"; do
    for file in "$root/$name"/*.jsonl "$root/$name"/*/subagents/*.jsonl; do
      if [ -e "$file" ]; then printf '%s\n' "${file#"$root/$name/"}"; fi
    done
  done | LC_ALL=C sort -u |
    while IFS= read -r relative; do
      newest=
      for root in "${roots[@]}"; do
        file=$root/$name/$relative
        if [ -e "$file" ] && { [ -z "$newest" ] || [ "$file" -nt "$newest" ]; }; then newest=$file; fi
      done
      printf '%s\t%s\n' "$relative" "$newest"
    done
}

# missing records that a run lacks a record, or that the transcript of one of its sessions could not be read.
missing() { # part slug what [session]
  jq -cn --arg slug "$2" --arg what "$3" --arg session "${4:-}" \
    '{slug: $slug, what: $what} + if $session == "" then {} else {session: $session} end' >> "$1/missing.jsonl"
}

# read_records writes what a run's archive tag holds to the tables of the run's part.
read_records() { # part slug tag
  local part=$1 slug=$2 tag=$3 lym_dir status path perch
  # core.quotePath=false keeps git from quoting a path with a non-ASCII character.
  lym_dir=$(git -C "$records" -c core.quotePath=false ls-tree -r -d --name-only "$tag" |
    awk -F/ '$NF == "_lym" && (!depth || NF < depth) { depth = NF; dir = $0 } END { print (dir == "" ? "_lym" : dir) }')
  if ! git -C "$records" -c core.quotePath=false ls-tree -r --name-only "$tag" -- "$lym_dir/$USAGE_DIR" |
    { grep -E '/session-[^/]*\.json$' || true; } |
    while IFS= read -r path; do printf '%s\0' "$tag:$path"; done | xargs -0 -r git -C "$records" show |
    jq -c --arg slug "$slug" '{slug: $slug, session: .session_id, row: (.row // ""), role: (.role // ""), model: (.model // ""), cost: .cost_usd}' \
      >> "$part/usage.jsonl"; then
    : > "$part/usage.jsonl"
    missing "$part" "$slug" "readable usage record"
  elif [ ! -s "$part/usage.jsonl" ]; then
    missing "$part" "$slug" "usage record"
  fi
  if status=$(git -C "$records" show "$tag:$lym_dir/$SHED_DIR/$slug/status.json" 2>/dev/null); then
    if ! jq -c --arg slug "$slug" '
      [.history[]? | select(.at != null)] | to_entries[] | .key as $i | .value as $r
      | {slug: $slug, idx: $i, producer: $r.producer, outcome: $r.outcome, gate_attempts: ($r.gate_attempts // 0),
         verify_runs: ([$r.gate_spans[]? | select(.gate == "verify" and .kind == "gate")] | length),
         verify_reworks: ([$r.gate_spans[]? | select(.gate == "verify" and .kind == "rework")] | length),
         routed_to: ($r.routed_to // "")}' <<< "$status" >> "$part/rows.jsonl"; then
      : > "$part/rows.jsonl"
      missing "$part" "$slug" "readable shed status"
    fi
  else
    missing "$part" "$slug" "shed status"
  fi
  # A facts file lists every round up to its own, so the newest file of a perch holds them all.
  # errexit is off inside an if condition, so the loop over the perches exits on its own failure.
  if ! git -C "$records" -c core.quotePath=false ls-tree -r --name-only "$tag" -- "$lym_dir/$REVIEWS_DIR" | { grep -E '/round-[0-9]+-facts\.md$' || true; } |
    awk -F/ '{ dir = $0; sub(/\/[^\/]*$/, "", dir); n = $NF; gsub(/[^0-9]/, "", n); if (n + 0 >= best[dir] + 0) { best[dir] = n; path[dir] = $0 } } END { for (dir in path) print path[dir] }' |
    while read -r path; do
      perch=$(basename "$(dirname "$path")")
      git -C "$records" show "$tag:$path" | awk -f "$here/facts.awk" |
        jq -cR --arg slug "$slug" --arg perch "$perch" '
          split("\t") as $f
          | if $f[0] == "F" then {slug: $slug, perch: $perch, round: ($f[1] | tonumber), column: $f[2], value: $f[3]}
            else {slug: $slug, perch: $perch, key: $f[1], rounds: $f[2]} end' |
        while IFS= read -r line; do
          if [[ $line == *'"key":'* ]]; then printf '%s\n' "$line" >> "$part/keys.jsonl"; else printf '%s\n' "$line" >> "$part/facts.jsonl"; fi
        done || exit 1
    done; then
    : > "$part/facts.jsonl"
    : > "$part/keys.jsonl"
    missing "$part" "$slug" "readable review facts"
  fi
}

# read_transcripts writes the sessions and refused calls of a run's transcripts to the tables of the run's part.
read_transcripts() { # part slug
  local part=$1 slug=$2 files relative file session kind
  files=$(transcript_files "$hub/$slug")
  if [ -z "$files" ]; then
    missing "$part" "$slug" "transcript (Claude Code layout)"
    return
  fi
  while IFS=$'\t' read -r relative file; do
    kind=main
    if [[ $relative == */subagents/* ]]; then kind=fork; fi
    session=$(basename "$file" .jsonl)
    if ! jq -cs -f "$here/transcript.jq" --arg slug "$slug" --arg session "$session" --arg kind "$kind" \
      --slurpfile usage "$part/usage.jsonl" "$file" >> "$part/transcripts.jsonl"; then
      missing "$part" "$slug" "readable transcript" "$session"
    fi
  done <<< "$files"
  jq -c 'select(has("turns"))' "$part/transcripts.jsonl" >> "$part/sessions.jsonl"
  jq -c 'select(has("refusal"))' "$part/transcripts.jsonl" >> "$part/refusals.jsonl"
}

# read_run writes one run's tables to its part, and the file "read" there once all of them are whole.
read_run() { # part slug
  local part=$1 slug=$2 tag
  tag=$(git -C "$records" for-each-ref --count=1 --sort=-creatordate --format='%(refname:short)' "refs/tags/archive/$slug/")
  if [ -z "$tag" ]; then
    missing "$part" "$slug" "archive tag"
  else
    read_records "$part" "$slug" "$tag"
  fi
  read_transcripts "$part" "$slug"
  : > "$part/read"
}

active=0
for i in "${!slugs[@]}"; do
  part=$parts/$(printf '%06d' "$i")
  mkdir "$part"
  for name in "${TABLES[@]}"; do : > "$part/$name.jsonl"; done
  if [ "$active" -ge "$jobs" ]; then
    # A run whose reading failed left no "read" file, which the loop below reports.
    wait -n || true
    active=$((active - 1))
  fi
  read_run "$part" "${slugs[$i]}" &
  active=$((active + 1))
done
wait
for i in "${!slugs[@]}"; do
  part=$parts/$(printf '%06d' "$i")
  if [ ! -e "$part/read" ]; then missing "$part" "${slugs[$i]}" "complete reading, since a command failed on its records"; fi
done
for name in "${TABLES[@]}"; do
  cat "$parts"/*/"$name.jsonl" > "$out/$name.jsonl"
done

jq -cn -f "$here/runs.jq" \
  --slurpfile sessions "$out/sessions.jsonl" --slurpfile rows "$out/rows.jsonl" \
  --slurpfile facts "$out/facts.jsonl" --slurpfile usage "$out/usage.jsonl" > "$out/runs.jsonl"
jq -rn -f "$here/figures.jq" \
  --slurpfile runs "$out/runs.jsonl" --slurpfile sessions "$out/sessions.jsonl" --slurpfile refusals "$out/refusals.jsonl" \
  --slurpfile facts "$out/facts.jsonl" --slurpfile keys "$out/keys.jsonl" --slurpfile missing "$out/missing.jsonl" > "$out/figures.md"
echo "retro.sh: read ${#slugs[@]} runs with $(wc -l < "$out/sessions.jsonl") sessions and forks in $SECONDS seconds"

if [ ! -s "$out/sessions.jsonl" ]; then
  echo "retro.sh: no named run has a transcript under: ${roots[*]}" >&2
  echo "retro.sh: check the run names and HUB, or name other transcript roots in PROJECTS" >&2
  exit 1
fi
