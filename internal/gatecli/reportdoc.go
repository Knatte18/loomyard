// reportdoc.go holds the package documentation's section on `lym gate report` and the fields of its answer.

// # Report
//
// `lym gate report [--slug <slug>] [--since <YYYY-MM-DD>]` prints one row per slug, gate key and host.
// It reads this machine's run records.
// The host is the machine a record names, or this machine's name for a record that names none,
// so the timings of two machines never mix.
// A record from before `--gate` has no key and groups under its tier list and scope form, such as `tiers 0,1 all`.
// `--slug` keeps one slug's records, and `--since` drops the records started, and the fixers spawned, before its day.
// `fixer_findings` lists the undecodable fixer records files and the fixer directories of no run row.
// A row holds the tier runs, the carried tiers, the partly carried tiers, the summed wall time and slot wait,
// and the launch time with its share.
// Of a row's totals, a record with no verdict counts only in `no_verdict_runs`,
// so a farm attempt that judged no code adds nothing to a host's totals.
// One in which a Go toolchain program crashed counts in `toolchain_crashes` too, so repeated faults of one machine show.
// A tier is partly carried when its record names earlier passes and it ran the rest.
// Such a tier counts in `partly_carried` and not among the tier runs.
// `farm_first_runs` counts the tier runs that farm-first placed on the farm for its free slots.
// A record marked abandoned counts only in the row's `abandoned_*` fields and adds nothing to the other totals.
// After the rows, `calls` gives each gate call's discovered, passed, failed and skipped tests, keyed by call id.
// Its `uncounted_runs` counts the call's tier runs that count no tests, so they add nothing to those four.
// Inside a hub the run records live in the hub's gate run directory, so a landed task's counts outlive its worktree.
// A record that is abandoned, has no verdict or is the build step's adds nothing to a call's counts.
// A tier's rerun replaces its first attempt in its call's counts.
// A call's `skipped_rerun_tests` and `skipped_rerun_binaries` sum its records' `skipped_rerun`:
// the tests and test binaries its local runs of the tests a farm skips started.
// Its test counts include those tests.
// `droppable_exemptions` lists each package whose exemption a kept record noticed can go, with its newest such time.
// `tier_runs` lists, in record order, each run a row counts in `tier_runs` or `partly_carried`.
// It also lists each recorded farm attempt with no verdict that sent something, marked `no_verdict`.
// An attempt that falls back to this machine leaves no record, so what it sent is not listed.
// A run recorded after its call was cancelled is not listed.
// Each row gives the run's tier, scope form, host, start and wall seconds, so one tier's time reads per host.
// Its `cpu_seconds` sums the CPU time of the record's `package_costs`;
// it leaves out builds, `go vet` and packages that print no cost line, and a record with no package cost has none.
// Its `skipped_rerun_start` is when the first local run of the tests the farm skips started, absent without one.
// A farm run's `transfer_seconds` is how long sending the worktree and the dependencies the farm lacked took,
// and its `sent_dependencies` names those dependencies as `<name>@<version>`, absent when it sent none.
// Its `sent_data` names the files of `gate.tiers.<tier>.farm_data` it sent, whose sending `transfer_seconds` counts too.
// `transfer_seconds` leaves out the send of a budget re-run.
// `slowest_tests` lists per tier the slowest top-level tests of the newest whole-tree run that measured each package.
// Each test names that run's host and start.
// A whole-tree run is a record of scope form `all` that is no guard step and reuses no earlier pass.
// `package_costs` gives, per package and tier, its cost baseline inside a hub, its stated rises,
// and its newest cost and newest memory peak a kept record measured, each with that run's host and start.
// A baseline and a cost measured on Linux hold the kernel counts too, which no call is judged against.
// A baseline set under a rise names it in `raised_by`.
// A tier's baseline names in `counts_lowered_by` the landing commit that last lowered its counts.
// A later landing that raises them past their noise drops that name.
// It names in `cpu_lowered_by`, per machine, the commit that last lowered that CPU time.
// Each key is absent when no commit is known.
// Its `counts_source` names each judged count's last setting or lowering measurement by machine, commit and time.
// `cpu_source` names the same of each machine's CPU time.
// `cpu_counts` names how many CPUs a farm had at that measurement, absent for a machine that named none.
// `landed` keeps per machine the newest landing's whole measurement of the package, and `landed_before` earlier ones.
// A row's `skipping` lists the baselines that landings skipping some of the package's tests measured.
// Each names those tests in `skipped` and has the keys of a baseline beside it.
// `lifted` says when such a landing last raised a count of a baseline measured with more tests.
// Inside a hub, `fixers` tallies the gate fixers of each reported slug from the hub's records repository.
// It reads each archive tag and records branch of the slug, and counts a fixer kept at several of them once.
// A fixer row holds the episodes, the replies, and the ends without a reply with their timeouts and interruptions.
// It also holds the passes over and hand-backs to the writer, and the summed spawn-to-end seconds of the timed episodes.
// The archive tags read are those the records repository or its origin holds;
// the commits only origin holds are fetched.
// A malformed `--since` is refused naming the expected form before hub resolution.
// The verb carries the operator audience annotation, takes no slot and changes no branch or tag.
package gatecli
