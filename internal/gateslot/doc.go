// Package gateslot owns the hub-wide pool of gate slots.
// The pool bounds how many gate builds and test runs the hub executes at once.
//
// The package is told the directories it works under.
// It derives the slot, wait, prebuilt, queue and run-log directories below them.
//
// # Slots
//
// A Pool holds one OS file lock per slot at `<Dir>/slot-<n>.lock`, n from 1 to the current Limits.Slots.
// Acquire takes the first free slot and writes its Holder record as YAML at `<Dir>/slot-<n>.yaml`.
// A tier run's record also carries the environment marker of the processes the run starts.
// Limits is read at every attempt.
// CachedLimits keeps such a read from loading the config again while it is unchanged.
// A lowered count takes effect on the next acquire, while a running holder of a higher slot finishes.
// A read that fails falls back to the limits the pool last read or was told through Pool.KeepLimits, with a warning,
// so a gate config another lym build rewrites during a call never fails that call's slot wait.
// Acquire imposes no deadline: a caller wanting a bound passes a deadline context.
// Waiters have no FIFO order.
//
// AcquireSlots takes a tier's slots: a count of 1 is Acquire,
// and a count of 0 (`slots: all`) or above the current Limits.Slots is clamped to every slot.
// A multi-slot acquire takes the drain lock, so new single-slot acquires queue behind it and cannot starve it.
// Two multi-slot waiters never deadlock.
// A cancelled context releases every slot and the drain lock already taken.
//
// A Holder's Priority ranks its wait: PriorityLockHolder, then PriorityImplementer, then PriorityOther, the zero value.
// SlotPriority derives it from a call's gate key and whether its run holds a parent lock.
// Every waiter, PriorityOther included, holds an OS lock on a queue ticket at `<Dir>/queue/<priority>-<pid>-<n>.lock`.
// Beside it, at the same stem with `.yaml`, a Waiter record describes the wait:
// its priority, tier, gate key, worktree and slot count.
// A description an older binary wrote names no worktree.
// Pool.Waiters lists the waiters whose ticket is held.
// Concurrent probes of a ticket, a slot or the drain lock never read each other as a waiter or a holder.
// While a higher ticket's lock is held, a lower acquirer takes no slot and no drain lock, even with a slot free,
// and a lower multi-slot acquire that holds the drain lock and only part of its slots releases them all and waits again.
// A rank-0 ticket outranks nobody, since a waiter is outranked only by a ticket of a rank above its own.
// A held slot is never taken back, and a ticket file left by a crashed waiter outranks nobody.
// Such a file of any rank is removed with its description once it is a minute old.
// A Holder record carries the gate key of its call, so a holder's expected run time is that of its own tier and key.
//
// A `lym gate test --copies` call never runs BilledTier while that tier drives a billed LLM session.
// Every run of a tier whose language row takes Go's extras prints a started line built by FormatStartedLine.
// ParseStartedLines alone reads it back.
//
// A crashed holder never leaks a slot.
// Its holder record stays on disk, but Holders trusts a record only while its lock is held.
//
// # Inheritance
//
// A slot's environment is Lease.InheritEnv for a tier run and HolderEnv for a non-tier holder.
// GOFLAGS gets `-trimpath`, which makes builds from two checkouts byte-identical,
// so a fresh worktree hits the build cache and a host scanner sees known hashes.
// `-trimpath` also makes `runtime.Caller` report module-relative paths,
// so no code a gate run builds can locate the repo root from them alone.
// It does not reach the cgo-generated files the cache keeps, which name the absolute path of the first checkout.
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
// FarmFacts builds the farm's language facts from the language table.
// Config.FarmLanguages derives the languages whose toolchains the hub's farm runs need.
// They are the farm languages of the rows `gate.languages` lists, then those `gate.farm.toolchains` adds.
// Config.OfferPackages adds the system packages of each to `gate.farm.packages`.
//
// # Farm throttle
//
// A throttle of one farm machine is the FarmThrottle record in that machine's directory, which the caller names.
// ReadFarmThrottle reads it, and a machine with no record has no throttle.
//
// # Machine choice
//
// ChooseMachine picks the machine a tier run waits on.
// That is this machine's pool or a connected peer's farm slots.
// It weighs every candidate peer in the order of their machine names.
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
// RecentRunHistory and RunHistory.Expected give that run time to any reader.
// The wait is that of the machine's queue.
// Locally it counts the holders and the queue tickets of the run's priority or above.
// A run that waits is weighed again and again.
// Its records are read into one PlacementHistory before the first weighing.
// A holder or ticket whose tier ran on neither host in the last day takes its run time from older runs of that tier.
// Only then does a weighing ask for runs from before HistoryMaxAge, through Placement.Retained.
// On the farm it reads the queue report.
// There a hold for a trim or an update keeps every slot until the last holder's expected end.
// Any peer's request that waits to have the farm alone is ahead of every run but one of PriorityLockHolder.
// The run waits on the earlier finish, the farm on a tie.
// A run that already waits moves only when another machine's finish is earlier by at least a tenth.
// A later peer takes a run from an earlier one only by the same tenth, so a tie inside it goes by machine name.
// A farm-first run goes to the first peer whose report shows free slots enough for it, whatever the finishes.
// While every peer is full, or a request of its priority or above is queued ahead, it waits for the farm's slots.
// It waits here instead only when it is expected to finish here before those slots come free.
// With several peers, those are the slots that come free soonest on any peer that holds no runs back.
// A run that already waits moves between the two only when the other figure is earlier by at least a tenth.
// A farm holder past its expected end then counts as needing as long again as it has run over,
// so no overdue holder keeps the run on the farm without end.
// A hold of the farm leaves a farm-first run to wait on the earlier finish.
// A run pinned to a machine waits there whatever the finishes.
// A run pinned to the farm while no farm is a candidate waits locally.
// Placement.Record keeps a weighing for the run record's PlacementRecord, which says when farm-first decided.
// It holds both queues it read, the machine the run waited on and the run's priority.
//
// The non-tier holders hold one slot and set their own Go flags through HolderEnv.
// Each passes the `-p` value it reads from the pool's Limits.Tier0Parallel at its acquire,
// so a hub that declares `tier0` bounds them by its parallel and a hub that declares none adds no `-p`.
// HolderEnv also hands their children the directory for temporary files that Pool.TempDir names,
// so that what a killed build leaves lies where the hub's leftovers are cleared.
// SharedTempDir makes that directory, and it is the one a gate call hands its tiers.
// A directory that the holder's environment sets wins when it differs from the one this process inherited.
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
// `gate.slots`, `gate.tier_parallel` and `gate.farm.tier_parallel`.
// The override's file is `<BoardDir>/.lym/config/gate.machine.yaml`.
// The override is never reconciled and is read at every acquire; every other key stays hub-file only.
// The machine override of `gate.tier_parallel` is a sibling map and not a path under `gate.tiers`.
// An open map is one unit in the layer merge, so a partial `gate.tiers` layer would replace all of the hub's tiers.
// A standalone worktree has no machine layer and sets the key in its own file.
// `gate.farm.enabled` is a guard key, false in the template.
// It alone decides whether the hub's code may leave the machine.
// True lets the hub send tier runs to every farm that takes this machine's runs.
// `gate.farm.listen`, `gate.farm.ssh`, `gate.farm.transport` and `gate.farm.peers` are retired, and no loader reads them.
// The files keep them for a machine on an older build, so no reconcile drops them,
// and a load warns of each, naming the unset for the layer that holds it.
// `gate.farm.packages` is a guard key naming the OS packages a tier run needs on the farm.
// It is `[gcc, git, tmux, jq]` in the template.
// The farm machine installs them in its distribution.
// The root step is the peer setup script that `lym peer start` writes and prints there.
// A farm that lacks one serves without it.
// `gate.farm.storage` is a guard key, `disk` or `ram`, and `disk` in the template.
// It is where every farm keeps the hub's caches, tree stores, kept builds, data files and run files.
// Each lease request carries it.
// Under `ram` nothing of the hub reaches a farm's disk.
// Under `disk` a farm keeps a run's temporary files in its RAM while it has room there.
// Under `disk` a farm whose machine allows no disk keeps the hub in RAM.
// `gate.farm.tier_parallel` maps a farm machine's name, as its Hello names it, to that farm's parallel per tier:
// `gate.farm.tier_parallel.<farm machine>.<tier>`, a count of at least 1.
// So one farm never takes another farm's counts.
// A layer's entry for a farm replaces that farm's whole tier mapping from the layer below,
// so a machine file sets every tier count it wants for that farm.
// It is empty in the template.
// A tier with no entry for its farm runs there with the number of CPUs the farm names with the lease.
// `gate.farm.slots` is retired: a farm's pool is set on its own machine, and every peer's runs share it.
// The spec's move table drops the key from the hub, worktree and local files on every reconcile.
// No reconcile touches a machine file, so one that still holds it loads.
// LoadConfig then warns once a process, naming the unset that removes it, and returns the count as RetiredFarmSlots.
// A join on a machine with no pool of its own takes that count, the one the farm ran on before.
// `gate.format` is true in the template.
// False turns off a run's format step, the formatting of the files a card gate's cold fixer left,
// and the formatting of a rewritten block's source files by `lym rewrite check`.
// The step formats and commits the source files a branch changed.
// It runs once the gates of a row that writes code have passed and no agent of the row edits again.
// `gate.unused_imports.remove` is false in the template.
// True removes the unused imports of those files just before the formatting,
// and the removal is committed once each build step Config.LanguageBuilds gives for those files' languages passes.
// `gate.unused_imports.leave_paths` lists the files it leaves alone.
// An absent hub file is ErrConfigAbsent with the way forward `lym fabric reconcile`.
// LoadLaunchGuards needs `gate.refuse_raw` and the rows `gate.languages` and the tiers' scopers name alone,
// so a failure in any other key is only logged as a warning.
//
// `gate.tiers` and `gate.languages` are executable keys.
// A tier or build command runs any shell command in a task worktree.
// `gate.gates`, `gate.refuse_raw`, `gate.inert_paths` and the `gate.risk` keys are guard keys.
// All of them are hub-file only.
// `gate.languages` is an open map from a language row's name to a LanguageEntry, and it lists the hub's languages.
// None of them is the main one, and their order means nothing: Config.HubLanguages gives them in the table's order.
// A language may be listed before any tier is of it, and an empty list is a hub of the `none` row.
// A LanguageEntry's `build` is the build step of each of the language's tiers that declares none of its own.
// `gate.tiers` is an open map keyed `tier0`, `tier1`, and so on, each a Tier.
// A Tier's `gate.tiers.<tier>.scoper` names the language its tests are of, one `gate.languages` lists.
// Only a tier of a hub of one language may leave it out, and it is then of that language.
// Config.Scoper names the one language a config is read as, and is empty for a hub of several.
// Config.ViewOf returns the config read as one of the hub's languages.
// Code that serves one language reads the view's own row and tiers.
// Config.CountsAnotherLanguage reports a tier that names no scoper, but whose counter belongs to another row.
// Such a tier belongs to no language's tiers.
// A tier covers only tiers that run the same language's tests as it does.
// A run of one language's tests stands in for no other's.
// A Tier's `gate.tiers.<tier>.build` is a build step of its own, in place of its language's.
// It needs no `shared_build` beside it.
// Like a language's, it also builds a red-first checkout and checks a removal of unused imports.
// `gate.scoper`, which named one language as the hub's own, and `gate.build` are retired.
// ListLanguages rewrites a file that holds one, or whose tiers name languages no list holds.
// Every load reads the file through it, and every reconcile writes what it returns.
// Two steps with an equal BuildID are one build, so they must agree on `env` and `timeout_min` too.
// `gate.gates` is a per-name map from a gate key to a GateKey,
// so a hub file that sets one key keeps the template's value for every other.
// A GateKey's scope is `card`, `diff`, ScopeOwn, `all` or ScopeMarked, and only the `card` and `batch` keys take `card`.
// The template gives ScopeOwn to the `darn-write` and `code-burler-fix` keys.
// The template gives the `code-burler-fix` key the comments lint,
// so a fixer's own call finds the comment lines its row's verify gate would refuse.
// UpkeepGateKey names the key of the upkeep run, whose template scope is ScopeMarked.
// A GateKey may hold `lints`, which run after its tiers.
// It may also hold a `fixer` on the `card` key only.
// `gate.gates.<key>.reuse` false keeps the key's call from carrying a tier on an earlier green pass.
// Config.VerifyFingerprint then says that no pass of the call stands for a later one.
// Config load fills a template key a tuned `gate.gates` entry lacks into that entry.
// It ignores a key the GateKey does not hold, such as the `reports` list of an older template.
// A Tier's `manual: true` keeps it out of a `lym gate test --upto` range.
// A Tier's `gate.tiers.<tier>.diff_only: true` makes a gate key of scope all run it over the tests its change reaches.
// Each tier narrows through its own language's row, and one whose row narrows nothing runs whole.
// A tier may not set it beside `gate.tiers.<tier>.carry: false`.
// A Tier's `gate.tiers.<tier>.watch_paths` lists the paths whose change runs it at a key of scope card, diff or own.
// A Tier's `gate.tiers.<tier>.input_paths` lists the files its tests read with no import that shows it,
// and a change to one that is not inert runs the tier whole.
// `gate.tiers.tier3.billed: false` says BilledTier drives no billed LLM session on the hub.
// The tier is then an ordinary one: a green run is carried, and a run's agent may run one named test of it.
// Its command holds `{args}`, and `{targets}` too under a counter kind that names one test through a target alone.
// Its counter kind is of a language, since no other says how its command runs one named test.
// A hub that leaves the key out has a billed tier3, and no other tier may set it.
// A Tier's `gate.tiers.<tier>.tmux: true` says its tests drive a tmux server, whatever the tier's number.
// A run's agent then has to name a package of the tier, so its command takes targets.
// A hub that sets the key on no tier has no such tier.
// ReleaseGateKey names the key a signing production deploy runs before any install, which the template leaves out.
// A Tier's `carry: false` keeps a green run from being carried over an unchanged tree.
// A Tier's `gate.tiers.<tier>.counter` names a counter kind `internal/langtable` declares,
// and its `gate.tiers.<tier>.results` the results format that kind reads, or none where the kind lets it be none.
// A counter kind of no language takes any command:
// one kind reads the results file the command writes at ResultsFilePlaceholder, and one the command's exit code alone.
// A Tier's `gate.tiers.<tier>.test_cache: true` lets `go test` keep and reuse its results;
// only a tier whose counter kind may keep a test cache may set it.
// A Tier's `memory_mb` caps the memory its command holds with every process it starts.
// A Tier's `gate.tiers.<tier>.farm: false` keeps its runs off the farm unless a call's own host names the farm,
// or the call runs UpkeepGateKey with no host of its own.
// A Tier's `gate.tiers.<tier>.farm_data` lists the directories below the user's home that its farm runs need.
// Like every key of a tier it is hub-file only, so no worktree, task or machine layer adds a directory.
// The home itself, a path outside it and two entries that overlap are refused at load.
// A tier's command may hold TestTimeoutPlaceholder, rendered from `gate.tiers.<tier>.test_timeout_min`.
// It may also hold TestTargetsPlaceholder, which HoldsTargets counts as taking targets.
// `gate.inert_paths` lists glob patterns of files no test reads; a pattern `path.Match` rejects matches nothing.
// A matched file that code names, or one in a test folder that no pattern with a slash matches, counts all the same.
// `gate.package_budget_sec` is the default time budget of one Go test package in one tier run, 0 turning it off,
// and `gate.package_budget_exempt` lists the packages with a budget of their own, each a package and a `budget_sec`.
// Both are guard keys, so no run's agent lifts its own package's budget.
// LoadConfig drops an entry whose budget is not above the default, with a warning that it can go.
// `gate.package_count_margin` is the share by which a package's counts may rise over their cost baseline.
// `gate.package_cpu_factor` is the factor by which its CPU time may rise over its baseline on one machine.
// A second of slack is allowed on top, and a factor of 0 turns that check off.
// Both are guard keys too.
// `gate.risk` ranks a task's change by the paths it touches, with patterns that match as the inert ones do.
// Config.RiskOf ranks a change high when one path matches `gate.risk.high_paths`.
// It ranks a change low when every path matches `gate.risk.low_paths`.
// Config.RiskProfile names the run profile `gate.risk.high_profile` or `gate.risk.low_profile` gives a level.
// The profile names are checked where a run reads them, since they name entries of another module.
// An entry of `gate.tier_parallel` or `gate.farm.tier_parallel` for an undeclared tier is dropped with a logged warning.
//
// Cross-references are checked at use, never at load.
// The template and a hub whose gate keys name an undeclared tier therefore both load.
// Config.RequireTier0 refuses a hub that declares tiers but no `tier0`,
// naming the `lym config gate --set` command that declares the tier,
// so a run can refuse such a hub before any agent's test call meets it.
// A hub that declares no tier at all gets the key from Config.Gate with no tiers and no refusal,
// so a fresh hub with no tests yet runs the key's lints and no tier.
// The call renderers, such as Config.GateCall and Config.AgentGateCall, render only a form the hub's config can run.
//
// A recipe row's verify gate reads the gate key that is the row name in lower case.
//
// # Watchdog and timeout lines
//
// The gate prints a line after a CPU-watchdog quit, a tier or build timeout, a runner crash or a memory pressure stop.
// It prints one too when a call runs no test because its gate config did not load.
// So it does when a failed tier run's prebuilt lym binary vanished while the run used it,
// and when the space for temporary files was short while failed runs ran.
// A call whose build or tier needs a program its shell did not find closes with a line naming the program.
// So does one whose lint step cannot fetch or build the program it pins, and that line names the step.
// A call whose every failed test met a used-up quota of an outside service closes with a line naming the tests.
// So does one whose failed tests got a server error or no answer from such a service.
// A call in which such runs failed and no failed run judged the code closes with a second line, apart from the runs' own.
// The reasons a call judges no code, and the words each is reported in, stand in one list of UnjudgedCause values.
// Unjudged.Line renders the closing line of any of them, and FindUnjudged finds which one a log holds.
// Every other line has one renderer and one finder of its own.
// So a runtime's crash, or a memory limit other load filled, is told from a failing test.
// UncarriedPassLine renders the line of a passing run whose pass stands for no later run.
// NamesUncarriedPass finds it.
// Such a run skipped tests for what its host lacks, or its budget re-run confirmed nothing.
// BudgetLine renders the budget line, which names the test packages over their time budget, cost baseline or test count.
// FindBudgetFindings finds it.
// The line says whether another failure stands beside them, so a result whose only failures they are can be told.
// It also names those of them whose test or fixture files the change under test edits,
// and those whose cost finding names a landing the tree under test lacks.
// BudgetFindingLine renders the line of one package's time finding and CostFindingLine of its cost finding.
// TestCountFindingLine renders the line of its test count finding.
// All open alike, and WithoutBudgetLines drops them and the budget line.
// TestCountNoticeLine renders the line of a test count that a later call judges, which is no finding.
// TestCountRiseText renders a rise with no run and no opening of a finding's line.
//
// # Cost baselines
//
// The cost baseline record, BaselinesPath in the hub's gate directory, holds the cost each Go test package is judged by.
// Per tier it keeps the package's counts, and its CPU time per machine.
// KeepMeasurement keeps what a task's gate call measured under the git tree the call ran on, which changes no baseline.
// SettleMeasurement folds in what was measured on the tree that landed, once the task's work has landed.
// A task's gate runs on several trees, such as before and after a merge of the parent or over a part of a batch,
// so a measurement of a tree that did not land is dropped there.
// The processes, git calls and tmux servers of a baseline are those of the newest landing measured with its own tests.
// They follow that landing higher or lower, and a later landing with fewer tests may raise them.
// So a rise that landed with a notice, such as one of an untouched package, is not charged to the next change.
// Its sleep and CPU times follow their package down alone, since load on a machine raises both.
// One whose measurement the record does not name is set again at the next landing, so that each figure names its landing.
// `cpu_counts` names how many CPUs a farm had when its CPU time was measured.
// A farm held to fewer CPUs than it has gives its counts alone, since its runs cost more CPU time than they need.
// A CPU time of a farm that has another number of CPUs than before replaces the baseline's.
// Counts the fold lowers name the landing commit in `counts_lowered_by`,
// and each CPU time it lowers names it per machine in `cpu_lowered_by`,
// so a branch that lacks that landing, and may still run the tests it replaced, can be told.
// A later landing that lowers no count clears `counts_lowered_by` when a count rises past its noise.
// A figure set where no baseline bounded the run, such as after a rise, names no commit there.
// Bound: the first landing of a set of skipped tests is named also when a figure is lower for the skipped tests alone.
// `counts_source` and `cpu_source` name the machine, landing commit and time of every figure's measurement:
// the first per judged count, and the second per machine,
// and `landed` keeps per machine the newest landing's whole measurement, so a cost finding can name both.
// `landed_before` keeps those of a few landings before it, so the figure of a landing a branch holds is not lost.
// The sleep time is sampled, so it follows down only past SleepSlack.
// A landing's run may skip some tests of a package, and what it measured is then less than the package costs.
// `skipping` keeps such figures apart from `tiers`, in one baseline per set of skipped tests, each with their names.
// Bounding gives a run the newest baseline measured with every test the run runs,
// so a figure that lacks a test is never held against a run of that test.
// The first baseline of a set of skipped tests starts from the one that bounded those runs before,
// so it keeps that one's landings and the CPU times of other machines.
// A baseline over more tests rises to at least the counts of such a landing.
// `lifted` says per count when such a landing last raised it.
// Bounding raises the counts of the baseline it gives to those another was so raised to after it was measured.
// A rise that landed so is not charged to the next change as far as the counts show it.
// Bound: a rise smaller than the cost of the skipped tests stays unseen in the baselines over more tests.
// Bound: a run can still be charged with a rise that landed in a run skipping other tests.
// That is so when the rise lifted no baseline that bounds the charged run.
// Bound: a build that does not know `skipping` keeps that key when it raises a package and lands the raise.
// A run may then be judged against a figure from before the raise.
// That lasts until a newer build raises the package or lands a newer figure that bounds the run.
// RaiseBaselines lets a change past its baselines land: a stated rise drops them and keeps them open for its task.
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
// One that failed since the farm lacks a dependency lists it under `farm_lacks`.
// One that had the farm to itself from start to end carries `farm_alone`, beside the CPUs it could use in `farm_cpus`.
// A record holds its run's budget findings and notices, and the launches of its budget re-run apart from Launches.
// It also holds each package's measured cost and the packages that rose past their cost baseline.
// It holds the most memory each package was read to hold too, or why there is no such value.
// ReadRunRecords skips a file that does not decode.
// ReadRunRecordsSince opens only the files written since a moment, which their names tell.
// A RunRecordReader makes that read repeatedly and decodes each file once.
// Its Keep limits what it holds of each record.
// Its LatestOfTier returns one tier's newest records of runs to a verdict.
// It opens the tier's files, which their names tell, from the newest until it has enough of them.
// The record is a domain log.
// A run reads the last day's to choose its machine and to keep its heaviest packages apart, and it proceeds without them.
// Each write also sweeps the directory, and SweepRunLog runs the same sweep.
// A record is kept two weeks.
// A run's full output, which dominates the directory's size, is kept three days and within a total size cap,
// so a log may go before its record.
//
// # Wait records
//
// A waiter that has no verifytree marker keeps a Wait record.
// It is one uniquely named YAML file in WaitDir under its worktree's anchor root.
// WriteWait creates it and the writer removes it; ReadWaits returns only the records whose process is alive.
// The record holds the start time of its process, so a later process under the same pid does not keep it alive.
// The record of a call queued on the farm names the farm's machine.
package gateslot
