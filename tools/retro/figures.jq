# figures.jq renders the retro figures as markdown from the files retro.sh writes,
# each passed slurped under its own name: $runs, $sessions, $refusals, $facts, $keys and $missing.
# A producer's outlier is a session of a row with at least three sessions,
# whose turns or cost reach twice the row's median.
# A null cost is unknown: it is in no median and no sum, makes no outlier and is shown as unpriced.
# A table is cut at a fixed number of rows, its most telling first, so the figures of many runs can be read whole;
# the missing records are never cut.

def table_rows: 40;
def outliers_shown: 8;
def standouts_shown: 5;
def ordinary_shown: 10;

def median: sort | if length == 0 then null elif length % 2 == 1 then .[length / 2 | floor] else (.[length / 2 - 1] + .[length / 2]) / 2 end;
def money: if . == null then "unpriced" else . * 100 | round / 100 | tostring | "$" + . end;
def run_cost: if .cost == null then (if .unpriced > 0 then "unpriced" else "-" end)
  else (.cost | money) + (if .unpriced > 0 then " + unpriced" else "" end) end;
def cell: tostring | gsub("\\|"; "\\|");
# shown_id shortens a session's id and keeps a fork's whole, since forks' ids share their first characters.
def shown_id: if .kind == "fork" then .session else .session[0:8] end;
# cut prints the first rows of an array of lines, and how many more the file holds.
def cut($file): .[:table_rows][], (if length > table_rows then "", "\(length - table_rows) more are in `\($file)`." else empty end);
def reaches_twice($median): $median != null and $median > 0 and . != null and . >= 2 * $median;
def times($median): if . == null or $median == null or $median == 0 then 0 else . / $median end;

($sessions | map(select(.kind == "main"))) as $main
| ($runs | map(.cost | values) | median) as $median_cost
| "# Retro figures",
  "",
  "## The whole window",
  "",
  "- Runs with a record or a transcript: \($runs | length)",
  "- Sessions: \($main | length), and forks: \(($sessions | length) - ($main | length))",
  "- Turns: \($runs | map(.turns) | add // 0)",
  "- Known cost: \($runs | map(.cost | values) | add // 0 | money), with \($runs | map(.unpriced) | add // 0) sessions unpriced",
  "- Refused commands: \($refusals | length)",
  "",
  "## Runs that stand out",
  "",
  "The highest runs of each figure, above zero; `runs.jsonl` holds every run.",
  "",
  "| Figure | Median | Total | Runs with any | Highest |",
  "| --- | --- | --- | --- | --- |",
  ({"Cost": "cost", "Turns": "turns", "Sessions": "sessions", "Verify reworks": "verify_reworks", "Gate-fixer sessions": "gate_fixers",
    "Review rounds": "rounds", "Refused commands": "refusals", "Serial single lookups": "serial_saved", "Failed agent gate runs": "gate_fails"}
   | to_entries[] | .key as $figure | .value as $field
   | def shown: if $field == "cost" then money else tostring end;
     ($runs | map(select(.[$field] != null))) as $known
   | ($known | map(select(.[$field] > 0))) as $any
   | "| \($figure) | \($known | map(.[$field]) | median // 0 | shown) | \($known | map(.[$field]) | add // 0 | shown) | \($any | length)"
     + " | \($any | sort_by(-.[$field])[:standouts_shown] | map("\(.slug) (\(.[$field] | shown))") | join("; ")) |"),
  "",
  "## Ordinary runs",
  "",
  "Priced runs that `Missing records` does not name and that had no verify rework, gate-fixer session or refused command, nearest the median cost first; `runs.jsonl` holds every run.",
  "",
  ($runs | map(select(.cost != null and .unpriced == 0 and .verify_reworks == 0 and .gate_fixers == 0 and .refusals == 0)
       | select(.slug as $s | any($missing[]; .slug == $s) | not))
   | sort_by(.cost - $median_cost | fabs)[:ordinary_shown][] | "- \(.slug) (\(.cost | money), \(.turns) turns)"),
  "",
  "## Runs",
  "",
  "The most expensive first.",
  "",
  "| Run | Sessions | Forks | Cost | Verify gate runs | Verify reworks | Gate-fixer sessions | Review rounds |",
  "| --- | --- | --- | --- | --- | --- | --- | --- |",
  ($runs | sort_by(-(.cost // 0))
   | map("| \(.slug) | \(.sessions) | \(.forks) | \(run_cost) | \(.verify_runs) | \(.verify_reworks) | \(.gate_fixers)"
         + " | \(if .perches == "" then "none" else .perches end) |")
   | cut("runs.jsonl")),
  "",
  "## Producers against their medians",
  "",
  "An outlier's session reaches twice a median of its row; the furthest from it come first, and `sessions.jsonl` holds every session.",
  "",
  "| Row | Sessions | Median turns | Median cost | Outliers | Furthest |",
  "| --- | --- | --- | --- | --- | --- |",
  ($main | map(select(.row != "")) | group_by(.row)[]
   | (map(.turns) | median) as $mt | (map(.cost | values) | median) as $mc
   | (if length >= 3 then map(select((.turns | reaches_twice($mt)) or (.cost | reaches_twice($mc)))) else [] end
      | sort_by(-([(.turns | times($mt)), (.cost | times($mc))] | max))) as $out
   | "| \(.[0].row) | \(length) | \($mt) | \($mc | money) | \($out | length)"
     + " | \(if ($out | length) == 0 then "-" else $out[:outliers_shown] | map("\(.slug) \(shown_id) (\(.turns) turns, \(.cost | money))") | join("; ") end) |"),
  "",
  "## Serial single lookups",
  "",
  "Turns that made one read or search right after a turn that did the same, per session with any.",
  "",
  "| Run | Session | Kind | Title | Turns | Lookup turns | Serial |",
  "| --- | --- | --- | --- | --- | --- | --- |",
  ($sessions | map(select(.serial_saved > 0)) | sort_by(-.serial_saved)
   | map("| \(.slug) | \(shown_id) | \(.kind) | \(.title | cell) | \(.turns) | \(.lookup_turns) | \(.serial_saved) |")
   | cut("sessions.jsonl")),
  "",
  "## Refused commands",
  "",
  "Each refusal by its first words, with the first call it refused.",
  "",
  "| Refusal | Count | Runs | Run | Session | Kind | Turn | Tool |",
  "| --- | --- | --- | --- | --- | --- | --- | --- |",
  ($refusals | group_by(.refusal[0:60]) | sort_by(-length)
   | map("| \(.[0].refusal[0:60] | cell) | \(length) | \(map(.slug) | unique | length)"
         + " | \(.[0] | "\(.slug) | \(shown_id) | \(.kind) | \(.turn) | \(.tool)") |")
   | cut("refusals.jsonl")),
  "",
  "## Agent gate runs",
  "",
  "| Run | Session | Title | Gate runs | Failed |",
  "| --- | --- | --- | --- | --- |",
  ($sessions | map(select(.gate_runs > 0)) | sort_by([-.gate_fails, -.gate_runs])
   | map("| \(.slug) | \(shown_id) | \(.title | cell) | \(.gate_runs) | \(.gate_fails) |")
   | cut("sessions.jsonl")),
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
  ($keys | map("- \(.slug) \(.perch): `\(.key)`, rounds \(.rounds)") | cut("keys.jsonl")),
  "",
  "## Missing records",
  "",
  ($missing | group_by(.what)[]
   | "- no \(.[0].what), \(map(.slug) | unique | length): \(map(.slug + (if .session then " " + .session else "" end)) | join(", "))")
