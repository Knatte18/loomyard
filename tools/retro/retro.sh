#!/usr/bin/env bash
# Usage: retro.sh <out-dir> <slug>...
# Reads the records and the Claude Code transcripts of the named landed runs and writes the retro figures to <out-dir>:
#   sessions.jsonl  one object per session and fork: slug session kind title row model cost
#                   turns calls lookup_turns serial_saved refusals gate_runs gate_fails
#   refusals.jsonl  one object per refused call: slug session kind turn tool refusal
#   rows.jsonl      one object per recipe row a run went through: slug idx producer outcome
#                   gate_attempts verify_runs verify_reworks routed_to
#   facts.jsonl     one object per review round cell: slug perch round column value
#   keys.jsonl      one object per ledger key that recurred across a perch's rounds: slug perch key rounds
#   missing.jsonl   one object per run with no archive tag or no transcript: slug what
#   usage.jsonl     one object per usage record of a session: slug session row role model cost
#   figures.md      the tables figures.jq renders from the files above
# A run's records are read at its newest archive tag, under the shallowest _lym directory of its tree;
# its transcripts from its worktree's directory under every transcript root, merged.
# A transcript found under several roots is read once, as its most recently written copy.
# The transcript layout is Claude Code's:
# a run on another agent engine has no such transcript and is listed in missing.jsonl.
# A session's row, model and cost come from the run's usage record of that session.
# For a fork row and model are empty and cost is null;
# cost is also null for a session with no usage record or whose record holds no price.
# Exits 1 when no named run has a transcript, with the files written from the records alone.
# Environment: PROJECTS names the transcript roots, separated by colons
# (default ~/.claude/projects and the projects directory of every numbered account, ~/.claude-account<n>);
# HUB the directory holding the runs' worktrees (default: the parent of the prime worktree);
# RECORDS the records repository holding the archive tags (default: the prime worktree's path with -weft appended).
# Needs bash, jq, awk and git; writes only under <out-dir>.
set -euo pipefail
# The records' paths, relative to the records directory of an archive tag.
USAGE_DIR=usage
SHED_DIR=shed
REVIEWS_DIR=reviews
if [ $# -lt 2 ]; then
  echo "usage: retro.sh <out-dir> <slug>..." >&2
  exit 2
fi
out=$1
shift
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

mkdir -p "$out"
for name in sessions refusals rows facts keys missing usage; do
  : > "$out/$name.jsonl"
done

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

# transcript appends the rows of one transcript file to sessions.jsonl and refusals.jsonl.
transcript() { # file slug session kind
  local file=$1 slug=$2 session=$3 kind=$4
  jq -rs -f "$here/transcript.jq" "$file" |
    jq -cR --arg slug "$slug" --arg session "$session" --arg kind "$kind" --slurpfile usage "$out/usage.jsonl" '
      split("\t") as $f
      | ([$usage[] | select(.session == $session)] | first // {}) as $u
      | if $f[0] == "S" then
          {slug: $slug, session: $session, kind: $kind, title: $f[1], row: ($u.row // ""), model: ($u.model // ""), cost: $u.cost,
           turns: ($f[2] | tonumber), calls: ($f[3] | tonumber), lookup_turns: ($f[4] | tonumber), serial_saved: ($f[5] | tonumber),
           refusals: ($f[6] | tonumber), gate_runs: ($f[7] | tonumber), gate_fails: ($f[8] | tonumber)}
        else
          {slug: $slug, session: $session, kind: $kind, turn: ($f[1] | tonumber), tool: $f[2], refusal: $f[3]}
        end' |
    while IFS= read -r line; do
      if [[ $line == *'"refusal":'* ]]; then printf '%s\n' "$line" >> "$out/refusals.jsonl"; else printf '%s\n' "$line" >> "$out/sessions.jsonl"; fi
    done
}

for slug in "$@"; do
  tag=$(git -C "$records" for-each-ref --sort=-creatordate --format='%(refname:short)' "refs/tags/archive/$slug/" | head -n 1)
  if [ -z "$tag" ]; then
    jq -cn --arg slug "$slug" '{slug: $slug, what: "archive tag"}' >> "$out/missing.jsonl"
  else
    # core.quotePath=false keeps git from quoting a path with a non-ASCII character.
    lym_dir=$(git -C "$records" -c core.quotePath=false ls-tree -r -d --name-only "$tag" |
      awk -F/ '$NF == "_lym" && (!depth || NF < depth) { depth = NF; dir = $0 } END { print (dir == "" ? "_lym" : dir) }')
    git -C "$records" -c core.quotePath=false ls-tree -r --name-only "$tag" -- "$lym_dir/$USAGE_DIR" |
      { grep -E '/session-[^/]*\.json$' || true; } |
      while IFS= read -r path; do printf '%s\0' "$tag:$path"; done | xargs -0 -r git -C "$records" show |
      jq -c --arg slug "$slug" '{slug: $slug, session: .session_id, row: (.row // ""), role: (.role // ""), model: (.model // ""), cost: .cost_usd}' \
        >> "$out/usage.jsonl"
    if status=$(git -C "$records" show "$tag:$lym_dir/$SHED_DIR/$slug/status.json" 2>/dev/null); then
      jq -c --arg slug "$slug" '
        [.history[]? | select(.at != null)] | to_entries[] | .key as $i | .value as $r
        | {slug: $slug, idx: $i, producer: $r.producer, outcome: $r.outcome, gate_attempts: ($r.gate_attempts // 0),
           verify_runs: ([$r.gate_spans[]? | select(.gate == "verify" and .kind == "gate")] | length),
           verify_reworks: ([$r.gate_spans[]? | select(.gate == "verify" and .kind == "rework")] | length),
           routed_to: ($r.routed_to // "")}' <<< "$status" >> "$out/rows.jsonl"
    fi
    # A facts file lists every round up to its own, so the newest file of a perch holds them all.
    git -C "$records" -c core.quotePath=false ls-tree -r --name-only "$tag" -- "$lym_dir/$REVIEWS_DIR" | { grep -E '/round-[0-9]+-facts\.md$' || true; } |
      awk -F/ '{ dir = $0; sub(/\/[^\/]*$/, "", dir); n = $NF; gsub(/[^0-9]/, "", n); if (n + 0 >= best[dir] + 0) { best[dir] = n; path[dir] = $0 } } END { for (dir in path) print path[dir] }' |
      while read -r path; do
        perch=$(basename "$(dirname "$path")")
        git -C "$records" show "$tag:$path" | awk -f "$here/facts.awk" |
          jq -cR --arg slug "$slug" --arg perch "$perch" '
            split("\t") as $f
            | if $f[0] == "F" then {slug: $slug, perch: $perch, round: ($f[1] | tonumber), column: $f[2], value: $f[3]}
              else {slug: $slug, perch: $perch, key: $f[1], rounds: $f[2]} end' |
          while IFS= read -r line; do
            if [[ $line == *'"key":'* ]]; then printf '%s\n' "$line" >> "$out/keys.jsonl"; else printf '%s\n' "$line" >> "$out/facts.jsonl"; fi
          done
      done
  fi

  files=$(transcript_files "$hub/$slug")
  if [ -z "$files" ]; then
    jq -cn --arg slug "$slug" '{slug: $slug, what: "transcript (Claude Code layout)"}' >> "$out/missing.jsonl"
    continue
  fi
  while IFS=$'\t' read -r relative file; do
    kind=main
    if [[ $relative == */subagents/* ]]; then kind=fork; fi
    transcript "$file" "$slug" "$(basename "$file" .jsonl)" "$kind"
  done <<< "$files"
done

jq -rn -f "$here/figures.jq" \
  --slurpfile sessions "$out/sessions.jsonl" --slurpfile refusals "$out/refusals.jsonl" --slurpfile rows "$out/rows.jsonl" \
  --slurpfile facts "$out/facts.jsonl" --slurpfile keys "$out/keys.jsonl" --slurpfile missing "$out/missing.jsonl" \
  --slurpfile usage "$out/usage.jsonl" > "$out/figures.md"

if [ ! -s "$out/sessions.jsonl" ]; then
  echo "retro.sh: no named run has a transcript under: ${roots[*]}" >&2
  echo "retro.sh: check the run names and HUB, or name other transcript roots in PROJECTS" >&2
  exit 1
fi
