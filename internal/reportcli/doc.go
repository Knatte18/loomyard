// Package reportcli is the report module, which serves these verbs:
//
//   - `lym report convergence [--since <date>] [--fresh-days <n>] [--by engine-version|lym-build] [--format json|markdown]`,
//     the convergence report.
//   - `lym report timing [--since <date>] [--by day|week] [--format json|markdown]`, the timing report.
//   - `lym report cost [--since <date>] [--by engine-version|lym-build] [--format json|markdown]`, the cost report.
//   - `lym report raddle [--format json|markdown]`, the predicted-against-actual cost of each filed Sketch.
//   - `lym report replies`, the count of creel's expected replies.
//   - `lym report landed [--since <date>] [--slug <slug>] [--tag <tag>] [--extract <dir>]`,
//     the archived runs and one run's kept records.
//   - `lym report fixers [--since <date>] [--format json|markdown]`, the archived runs' gate fixer episodes.
//   - `lym report digest [--since <time|duration>] [--important] [--format json|markdown]`, a span of hub events by entry.
//   - `lym report stretch --since <when> [--until <when>] [--format json|markdown]`, what the hub did in a stretch of time.
//
// The stretch engine's package documentation describes the figures of `stretch`.
// The report engine's describes every other figure.
//
// # The verbs
//
// All but `stretch` run from the hub's prime worktree only.
// `stretch` runs from any worktree of the hub and reads the prime's records.
//
// `--since` takes a `YYYY-MM-DD` date in UTC.
// It defaults to twelve weeks before now for `convergence` and seven days before today for `timing`, `cost` and `fixers`.
// For `landed` it also defaults to seven days before today, but with `--slug` to every run of the slug.
// A date after today is accepted and gives an empty report.
// `digest` takes its `--since` as an RFC 3339 time or a positive duration back from now, such as `8h`.
// Its `--since` defaults to `12h`.
// It reads the event record from the hub's Bolt checkout and the board at the board branch's tip.
// `stretch` takes `--since` and `--until` in the same form, needs a `--since`, and ends now without `--until`.
// It also reads the gate's run records,
// and the dobby log and the orch's transcripts of the prime and of each worktree with a dobby log.
// `--format` is `json` (the default) or `markdown`.
// `--fresh-days` is an integer of at least 1 and defaults to 3.
// The `--by` of `timing` is `day` (the default) or `week`, the bucket width.
// The `--by` of `convergence` and `cost` names the version their runs are grouped by, and defaults to none.
// `cost` reads `report.cost_min_runs` from the hub's `report.yaml`.
// `raddle` takes no date.
//
// `replies` takes no flags.
// It reads the creel journal as the `REPORT` program.
// It prints one `{"ok":true}` envelope holding `roles`, the counts per receiver role.
// The program claim is accepted from the operator's terminal or an orch pane, the places the report verbs run from.
//
// # The geometry
//
// The code checkout is the prime's worktree, and its parent branch is the branch that worktree has checked out.
// The records checkout is the prime's records-side sibling, on the branch paired with the parent branch.
// The board checkout is the hub's Bolt checkout on the branch it has checked out.
// `timing` also takes the base names of the hub's code worktrees other than the main one as its live pairs,
// which tells a pair records branch whose pair is gone from one in flight.
//
// # The sleep
//
// `timing` reads the machine's sleep from the systemd journal with `journalctl` and leaves it out of every interval.
// A journal with no sleep operation leaves nothing out, and `sleep_note` says why.
//
// The hub's recorded pauses stand in for the machine's sleep when the journal cannot be read.
// They also stand in when it holds sleep operations but none with both its start and its return in one boot.
// Every hub-scope pause counts, a live one running to now.
// A hub pause holds every run, and `lym hibernate` pauses the hub before the machine sleeps.
// Pair-scope pauses do not count, as the sleep left out is machine-wide.
// The `sleep_note` then names why the journal was not read and says whether pauses stood in.
// It also says the figures may include sleep.
// The stand-in covers only the hub pauses the record still keeps, within its retention period;
// a sleep taken with no hub pause, or before that, counts as run time.
// An undecodable pause record leaves nothing out, and the note names its error.
//
// # The output
//
// With `json` each verb prints one `{"ok":true}` envelope:
//
//   - `convergence` holds `selection`, `runs`, `partial`, `landings`, `weeks`, `orch_settles`, `absent` and `findings`.
//     With `--by` it also holds `versions`.
//     `convergence` reads `beam.halt_chase_min` from the prime worktree as the threshold of a slow orch settle.
//   - `timing` holds `selection`, `runs`, `phases`, `buckets`, `sleep_note` and `findings`.
//   - `cost` holds `selection`, `cells`, `by_role`, `by_model`, `by_role_model`, `warnings` and `findings`.
//   - `raddle` holds `selection`, `rows` and `findings`.
//   - `fixers` holds `selection`, `runs`, `total` and `findings`.
//   - `landed` holds `runs`, and `since` when it is given no slug.
//     With `--extract` it holds `run`, `extract`, `written` and `skipped`.
//   - `digest` holds `since`, `record_start`, `predates_record`, `deliveries`, `entries` and `no_entry`.
//     `--important` leaves the routine events out of the entries, and `deliveries` still counts the whole span.
//   - `stretch` holds `stretch`, the whole report.
//
// With `markdown` each prints its rendered document instead.
// The report verbs exit 0 whatever findings the report holds.
// A record that does not decode is a finding and not a failure.
// Every verb but `replies` reads the archive tags the records repository or its origin holds.
// It fetches the commits only origin holds.
// That fetch is the verbs' one write to a repository: they write no branch or tag and make no commit.
// What they read from an archive tag they keep in the hub's `.lym/report-reads`, so a later call need not read it again.
package reportcli
