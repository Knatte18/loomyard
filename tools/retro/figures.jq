# figures.jq renders the retro figures as markdown from the files retro.sh writes,
# each passed slurped under its own name: $sessions, $refusals, $rows, $facts, $keys, $missing and $usage.
# A producer's outlier is a session of a row with at least three sessions,
# whose turns or cost reach twice the row's median.
# A null cost is unknown: it is in no median and no sum, makes no outlier and is shown as unpriced.

def median: sort | if length == 0 then null elif length % 2 == 1 then .[length / 2 | floor] else (.[length / 2 - 1] + .[length / 2]) / 2 end;
def money: if . == null then "unpriced" else . * 100 | round / 100 | tostring | "$" + . end;
def total_cost: map(values) as $priced
  | if length == 0 then "-"
    elif ($priced | length) == 0 then "unpriced"
    else ($priced | add | money) + (if ($priced | length) < length then " + unpriced" else "" end) end;
def cell: tostring | gsub("\\|"; "\\|");
# shown_id shortens a session's id and keeps a fork's whole, since forks' ids share their first characters.
def shown_id: if .kind == "fork" then .session else .session[0:8] end;

($sessions | map(select(.kind == "main"))) as $main
| ([$sessions[].slug, $rows[].slug, $usage[].slug] | unique) as $slugs
| "# Retro figures",
  "",
  "## Runs",
  "",
  "| Run | Sessions | Forks | Cost | Verify gate runs | Verify reworks | Gate-fixer sessions | Review rounds |",
  "| --- | --- | --- | --- | --- | --- | --- | --- |",
  ($slugs[] as $s
   | ([$facts[] | select(.slug == $s)] | group_by(.perch) | map("\(.[0].perch) \(map(.round) | max)") | join(", ")) as $rounds
   | "| \($s) | \([$main[] | select(.slug == $s)] | length) | \([$sessions[] | select(.slug == $s and .kind == "fork")] | length)"
     + " | \(([$usage[] | select(.slug == $s) | .cost] + [$main[] | select(.slug == $s and (.session as $id | any($usage[]; .session == $id) | not)) | null] | total_cost))"
     + " | \([$rows[] | select(.slug == $s) | .verify_runs] | add // 0) | \([$rows[] | select(.slug == $s) | .verify_reworks] | add // 0)"
     + " | \([$main[] | select(.slug == $s and (.title | endswith(":gate-fixer")))] | length) | \(if $rounds == "" then "none" else $rounds end) |"),
  "",
  "## Producers against their medians",
  "",
  "| Row | Sessions | Median turns | Median cost | Outliers |",
  "| --- | --- | --- | --- | --- |",
  ($main | map(select(.row != "")) | group_by(.row)[]
   | (map(.turns) | median) as $mt | (map(.cost | values) | median) as $mc
   | (if length >= 3 then [.[] | select(.turns >= 2 * $mt or (.cost != null and .cost >= 2 * $mc)) | "\(.slug) \(shown_id) (\(.turns) turns, \(.cost | money))"] else [] end) as $out
   | "| \(.[0].row) | \(length) | \($mt) | \($mc | money) | \(if ($out | length) == 0 then "-" else $out | join("; ") end) |"),
  "",
  "## Serial single lookups",
  "",
  "Turns that made one read or search right after a turn that did the same, per session with any.",
  "",
  "| Run | Session | Kind | Title | Turns | Lookup turns | Serial |",
  "| --- | --- | --- | --- | --- | --- | --- |",
  ($sessions | map(select(.serial_saved > 0)) | sort_by(-.serial_saved)[]
   | "| \(.slug) | \(shown_id) | \(.kind) | \(.title | cell) | \(.turns) | \(.lookup_turns) | \(.serial_saved) |"),
  "",
  "## Refused commands",
  "",
  "| Refusal | Count |",
  "| --- | --- |",
  ($refusals | group_by(.refusal[0:60]) | sort_by(-length)[] | "| \(.[0].refusal[0:60] | cell) | \(length) |"),
  "",
  "| Run | Session | Kind | Turn | Tool | Refusal |",
  "| --- | --- | --- | --- | --- | --- |",
  ($refusals[] | "| \(.slug) | \(shown_id) | \(.kind) | \(.turn) | \(.tool) | \(.refusal | cell) |"),
  "",
  "## Agent gate runs",
  "",
  "| Run | Session | Title | Gate runs | Failed |",
  "| --- | --- | --- | --- | --- |",
  ($sessions | map(select(.gate_runs > 0))[] | "| \(.slug) | \(shown_id) | \(.title | cell) | \(.gate_runs) | \(.gate_fails) |"),
  "",
  "## Review findings by column",
  "",
  "Each review perch's rounds summed over the runs; a column is a severity or a finding kind of the facts table.",
  "",
  "| Perch | Column | Total |",
  "| --- | --- | --- |",
  ($facts | map(select(.value | test("^[0-9]+$"))) | group_by([.perch, .column])[]
   | "| \(.[0].perch) | \(.[0].column) | \(map(.value | tonumber) | add) |"),
  "",
  "## Ledger keys open in more than one round",
  "",
  ($keys[] | "- \(.slug) \(.perch): `\(.key)`, rounds \(.rounds)"),
  "",
  "## Missing records",
  "",
  ($missing[] | "- \(.slug): no \(.what)")
