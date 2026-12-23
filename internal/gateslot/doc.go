// Package gateslot owns the hub-wide pool of gate slots.
// The pool bounds how many gate builds and test runs the hub executes at once.
//
// The package is told every directory it works on.
// Only the Dir, WaitDir and Pool.PrebuiltDir joins derive a directory.
// They spell the ephemeral directory name only through internal/lymdirs.
//
// # Slots
//
// A Pool holds one OS file lock per slot at `<Dir>/slot-<n>.lock`, n from 1 to the current Limits.Slots.
// Acquire takes the first free slot and writes its Holder record as YAML at `<Dir>/slot-<n>.yaml`.
// A tier run's record also carries the environment marker of the processes the run starts.
// Limits is a closure read at every attempt.
// A lowered count takes effect on the next acquire, while a running holder of a higher slot finishes.
// A read that fails falls back to the limits the pool last read or was told through Pool.KeepLimits, with a warning,
// so a gate config another lym build rewrites during a call never fails that call's slot wait.
// Acquire imposes no deadline: a caller wanting a bound passes a deadline context.
// Polling gives no FIFO order among waiters.
//
// AcquireSlots takes a tier's slots: a count of 1 is Acquire,
// and a count of 0 (`slots: all`) or above the current Limits.Slots is clamped to every slot.
// A multi-slot acquire first takes the drain lock, so new single-slot acquires queue behind it and cannot starve it.
// It then takes slots in ascending order, so two multi-slot waiters never deadlock.
// A cancelled context releases every slot and the drain lock already taken.
//
// A Holder's Priority ranks its wait: PriorityLockHolder, then PriorityImplementer, then PriorityOther, the zero value.
// SlotPriority derives it from a call's gate key and whether its run holds a parent lock.
// Every waiter, PriorityOther included, holds an OS lock on a queue ticket at `<Dir>/queue/<priority>-<pid>-<n>.lock`.
// Beside it, at the same stem with `.yaml`, a Waiter record describes the wait:
// its priority, tier, gate key, worktree and slot count.
// A description an older binary wrote names no worktree.
// Pool.Waiters lists the waiters whose ticket is held.
// A probe of a ticket, a slot or the drain lock takes a shared lock, which only a holder's exclusive lock refuses.
// Concurrent probes therefore never read each other as a waiter or a holder.
// While a higher ticket's lock is held, a lower acquirer takes no slot and no drain lock, even with a slot free,
// and a lower multi-slot acquire that holds the drain lock and only part of its slots releases them all and waits again.
// A rank-0 ticket outranks nobody, since a waiter is outranked only by a ticket of a rank above its own.
// A held slot is never taken back, and a ticket file left by a crashed waiter outranks nobody.
// Such a file of any rank is removed with its description once it is a minute old.
// A Holder record carries the gate key of its call, so a holder's expected run time is that of its own tier and key.
//
// A `lym gate test --copies` call takes one lease of its copies' slots together through AcquireSlots.
// It never runs BilledTier, the tier that drives a billed LLM session.
// On a hub whose language row takes Go's extras, every tier run prints a started line built by FormatStartedLine.
// ParseStartedLines alone reads it back.
//
// An OS lock is released by process death, so a crashed holder never leaks a slot.
// Its holder record stays on disk, but Holders trusts a record only while its lock is held.
//
// # Inheritance
//
// A slot's environment is Lease.InheritEnv for a tier run and HolderEnv for a non-tier holder.
// GOFLAGS gets `-trimpath`, which makes builds from two checkouts byte-identical,
// so a fresh worktree hits the build cache and a host scanner sees known hashes.
// `-trimpath` also makes `runtime.Caller` report module-relative paths,
// so no code a gate run builds can locate the repo root from them alone.
// It does not reach the cgo-generated files the cache keeps, which name the absolute path of the first checkout;
// no package of the module imports "C", and `go vet` never opens another worktree's files.
// GOFLAGS also opens with TestCacheOffFlag, `-count=1`, so `go test` keeps no result cache;
// the gate's own green record carries a pass over an unchanged tree instead.
// A tier run's GOFLAGS comes from TierEnv.
// A tier with `gate.tiers.<tier>.test_cache` opens it with TierCacheKeyFlag instead.
// `go test` then keeps the tier's results under a cache entry no other tier overwrites.
// Such a tier run drops the `-count=1` a holder's child inherited, so a gate run nested in a holder caches too.
// A tier with `gate.tiers.<tier>.carry` false keeps `-count=1`, so its tests run live.
// A run whose caller clears the tier's TestCache keeps it too.
// A nested gate run checks Pool.Inherited and runs inside its parent's slot without acquiring.
// The check holds only while the slot's holder record names the nested run's own process or an ancestor of it.
// A process that outlived the run which set the variable takes a slot of its own.
//
// # Farm
//
// A lease of slots on a farm holds no slot of the pool and no priority ticket.
// The package weighs the farm's queue reports against this machine's pool, as the machine choice below says.
//
// FarmFacts builds the farm's language facts from the language table, for the farm code that does not read it.
//
// # Farm throttle
//
// A throttle of one farm machine is the FarmThrottle record in that machine's directory, which the caller names.
// ReadFarmThrottle reads it, and a machine with no record has no throttle.
//
// # Machine choice
//
// ChooseMachine, a pure function, picks the machine a tier run waits on.
// That is this machine's pool or a connected peer's farm slots.
// It weighs every candidate peer in gate.farm.peers order, and farmcore's pick decides among the finishes.
// A run whose language row this machine keeps off weighs the peers alone.
// Each machine's expected finish is its expected wait plus the run's expected run time there.
// The run time is the median wall time of the host's latest runs to a verdict of the tier and gate key.
// A run that started over a day before the weighing does not count toward it,
// so the weighed run's own figure from before a change to a host's setup keeps it off that host for at most a day.
// It falls back to the other host's runs of the tier and gate key.
// After those come the runs of every key of the tier, the host's before the other host's.
// This machine's run times, in its expected run time and its wait alike, are scaled by its overrun for its load.
// That is the median of how many times their unscaled expected run time its latest weighed runs of the last hour took;
// an overrun of 1 or less scales nothing.
// So a loaded machine whose history comes from quieter hours stops winning runs it would finish late.
// RecentRunHistory and RunHistory.Expected give that run time to any reader, such as a view of the runs in flight.
// The wait simulates the machine's queue.
// Locally it counts the holders and the queue tickets of the run's priority or above.
// A holder or ticket whose tier ran on neither host in the last day takes its run time from every retained run.
// On the farm it reads the queue report.
// There a hold for a trim or an update keeps every slot until the last holder's expected end.
// The run waits on the earlier finish, the farm on a tie.
// A run that already waits moves only when another machine's finish is earlier by at least a tenth.
// A later peer takes a run from an earlier one only by the same tenth, so a tie inside it goes by gate.farm.peers order.
// A farm-first run goes to the first peer whose report shows free slots enough for it, whatever the finishes.
// A hold, or a request of its priority or above queued ahead, leaves it to wait on the earlier finish too.
// A run pinned to a machine waits there whatever the finishes.
// A run pinned to the farm while no farm is a candidate waits locally.
// Placement.Record keeps a weighing for the run record's PlacementRecord, which says when farm-first decided.
// It holds both queues it read, the machine the run waited on and the run's priority.
//
// The non-tier holders hold one slot and set their own Go flags through HolderEnv.
// Each passes the `-p` value it reads from the pool's Limits.Tier0Parallel at its acquire,
// so a hub that declares `tier0` bounds them by its parallel and a hub that declares none adds no `-p`.
// They are a card's `**Verify:**` run, a drift command, the plan lint's Go type load and every mode of `cmd/testtiming`.
// So is the hub's build step run outside a tier run.
// A red-first checkout run makes it in a worktree that holds no installed packages,
// and a loom run makes it to check a removal of unused imports.
//
// # Prebuilt store
//
// Pool.PrebuiltDir is `<Dir>/prebuilt`.
// A tagged gate run keeps the `lym` it built there under a name derived from the binary's content,
// so PrebuiltLymEnv holds the same value for every run on an unchanged tree.
// The store also holds an index entry per source key that names the binary built from that source.
// The gate run that writes the store also prunes it.
//
// # Config
//
// The hub-wide `gate` config module lives at `<BoardDir>/_lym/config/gate.yaml`, seeded from template.yaml by reconcile.
// These keys take a machine-local override:
// `gate.slots`, `gate.tier_parallel`, `gate.farm.listen`, `gate.farm.ssh` and `gate.farm.transport`.
// So do `gate.farm.tier_parallel` and `gate.farm.peers`.
// The override's file is `<BoardDir>/.lym/config/gate.machine.yaml`.
// The override is never reconciled and is read at every acquire; every other key stays hub-file only.
// The machine override of `gate.tier_parallel` is a sibling map and not a path under `gate.tiers`.
// An open map is one unit in the layer merge, so a partial `gate.tiers` layer would replace all of the hub's tiers.
// A standalone worktree has no machine layer and sets the key in its own file.
// `gate.farm.enabled` is a guard key, false in the template, that lets the hub send tier runs to a farm.
// `gate.farm.listen` is this machine's farm listener address, empty in the template.
// LoadConfig refuses a non-empty one that is no host:port with a port from 1 to 65535,
// and its way forward unsets the key.
// `gate.farm.ssh` is the SSH destination this machine starts the farm's server at, empty in the template.
// LoadConfig refuses one that ssh would read as an option or that holds a space or control character,
// and its way forward unsets the key.
// `gate.farm.transport` is how a farm reaches this machine's listener, `direct` in the template.
// `direct` has the farm dial the listener's address.
// `ssh` has the listener keep an SSH session to the hub's chosen peer.
// The session's reverse forward carries the farm's connection.
// It serves a machine that takes no inbound connection.
// LoadConfig refuses any other value.
// `gate.farm.packages` is a guard key naming the OS packages a tier run needs on the farm.
// It is `[gcc, git, tmux, jq]` in the template.
// The farm machine installs them in its distribution.
// The root step is the peer setup script that `lym peer start` writes and prints there.
// A farm that lacks one serves without it.
// The hub keeps the farm machine's record alone and writes no script for it.
// `gate.farm.tier_parallel` maps a farm machine's name, as its Hello names it, to that farm's parallel per tier:
// `gate.farm.tier_parallel.<farm machine>.<tier>`, a count of at least 1.
// So a farm paired later never takes another farm's counts.
// A layer's entry for a farm replaces that farm's whole tier mapping from the layer below,
// so a machine file sets every tier count it wants for that farm.
// It is empty in the template, and a tier with no entry for its farm runs there with the farm machine's thread count.
// An entry under a farm machine that is no mapping of tiers is refused, naming the per-farm form.
// `gate.farm.slots` is retired: a farm's pool is the sum of the caps its peers are approved with.
// The spec's move table drops the key from the hub, worktree and local files on every reconcile.
// No reconcile touches a machine file, so one that still holds it loads.
// LoadConfig then warns once a process, naming the unset that removes it, and returns the count as RetiredFarmSlots.
// A peer approval with no cap of its own offers that count, the one the farm ran on before approvals sized its pool.
// `gate.farm.peers` lists the peer machine names the hub's code may go to, in preference order, empty in the template.
// A machine skips its own name, so one list serves every machine of the hub.
// LoadConfig refuses an entry that is empty, holds a space or control character, or is listed twice,
// and an empty list means the key is unset.
// `gate.format` is true in the template.
// False turns off a run's format step and the formatting of the files a card gate's cold fixer left.
// The step formats and commits the source files a branch changed.
// It runs once the gates of a row that writes code have passed and no agent of the row edits again.
// `gate.unused_imports.remove` is false in the template.
// True removes the unused imports of those files just before the formatting,
// and the removal is committed once `gate.build` passes without them.
// `gate.unused_imports.leave_paths` lists the files it leaves alone.
// LoadConfig reads the file strictly and refuses a retired key naming it.
// It also refuses an invalid or inconsistent tier, build, gate key or bound naming the key and `lym config gate`.
// An absent hub file is ErrConfigAbsent with the way forward `lym fabric reconcile`.
// LoadLaunchGuards is the session launch's read: it needs `gate.refuse_raw` and the row `gate.scoper` names alone,
// so a failure in any other key is logged as a warning and both are read from the merged stack.
//
// `gate.tiers` and `gate.build` are executable keys.
// A tier or build command runs any shell command in a task worktree.
// `gate.gates`, `gate.scoper`, `gate.refuse_raw`, `gate.inert_paths` and the `gate.risk` keys are guard keys.
// All of them are hub-file only.
// `gate.tiers` is an open map keyed `tier0`, `tier1`, and so on, each a Tier.
// `gate.gates` is a per-name map from a gate key to a GateKey,
// so a hub file that sets one key keeps the template's value for every other.
// A GateKey's scope is `card`, `diff`, ScopeOwn, `all` or ScopeMarked, and only the `card` and `batch` keys take `card`.
// The template gives ScopeOwn to the `darn-write` and `code-burler-fix` keys.
// Their runs reach Finalize's whole-tree gate, which runs the packages that depend on a change.
// The template gives the `code-burler-fix` key the comments lint,
// so a fixer's own call finds the comment lines its row's verify gate would refuse.
// UpkeepGateKey names the key of the upkeep run, whose template scope is ScopeMarked.
// A GateKey may hold `lints`, which run after its tiers.
// It may also hold a `fixer` on the `card` key only.
// `gate.gates.<key>.reuse` false keeps the key's call from carrying a tier on an earlier green pass.
// Config load fills a template key a tuned `gate.gates` entry lacks into that entry.
// It ignores a key the GateKey does not hold, such as the `reports` list of an older template.
// A Tier's `manual: true` keeps it out of a `lym gate test --upto` range.
// A Tier's `gate.tiers.<tier>.diff_only: true` makes a gate key of scope all run it over the tests its change reaches.
// A tier may not set it beside `gate.tiers.<tier>.carry: false`.
// A Tier's `gate.tiers.<tier>.watch_paths` lists the paths whose change runs it at a key of scope card, diff or own.
// ReleaseGateKey names the key a signing production deploy runs before any install, which the template leaves out.
// A Tier's `carry: false` keeps a green run from being carried over an unchanged tree.
// A Tier's `gate.tiers.<tier>.counter` names a counter kind `internal/langtable` declares,
// and its `gate.tiers.<tier>.results` the results format that kind reads, or none where the kind lets it be none.
// The load reads both rules from the kind's declaration.
// A Tier's `gate.tiers.<tier>.test_cache: true` lets `go test` keep and reuse its results;
// only a tier whose counter kind may keep a test cache may set it.
// A Tier's `memory_mb` caps the memory its command holds with every process it starts.
// A Tier's `gate.tiers.<tier>.farm: false` keeps its runs off the farm unless a call's own host names the farm,
// or the call runs UpkeepGateKey with no host of its own.
// A tier's command may hold TestTimeoutPlaceholder, rendered from `gate.tiers.<tier>.test_timeout_min`.
// It may also hold TestTargetsPlaceholder, which HoldsTargets counts as taking targets.
// `gate.inert_paths` lists glob patterns of files no test reads; a pattern `path.Match` rejects matches nothing.
// `gate.package_budget_sec` is the default time budget of one Go test package in one tier run, 0 turning it off,
// and `gate.package_budget_exempt` lists the packages with a budget of their own, each a package and a `budget_sec`.
// Both are guard keys, so no run's agent lifts its own package's budget.
// LoadConfig refuses a negative budget and a package listed twice.
// It drops an entry whose budget is not above the default, with a warning that it can go.
// `gate.package_count_margin` is the share by which a package's counts may rise over their cost baseline.
// `gate.package_cpu_factor` is the factor by which its CPU time may rise over its baseline on one machine.
// A second of slack is allowed on top, and a factor of 0 turns that check off.
// Both are guard keys too; LoadConfig refuses a negative margin and a factor between 0 and 1.
// `gate.risk` ranks a task's change by the paths it touches, with patterns that match as the inert ones do.
// Config.RiskOf ranks a change high when one path matches `gate.risk.high_paths`.
// It ranks a change low when every path matches `gate.risk.low_paths`.
// Config.RiskProfile names the run profile `gate.risk.high_profile` or `gate.risk.low_profile` gives a level.
// The profile names are checked where a run reads them, since they name entries of another module.
// An entry of `gate.tier_parallel` or `gate.farm.tier_parallel` for an undeclared tier is dropped with a logged warning.
//
// Cross-references are checked at use, never at load.
// The template and a hub whose gate keys name an undeclared tier therefore both load.
// Config.Gate refuses a key the config does not hold and an empty tier list.
// It also refuses a hub that declares tiers but no `tier0`, and a listed tier the hub does not declare.
// Config.RequireTier0 is that `tier0` refusal alone, naming the `lym config gate --set` command that declares the tier,
// so a run can refuse such a hub before any agent's test call meets it.
// A hub that declares no tier at all gets the key with no tiers and no refusal,
// so a fresh hub with no tests yet runs the key's lints and no tier.
// Each refusal names `lym config gate`.
// The call renderers, such as Config.GateCall and Config.AgentGateCall, render only a form the hub's config can run.
//
// A recipe row's `gate_key` setting names the gate key it reads in place of its lower-cased row name.
// The shipped recipes and template.yaml hold which row reads which key.
//
// # Watchdog and timeout lines
//
// The gate prints a line after a CPU-watchdog quit, a tier or build timeout, a runner crash or a memory pressure stop.
// It prints one too when a call runs no test because its gate config did not load.
// So it does when a failed tier run's prebuilt lym binary vanished while the run used it.
// A call in which such runs failed and no failed run judged the code closes with a second line, apart from the runs' own.
// Each such line has one renderer.
// It also has one finder.
// A site therefore tells a runtime's crash, or a memory limit other load filled, from a failing test.
// BudgetLine renders the budget line, which names the test packages over their time budget, cost baseline or test count.
// FindBudgetFindings finds it.
// The line says whether another failure stands beside them, so a site tells a result whose only failures they are.
// It also names those of them whose test or fixture files the change under test edits,
// and those whose cost was judged against a baseline set by a landing the tree under test lacks.
// BudgetFindingLine renders the line of one package's time finding and CostFindingLine of its cost finding.
// TestCountFindingLine renders the line of its test count finding.
// All open alike, and WithoutBudgetLines drops them and the budget line.
// TestCountNoticeLine renders the line of a test count that a later call judges, which is no finding.
// TestCountRiseText renders a rise with no run and no opening of a finding's line.
//
// # Cost baselines
//
// The cost baseline record, BaselinesPath in the hub's gate directory, holds each Go test package's least measured cost.
// Per tier it keeps the package's counts, and its CPU time per machine.
// KeepMeasurement keeps what a task's passing gate measured, which changes no baseline.
// SettleMeasurement folds it in once the task's work has landed.
// A baseline so follows its package down and never rises by itself.
// Counts the fold lowers name the landing commit in `counts_lowered_by`,
// and each CPU time it lowers names it per machine in `cpu_lowered_by`,
// so a judge can tell a branch that lacks that landing, and may still run the tests it replaced.
// A figure set where there was none, such as after a rise, names no commit there.
// `counts_source` and `cpu_source` name the machine, landing commit and time of every figure's measurement:
// the first per judged count, and the second per machine,
// and `landed` keeps per machine the newest landing's whole measurement, so a cost finding can name both.
// The sleep time is sampled, so it follows down only past SleepSlack.
// RaiseBaselines is the one way up: a stated rise drops a package's baselines and keeps them open for its task.
// Each task's rise of a package stands beside the others.
// Only a landing of a task that raised it sets them again, until BaselineRaiseHold lapses the rise,
// and the baseline so set names the rise in `raised_by`.
// The record lives in the board's never-tracked `.lym`, so each machine keeps its own.
//
// # Red-first call
//
// `lym gate red-first --gate <key>` runs the tests a diff adds or changes on its merge base.
// A parent's decision that names a bug no test can reach lifts the guard.
// Exit 0 means a test went red on the base;
// any other code is a refusal, a call that cannot judge the tests, or a run that ran tests and judged none of them.
//
// # Run log
//
// RunLogDir is `<gateDir>/runs`, inside the board's never-tracked `.lym` in a hub and the worktree's own outside one.
// The records therefore outlive the worktree.
// WriteRunRecord writes one RunRecord per tier run, and the build step's record has its `build` field set.
// A record names the machine a farm run ran on, and a record that names none reads as the caller's machine.
// A farm attempt that judged no code has the outcome OutcomeNoVerdict.
// One in which a Go toolchain program crashed also carries `toolchain_crash`, beside the farm machine it names.
// A record holds its run's budget findings and notices, and the launches of its budget re-run apart from Launches.
// It also holds each package's measured cost and the packages that rose past their cost baseline.
// ReadRunRecords skips a file that does not decode.
// The record is a domain log that no run reads to proceed.
// Each write first sweeps the directory, and SweepRunLog runs the same sweep for a cleanup's dry run or apply.
// A record is kept two weeks, the window reports over it read.
// A run's full output, which dominates the directory's size, is kept three days and within a total size cap,
// so a log may go before its record.
//
// # Wait records
//
// A waiter that has no verifytree marker keeps a Wait record.
// It is one uniquely named YAML file in WaitDir under its worktree's anchor root.
// WriteWait creates it and the writer removes it; ReadWaits returns only the records whose process is alive.
// The record of a call queued on the farm names the farm's machine.
package gateslot
