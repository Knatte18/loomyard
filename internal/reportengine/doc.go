// Package reportengine computes the reports behind `lym report`, and the per-slug fixer tally `lym gate report` shows.
// The reports behind `lym report` are convergence, timing, cost, raddle, replies, landed, fixers and digest.
// Compute reports, per finished run and per ISO week:
// what woke the orch, what stopped and repaired runs, and how the parent branch's landings fared.
// Every figure comes from records lym already writes, read from git objects.
// A record a run lacks is reported absent, never as zero.
// Compute also reports, per stop class, the stops handed back to the orch that a later history entry moved on:
// how many, how many took longer than Options.HaltChaseMin minutes, and the median settle time.
// ComputeTiming, ComputeCost and ComputeRaddle work over the same snapshot as Compute.
// ComputeReplies reads creel log entries instead of a snapshot.
// ComputeFixers, ComputeSlugFixers, ComputeDigest and ListLanded report the rest.
//
// # Told geometry
//
// The package never imports internal/lymcwd and derives no path of its own.
// Geometry carries the absolute checkout paths of the code, records and board repositories, and their branch names.
// It also carries the hub's anchor.
// A run's records are read under the anchor the revision itself records.
// A revision that records none is read under the hub's, or at its root when only the root holds a records directory.
// Every record path a report gives, as in a Finding, is relative to that anchor.
// Open fetches the commits of the archive tags only origin holds.
// ExtractLanded fills its directory through a temporary sibling.
// The kept archive reads are written under a lock of their own.
// The package writes no other file or ref and makes no commit.
// It names no fabric side and no run-record directory; record paths come from the record packages.
//
// # One ref snapshot
//
// Open reads each branch tip, the archive tags and the records repository's local branches once.
// It stamps the UTC time of the snapshot.
// A report sees one history while runs land concurrently: every later read uses those tips, tags and branches.
// Compute works over Sources, which holds the Reader of each repository; a test replaces each with an in-memory fake.
//
// # Kept archive reads
//
// What a report reads from an archive tag's commit is kept in Geometry.ArchiveReads, one file per commit.
// A commit never changes, so a later report takes those reads from there and decodes them anew.
// A walk of the history below a tag is not kept.
// Open removes the file of a commit no archive tag names any more.
// The directory is a cache: a file that is missing, unreadable or of another anchor is read from git and written again.
//
// # The run unit
//
// Every archive tag whose slug parses is one run, so a reused slug yields one run per tag.
// The archive tags read are the records repository's own and those only its origin holds,
// so a run whose local tag was deleted past `fabric.archive_tag_retention_days` still reports.
// Origin expires a tag past `fabric.origin_archive_tag_retention_days`.
// Once origin has expired a tag and this machine holds no local copy of it, its run no longer reports.
// A tag committed before Options.Since is left out.
// A run is full when the seed at the tag names the tapestry, arras, darn or hardener recipe;
// its status history must also hold a Finalize entry.
// Any other tag is a PartialRun that enters no per-run figure.
// A tag whose seed or status does not decode is partial.
// A run's time is its tag's committer date in UTC,
// and its week is the ISO week with Monday as the first day.
//
// # The batten source
//
// A run whose directory batten cleaned up still reads its batten status, from the last records-branch commit that held it.
// A run's batten source starts at the newest fresh seed committed after the slug's previous tag.
// That seed is at or before this tag.
// A run's first status may hold an empty history, before its worktree-create row is done.
// The span ends at the slug's next fresh seed or the branch tip.
// The run keeps every snapshot of that span, the last being its batten record.
// No fresh seed in that interval leaves the batten source absent.
//
// # Wakes, stops and repairs
//
// RunRow.Wakes counts a run's wakes per source and kind; a source the run lacks is nil under its name.
// Automatic steps (RunRow.Automatic) and paused changes (RunRow.Paused) are not wakes.
// Keep-alive pings sum into RunRow.ParentReviewPings and are never wakes.
// The land-ready-tasks source is always absent, since its records are ephemeral.
//
// A batten change into blocked or failed forms one Stop,
// classed by the anomaly of the first unmatched halt note of its producer and state.
// A change with no note is a no-note stop; an unmatched note is a stop of its own class without a change.
// A change into awaiting is an awaiting stop and no failure.
// A deliberate stop, one lym made on purpose, is a stop of its own class and no failure.
// A run without the halt-note source still lists the stops its batten changes form.
// Stops and Failures are absent only for a run with neither source.
//
// Automatic steps are batten's own.
// Arbiter repairs count per verdict word in RunRow.Arbiter, with how many carry the applied mark.
// Every other repair is an LLM step, counted per source in RunRow.LLMSteps;
// an entry or resume that an automatic step or an applied arbiter attempt accounts for is not one.
//
// # Review rounds and decisions
//
// RunRow.Segments maps each review segment and the parent review to its round count and last round's outcome.
// A Bouncer re-seed's archived generation adds its rounds to its segment.
// A segment some selected run holds and another lacks is nil in the run lacking it.
//
// # Landings
//
// Report.Landings lists the parent branch's first-parent commits committed at or after Options.Since, oldest first.
// A landing trailer in a commit's message names the run that landed it, whatever any record says.
// The run's tag is the one whose index row names the commit.
// Without one it is the slug's oldest tag not older than the landing whose row names no commit.
// A commit with no such trailer belongs to the run whose index row names it.
// Only a commit older than every landing trailer the walk finds is matched in a weaker way.
// There a run's landing is the first-parent commit that is its task commit or holds its tree.
// A merge that has the task commit as a parent after the first is one too.
// A task commit older than the opening of the run's pair is the commit the pair was forked from, and landed nothing.
// A run whose history holds no trailer of its own, such as a darn run, finds no task commit.
// A tag with no task commit, and a slug whose pair has checkpoints after its newest tag, is matched by time.
// Two runs claiming one commit are both left unmapped.
//
// A run whose index row names a landing that is not mapped to it above still gets one, marked Landing.Elsewhere.
// The run landed on another branch, or it changed nothing and its row names the parent's tip.
// These landings come last in Report.Landings, and no count or weekly figure includes them.
//
// A landing that no run maps to is of kind unmapped.
// Any other landing takes its kind from its slug's labels on the board:
// bug is fix, feature and enhancement are feature.
// A full run landed by hand counts one landing LLM step.
//
// A landing's slug that the board in effect at the start lacks takes its labels from older commits.
//
// # Fresh-code fixes
//
// Lines in test, docs and markdown files are left out.
// A line is fresh when the landing that brought its blamed commit was committed within Options.FreshDays before it.
// A fix or unmapped landing is fresh when more than half its lines are, and aged otherwise;
// one with no such line, or with no parent, is rated no-pre-image.
// A feature or other landing is never blamed.
// Under Options.SkipFreshness no landing is rated.
//
// # Weekly aggregates
//
// Report.Weeks holds one Week per ISO week that holds a run, a partial run or a landing, ascending.
// A run buckets by its tag's week, a landing by its own commit's week,
// and a partial run counts in Partial alone.
// A week sums a figure over the runs holding its source and states in Lacking how many of its runs do not.
// The stop and failure classes also cover a run that lacks the halt-note source but holds the batten source.
// The wake mean covers the runs holding the batten source, and counts every wake source such a run holds.
// The parent-review and alignment sources exist only in the records of older runs, so a run lacking them still enters it.
// A figure no run holds, and a mean or share nothing carries, is nil and never 0.
// Report.Absent counts, per source, the selected runs lacking it.
//
// # Versions
//
// Options.By and CostOptions.By group runs by the version of the engine's program or by the lym build.
// A run's version is what the usage records at its tag name.
// A run whose sessions name several versions groups with the runs of the same set.
// A run whose sessions name none, such as one older than these keys, groups under "unknown".
// A session that names none beside others that do is passed over.
// Report.Versions then holds one VersionGroup per version, and the version that ran first comes first.
// Such a group has the figures of a Week, over its runs and the landings those runs made.
// An unmapped landing enters none.
// The markdown shows the versions in place of the weeks.
// The cost cells split by version in the same order, and CostOptions.MinRuns holds for each split cell.
//
// # Timing
//
// ComputeTiming runs no process and reads no clock.
// Its window runs from TimingOptions.Since to Sources.SnapshotAt.
// A figure a run's records lack is nil, never zero.
// A landed run is exactly a full run as run selection picks it; a partial run enters no bucket.
// A run whose records branch is not landed and whose state is done is a finished run, whether or not its pair is live:
// its span closes at its own last stamp, and it enters no median.
// Any other branch that is not landed, whose slug TimingOptions.Live names, is in flight,
// and an abandoned one is left out.
// A run enters the report when its span overlaps the window.
//
// A run's span runs from its first batten or loom entry to its last stamp, or to Sources.SnapshotAt in flight.
// Each interval between rows counts under one phase, by a closed table per recipe;
// a row the table lacks counts under other, so a new row shows up rather than vanishing.
// The arras table is tapestry's without its Discussion rows.
// In both, the weave phase holds the implementer row alone:
// the Code review and Drift rows after it count under review, and Describe under describe.
// TimingOptions.Sleeps, clipped to the span, is the run's sleep and comes out of every interval,
// so the phases plus the sleep sum to the span.
//
// A wait is time the run spent on someone else, of kind parent_review, escalation, halt or batch_waiting,
// or a landing wait of the run's landing wait record: landing_batch, lock_queue or parent_lock.
// The escalation and halt waits come from batten's record of the run's state changes and the halts of batten's own rows.
// A halt batten recorded no change for takes its time from the run's own transition commit,
// and the run's next transition ends it; a run whose seed carries no start stamp gets none of these.
// A batch_waiting wait opens at a commit of Weaver's state file holding a batch recorded waiting on the parent.
// The file's next commit closes it, or the span's close when none follows.
// An attempt of a waiting batch that the next copy of the file records as begun in between closes it at that start.
// A resumed attempt that no commit of the file records yet therefore still counts as waiting.
// Overlapping waits count once under the kind listed first,
// and a sleep inside a wait counts as sleep alone.
// An open wait in a run in flight runs to the snapshot.
// A run's active seconds are its span less sleep, every net wait and the paused phase.
//
// An attempt is one spawn: every arbiter attempt and every parent-review round's alignment record.
// Its time is reported beside the waits, never added to them.
// An attempt whose time cannot be fixed still counts as a spawn.
//
// A stop is counted under one of three kinds: stop, bounce, or batten-halt.
// Kind stop holds the stops convergence lists and the halts only the run's own transition commits show.
// Each carries the class convergence gives it.
// Kind batten-halt holds the halts of batten's own rows: awaiting, blocked and failed.
// A failed row leaves no halt in batten's history.
// Its time and its end come from the commits of batten's status.
// When no commit shows it, they come from batten's settle records, and a commit that shows batten moved on ends it too.
// A failed Run-Shed that began while the run it watches already stood halted only mirrors that stop and is not counted.
// A failure before the run's first entry lies before the span, so its hold is on the stop and in no wait.
// A stop with a time holds the run until the same entry that ends its wait, machine sleep included.
// A failed batten row holds it at most until the records show batten moved on.
// A bounce is settled by the judge and holds nothing.
// Any other stop's settler comes from batten's automatic steps, the Go driver's settle records,
// applied arbiter attempts and alignment verdicts, and otherwise from the history's caller labels.
// A stop with no entry after it in a run in flight reads open, and one whose moving entry carries no by reads unknown.
// A failed batten row with no such entry that the records show batten moved on from reads unknown too.
//
// Buckets are UTC days or ISO weeks from Since, none opening before it.
// A bucket's time sums over runs, so two parallel runs add two hours to an hour.
// A phase's median is over the landed runs of that recipe holding it whose archive tag is committed in the window,
// and a run in flight never enters one.
//
// # Cost
//
// ComputeCost runs no process and reads no clock.
// It takes every archive tag committed on or after CostOptions.Since, whatever its recipe.
// It reads their usage files.
// A cancelled or torn-down run is left out.
// A run's dollars are absent when it has no session or any session's cost is unknown; such a run still enters the hours.
// Runs group into cells by recipe, profile and stored-record flag.
// A tapestry run with the stored-record flag set groups under arras;
// the tapestry cell with that flag set stays empty.
// A cell with fewer runs than CostOptions.MinRuns carries the note "too few runs" and no figure.
// A cell's least-squares fit needs two sized runs of distinct sizes and is absent otherwise.
//
// The same landed runs split the window's spend by session role, by model and by role and model together.
// A session counts under the role its usage record names, less each fork or subagent its record lists.
// Such a fork counts under its own role, the session's role with "-fork", or "-subagent" for a fresh subagent.
// The forks and subagents of a session with no role count under "fork" and "subagent".
// A record with no forks list counts wholly under its role.
// A session that ran on several models counts each model's cost under that model.
// What a session's compactions cost is part of its recorded cost, under the session's role and its main model.
// A record written before compactions were counted lacks that part.
// The record of a session whose process was still running when it was recorded can lack some or all of it.
// Each group gives the runs it appears in, its known cost and its share of the window's known cost.
// It also gives its mean cost per run.
// That mean is the group's known cost over every run it appears in, unpriced sessions included.
// Each model part of a session adds its own known cost,
// and a part of unknown cost adds no dollars.
// A group holding such a part counts its session among its unpriced sessions.
// Each model with unpriced sessions also gives the report a warning, so a model the price table lacks shows up.
// A model of an engine that prices no message warns too, as does a session whose transcript was not read.
// The split's window total can therefore include dollars of runs the cells give no dollar figure.
// No minimum run count hides a group.
//
// # Raddle
//
// ComputeRaddle reports, per Sketch a raddle run filed, its predicted cost against what its filed parts cost.
// It reads each store.json.
// It reads the stores at the board tip and, from the board's history, every store a prune removed.
// Once fabric.bolt_squash has folded the days, the history read misses some removed stores.
// It misses a store added and removed within one folded group, or removed before the baseline.
// It also misses an earlier group's store whose slug a later group removes and files again,
// and the new store then takes the missed store's filing time.
// Any other store takes the commit time of the group that added it as its filing time.
// A store added in the baseline has no filing time,
// so it counts every tag before the next store of the part was filed.
// A part with no archive tag is listed as unlanded.
// The actual cost is partial when a run holds a session of unknown cost or has no session.
// It is nil when no session cost is known.
//
// # Replies
//
// ComputeReplies is pure over log entries and groups by the receiver's role:
// a strand's role, a program's upper-case name.
// It counts what this hub's receivers were asked, so an `outbound` post and an `inbound` reply count nothing.
// A reply whose reply-to names no marked message,
// and a name that is neither a strand nor a program, count nowhere.
// Roles come out in name order.
//
// # Landed runs
//
// ListLanded lists the archive tags that name a run, a run with an index row first, then newest tag first.
// LandedOptions limits them to one slug, or to those committed at or after a time.
// A tag with no index row is a derived run when it is a full run whose Finalize ended Done,
// and is not landed otherwise.
// ExtractLanded writes one run's records into a new or empty directory.
// They are its decision record, plan, reviews, landing, drift and kept records.
// It creates no symlink or submodule, and writes no ref.
//
// # Fixers
//
// ComputeFixers runs no process and reads no clock.
// It takes every archive tag committed on or after FixerOptions.Since, whatever its recipe.
// It reads the gate fixer records each tag keeps.
// Per run and row it counts the episodes, how they ended, and the timeouts and interruptions.
// It also counts the gate's passes and hand-backs over them.
// It sums the spawn-to-end time of each episode that holds both stamps.
// A total sums every run.
//
// ComputeSlugFixers reads no clock;
// it takes its records reader, archive tags, branches, slugs and start time as arguments.
// It reads the same records at each archive tag and pair records branch of the named slugs.
// It tallies them per slug and row, counting an episode kept at several refs once, by its strand.
// It reads the refs it is given, not a snapshot from Open.
//
// # Digest
//
// ComputeDigest is pure over a span of the hub's event record and the board's entries.
// BoardTasks reads those entries at the snapshot's board tip.
// It groups the span's events by entry: by the slug the event names, or by the slug the board gives its handle.
// The slug of a post opening with an operator wait is read from its text.
// A slug that a later board write of the span renames is followed to the new one,
// and a slug that a later merge removes is followed to the entry the merge folded it into.
// A group is headed by its entry's handle only while the board holds the entry open;
// the board gives a gone entry's handle out again, so a gone or done entry is headed by its slug alone.
// The events that concern no entry, such as config changes, form a group of their own.
// An entry the board shows a run for gets a group with its state and row even with no event in the span.
// Each group lists what landed, what halted, what was chosen and why, and what waits for the operator.
// A wait is shown as its latest Slack post, such as for a knock-off, a held run or a beam ready to merge.
// It is listed only while its entry stays on the board and is not done.
// Every other event of the group is counted, not listed.
// An event lym settled alone is listed as a choice with its class.
// Deliveries counts, per event class, the events that woke the orch, the batched events,
// and the batched events a report flush of the span names; it covers the whole span.
// With importantOnly, the events that are marked routine stay out of the groups.
// When the span opens before the record's earliest event, the digest says where the record starts.
//
// # Outputs
//
// The JSON envelope is the Report itself.
// A nil figure renders as no data.
package reportengine
