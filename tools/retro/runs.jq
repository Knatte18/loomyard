# runs.jq sums the retro tables into one object per run, in slug order:
#   slug sessions forks turns cost unpriced refusals serial_saved gate_runs gate_fails
#   verify_runs verify_reworks gate_fixers rounds perches
# Its input is $sessions, $rows, $facts and $usage, each table passed slurped under its own name.
# turns, refusals, serial_saved, gate_runs and gate_fails cover sessions and forks alike.
# cost sums the known costs and is null when none is known; unpriced counts the sessions whose cost is unknown.
# rounds sums the review rounds of every perch, and perches names each perch with its rounds.

def by_slug: group_by(.slug) | map({key: .[0].slug, value: .}) | from_entries;
def sum(f): map(f) | add // 0;

($sessions | by_slug) as $sessions_of
| ($rows | by_slug) as $rows_of
| ($facts | by_slug) as $facts_of
| ($usage | by_slug) as $usage_of
| ([$sessions_of, $rows_of, $usage_of | keys[]] | unique[]) as $slug
| ($sessions_of[$slug] // []) as $all
| ($all | map(select(.kind == "main"))) as $main
| ($rows_of[$slug] // []) as $run_rows
| ($usage_of[$slug] // []) as $run_usage
| ($run_usage | map({key: (.session | tostring), value: true}) | from_entries) as $has_usage
| (($run_usage | map(.cost)) + ($main | map(select($has_usage[.session] | not) | null))) as $costs
| (($facts_of[$slug] // []) | group_by(.perch) | map({perch: .[0].perch, rounds: (map(.round) | max)})) as $perches
| {slug: $slug, sessions: ($main | length), forks: (($all | length) - ($main | length)), turns: ($all | sum(.turns)),
   cost: ($costs | map(values) | add), unpriced: ($costs | map(select(. == null)) | length),
   refusals: ($all | sum(.refusals)), serial_saved: ($all | sum(.serial_saved)),
   gate_runs: ($all | sum(.gate_runs)), gate_fails: ($all | sum(.gate_fails)),
   verify_runs: ($run_rows | sum(.verify_runs)), verify_reworks: ($run_rows | sum(.verify_reworks)),
   gate_fixers: ($main | map(select(.title | endswith(":gate-fixer"))) | length),
   rounds: ($perches | sum(.rounds)), perches: ($perches | map("\(.perch) \(.rounds)") | join(", "))}
