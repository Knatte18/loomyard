// farmdoc.go holds the package documentation's farm sections.
// They cover the `lym gate farm` verbs and the farm's status.
// They also cover farm runs, their fallback and a gate call's handling of the farm machines.

// # Farm
//
// `lym gate farm` is the command group of the gate farm, a second machine that runs this hub's tier runs.
// A bare `lym gate farm` prints help.
// The farm connects over the link between the two machines.
// A farm server serves every peer, and its slots form the farm machine's pool, which no hub's config names.
//
// The farm is on when the hub sets `gate.farm.enabled` and holds a farm token.
// With the farm enabled and a chosen peer, a gate call in a hub's own worktree readies this machine's side:
// it makes the hub's farm token when the hub has none, and it enters the hub in this machine's record of hubs.
// A token file that holds no farm token is repaired by removing it: the next gate call makes a new token.
// The farm token never travels at login; it crosses only the encrypted link between the two machines.
// With the farm on, `lym gate test` starts the listener unless one is live, draining or not.
//
// `lym gate farm listen` serves the farm over a unix socket in the hub's farm directory and opens no TCP port.
// It starts only in a hub with `gate.farm.enabled` on.
// It serves one farm for each live peer of the hub, the chosen peer's first.
// A linked peer is live when it runs tier runs for this machine;
// live peers are taken in the order of their machine names.
// With no live peer, it serves one farm of any machine.
// A farm that names no peer, as one of an earlier build does, is held only to be updated and gets no run.
// Each connection must prove the hub's farm token before it is told anything.
// A second farm of a peer is refused while that peer's farm is connected.
// While live peers exist, a farm that names another peer is closed.
// A connected farm that lacks the toolchain of a farm language of the hub, as the anchor worktree resolves it,
// is sent this machine's distribution of it, and the packages of `gate.farm.packages`.
// Those languages are the ones `gate.languages` lists and the ones `gate.farm.toolchains` adds.
// The listener runs until SIGINT or SIGTERM.
// It drains before it exits: it refuses new runs, and it ends once no run is active and no release install
// is under way.
// A drain starts when the listener's binary is replaced, when `gate.farm.enabled` turns false,
// when the farm token changes, when the live peers change in names or order,
// or when the anchor worktree resolves one of those toolchains to another version than the listener provisions.
// A hub with no live peer drains nothing for them.
// A gate config that is absent, empty, whitespace-only or does not load keeps the config the listener last read.
// A farm's `lym` changes only by a signed release a connected caller pushes, or by the peer setup script
// run on the farm machine.
//
// `lym gate status` reports the farm in its `farm` object: whether the listener is `live`, and its `farms`.
// Each farm has its `machine` and `build_id`.
// A farm that is up adds its `slots`, its `holders` and its `queue`.
// Each holder names its `host`, the farm's machine, `worktree`, `tier`, `started` and `expected_seconds`.
// `queue` counts the queued requests, and `hold` is set while new runs are held back for a trim.
// `up` says whether a farm takes runs, and a farm that is not up adds `reason` with the way forward.
// `bind_cause` and `socket_cause` say why the listener cannot take farms or gate calls;
// each names its way forward.
// `refused` names a second farm the listener turned away, by its `machine`, `at` and `way_forward`.
// With more than one peer, `others` holds one entry per further peer, with its `peer`, `up` and `reason`.
// `row_refusals` says by language row why a farm takes no run of that row, on the object or a further peer's entry.
// `alone` names the run of any peer that has the farm to itself or waits to, on the object or a further peer's entry.
// It has its `peer`, `hub`, `tier`, `waiting` and `since`.
// A run whose sender named an expected duration adds `expected_seconds`, and `expected_end` once it runs.
// The top-level fields describe the first peer, and `farms` lists every connected farm.
// `newest_run` is the exception:
// it is the newest farm run of the past day that has ended and named its CPUs, on any peer.
// It stands there whether or not a farm is up.
// It has its `host`, `started`, `cpus_allowed` and `cpus_online`, and is absent when there was no such run.
//
// A tier of any counter kind may go to the farm.
// Its run takes no `--copies` and no `-overlay` flag, and the tier does not set `gate.tiers.<tier>.memory_mb`.
// A tier with `slots: all` goes only when it is `manual: true` and the call names no gate key.
// A `vstest` tier, and one with `results: junit`, runs one invocation at most.
// A farm run of a `vstest` tier writes TRX files where its command can, for the skip reasons alone;
// its counts and failures come from the console output.
// A tier with `results: junit` gets its JUnit XML file back from the farm.
// A farm run is sent the worktree's files that git does not ignore.
// A file that is not committed and whose name `fabric.secret_paths` or a shipped pattern matches stays here,
// and a line names it.
// So does an uncommitted `.npmrc`, `.yarnrc.yml`, `nuget.config` or `appsettings.*.json`, which may hold a secret.
// A tier runs here when a file that stays so is a source file of the tier's language, and the cause names the file.
// A hub whose fabric config cannot be read sends no run.
// The directories below the user's home that `gate.tiers.<tier>.farm_data` lists travel too, by the same rule for names,
// and the run finds them at the same place below its own home.
// The farm keeps their files by content, so a run sends only those the farm lacks.
// Its record's `sent_data` lists the files it sent.
// A list that is not in the hub's committed config, or a directory that cannot be read, refuses the farm run.
// A farm of an earlier build that knows no such directories gets no run of the tier.
// Files that a farm run writes in its tree, new or changed and not git-ignored, come back to the worktree.
// One written under the name of a file that stayed here is not copied back, and a line names it.
// Neither is one that was edited, made or deleted in the worktree after the run's tree was sent:
// the worktree's stays, and the run fails with a line naming it, unless both hold the same content.
// Writes to git-ignored paths, tracked files an ignore pattern matches included, neither come back nor get named.
// A local run leaves such writes in the worktree.
// A tier with `gate.tiers.<tier>.farm` false stays here, unless `--host` names the farm
// or the call is an upkeep call with no `--host`.
// A run on a temporary checkout stays here too, as does a call in a plain git worktree of the hub's repository.
// Red-first runs never go to the farm, because their files exist on this machine alone.
// A `shared_build` run of the build alone stays here.
//
// A farm run goes in the language of its tier.
// That is the row `gate.tiers.<tier>.scoper` names, or else the one language `gate.languages` lists.
// It gets the dependencies its worktree names in that language that the farm lacks; this machine fetches and sends them.
// A tier whose toolchain or dependencies this machine cannot read stays here, and the tiers of other languages still go.
// So does one that takes a dependency from a path outside the worktree.
// So does one that reads a lock file git ignores, since the farm is not sent it, and the cause names the file.
// So does every tier of a worktree with a checked-out git submodule, whose files are not sent; the cause names it.
// The toolchain is the one that resolves in the directories the run's commands run in, where a folder may pin its own.
// A run whose directories resolve two stays here.
// So does one whose toolchain the farm neither holds nor is provisioned with, and the cause names the folder.
// The other languages `gate.languages` lists, and those in `gate.farm.toolchains`, are sent beside the run's own.
// Such a language that this machine cannot read or send goes without, with a warning.
// While the farm machine is throttled, the tier runs with the throttle's parallel.
// Otherwise it runs with its `gate.farm.tier_parallel` entry for the farm machine, or else the farm's own thread count.
// That count is the CPUs the farm's runs may use as the lease is granted.
// The farm run gets the environment the call builds for its tier.
// It gets the call's `LANG` and `LC_*` variables too, so code that reads the locale judges as it does here.
// It gets the call's `TZ` the same way, or else the name of this machine's own time zone when it can be read.
// A `TZ` that names this machine's own zone file is sent as that name too.
// It gets the shell's `GOFLAGS`, unless `gate.tiers.<tier>.env` or `env.vars` sets its own.
// It gets no other variable the calling shell exports, unless `gate.tiers.<tier>.env` or `env.vars` sets it.
// A line names, without its value, each such variable that the tier's command, code or build configuration files mention.
// The line leaves out those that describe a machine, a login, a desktop or a terminal, such as `HOME` and `DISPLAY`.
// It also leaves out an agent session's own, those a farm sets for a language, such as `GOPROXY`, and lym's own.
// It gets no variable that names a provider account, unless the value is a directory of the worktree.
// Its files and caches lie on the farm's disk or in its RAM, as `gate.farm.storage` says;
// a run on disk may have its temporary files in RAM.
// A farm that keeps a `disk` hub in RAM is named in a line of the call's output.
//
// `--host` or the hub's `beam.gate_host` setting chooses the placement: `auto`, `local`, `farm` or `farm-first`.
// `auto` weighs this machine and every connected peer.
// A waiting run moves to another machine when that machine's expected finish is a tenth ahead.
// A run that holds its slots never moves.
// A move prints one line saying where the wait goes and why.
// `local` never uses the farm and never starts its listener.
// `farm` waits on connected peers alone, and fails when none is connected or expected.
// `farm-first` sends a tier run, tier0 included, to the first peer with free slots.
// While every peer is full, the run waits for a slot there.
// It goes here only when it is expected to finish here before that slot comes free.
// With several peers, that is the slot that comes free soonest on any peer that holds no runs back.
// The two are weighed again while the run waits, and it moves when the other is a tenth ahead.
// A farm holder past its expected end counts as needing as long again as it has run over.
// A line names the expected wait for the slot and the expected finish here.
// A `farm-first` run waiting here moves to a peer once one has free slots.
// One waiting on a farm that goes down moves here,
// and so does one whose farm has held new runs back too long:
// the hold and the run's other counted waits add up to `farmcore.FarmFirstWait`.
// Until then the machines of a held farm are weighed as `auto` weighs them.
// A run whose tier is of a language row this machine is kept off weighs only its peers.
// A peer kept off that row itself is passed over for the run, and still takes the hub's tiers of other rows.
// An upkeep call with no `--host` places its runs as `farm` does, whatever `beam.gate_host` says.
// An upkeep tier run still runs here while no farm is up.
// A `farm-first` run waits at most `farmcore.FarmFirstWait` for a peer expected back, and then runs here.
// The line saying so names how long it waited and why no peer took it.
// A finalize call with no `--host` places its runs as `farm-first` does under `auto` too.
// Its runs share the one bound, so the whole call waits no longer for peers.
// Time a run waits on a farm that holds new runs back counts toward the bound.
// A farm attempt that ran nothing, gave no verdict or failed on the farm moves to another connected peer in three cases:
// `--host` or `beam.gate_host` chose `farm`, the call is such a finalize call,
// or this machine is kept off the tier's row.
// A release gate call runs here when every live peer lacks only a release of the installed `lym`,
// so the deploy can install and sign a newer one.
// Another call that waits on peers alone waits for that release
// while a production deploy installs and signs on this machine.
// A call that waits on peers alone, or a `farm-first` call, also waits for a farm connecting to a new listener.
// So a run whose lease a draining listener withdrew asks for one again once the listener is back, or on another peer.
// A connected peer that refuses runs, such as one of another build, is passed over, and a line names it and its cause.
// A run whose packages hold no test of its tier has no command to run and needs no peer.
// For a language this machine is kept off, once a peer grants a run, only the tests the farm skips take local slots.
// A tier run that is barred from the farm, such as one whose dependencies cannot be sent,
// runs on this machine's slots;
// it prints why only when the call asks for the farm or the run resolves no one toolchain of the tier's farm language.
// A call whose host is `farm` also names each run this machine ran, and why, in a closing line.
// A granted run that cannot be sent to any farm, such as one whose request is over the frame cap,
// runs here and prints the cause.
// A .NET run names the packages of the projects its commands reach through the solution and project files they name.
// It names those of every project of the worktree when the commands do not tell.
// It first restores each of these projects whose packages no lock file and no current restore result name in full.
// A restore result is current when no file that decides the project's packages is newer.
// A project with an import only MSBuild can tell is restored once in every call.
// So is one with no current result and a lock file whose fit only MSBuild can tell.
// A run of another language's tier restores neither, and without such a restore in the call it gets no .NET package.
// It restores them with the build configuration and the `-p:` properties of each command too.
// A project may reference further packages under those.
// It does so on this machine and in no slot.
// When the restore fails, a call that waits on peers alone is refused, and any other run goes here and prints the cause.
// A package the farm needs and this machine's packages folders lack is fetched by a restore.
// When that restore fails, the run is refused.
// A .NET run no farm can restore, such as one with a floating version and no lock file, runs here and prints the cause.
// The farm's commands get the option the farm block of the run's language adds, which the run's record leaves out.
// Any other failure to send a run prints its cause, and the run goes here unless the call waits on peers alone.
// A run the weighing keeps here prints the figures it compared;
// a farm-first run also says that no peer had free slots.
// Each placement is recorded.
//
// A farm attempt with no verdict, or one that failed on a shortage, a runner crash or slice pressure,
// is rerun once on local slots.
// A call that never falls back here reruns it on a connected peer instead.
// That is the machine that failed it only while no other peer is up.
// So does a finalize call that `auto` or `farm-first` placed.
// It reruns the run here when no peer takes it.
// It reruns it once more here when that rerun is a farm fault, has no verdict or passes with unselectable skips.
// A rerun that ran nothing on one peer goes to the next.
// A rerun with no farm verdict is a farm fault.
// In a call that never runs here, one whose command failed on its own and sent back no whole results file is none.
// A run no peer could take is a farm fault too.
// A farm fault is no verdict on the code.
// A call in which no failed run judged the code ends with a line saying so when one was a farm fault.
// A Go toolchain crash on the farm, a compiler panic included, with no failing test, judges no code.
// Its record carries `toolchain_crash`, and a line names the machine and its toolchain.
// A crash that the rerun repeats on another machine is a failure of the code.
// A build step that read a damaged file of the farm's build cache judges no code.
// Nor does a run that failed, with no failing test, since the farm lacks a dependency of it.
// A run in which a build also failed of the code itself is no such run.
// It is rerun as one with no verdict is, its record lists what the farm lacked under `farm_lacks`, and a line names it.
// The rerun on this machine stands, so a dependency this machine lacks too is a failed run.
// A rerun on a farm that lacks the same dependency again is no farm fault, since no wait ends that.
// The call then closes with a line of its own, which names `--host local`.
//
// A passing farm run whose tests skipped for a capability the farm host lacks,
// such as Landlock or the user bus, stands for its other tests.
// The skipped tests run on this machine, narrowed to their packages.
// They do so after a farm run that failed on the code too.
// A skipped subtest that this machine's tests do not have is settled by the nearest test above it, run whole here.
// A skipped test with neither on this machine fails the run, so none passes unrun.
// Tests the farm is expected to skip run here alongside the farm attempt:
// those the farm machine skipped in its newest passing run of their package within the last day.
// A test the run itself skips is not among them.
// An upkeep call with no `--host` runs neither: its pass stands on the farm, with the skips named.
// A test that both machines ran fails the tier if it failed on either.
// A line names each test moved this way.
// The tier's record counts moved tests in its test counts,
// and `skipped_rerun` holds the tests of the local runs, so their cost reads apart.
// A tier whose counter kind cannot select tests, or whose command takes no targets or `{args}`, is rerun whole.
// After a failed farm run it is not, and a line names its skipped tests and `--host local`.
// A test that skipped for a program the farm run had on PATH fails the call when the program is
// the tier's language's, or another language's whose toolchain the listener gave the run.
// A call whose farm attempts skipped tests ends with a line counting them,
// including those that did not run on this machine, which the call's verdict does not cover.
//
// # Farm machines
//
// This machine's farm machines are the live peers of its peer record that serve under a farm user.
// Each is paired with every hub on this machine, before the hub's first gate call too.
// `lym gate farm throttle` acts on them, and a machine that is no longer linked leaves its list.
// Nothing on this machine does a step on the farm machine that needs root: its own `lym peer start` prints those.
// Nor does any key of this machine reach the farm machine's farm user.
// A gate call chooses the hub's peer once.
// With a chosen peer it enters the hub in this machine's record of hubs when that lists none for it.
// The peer service opens farm connections for the hubs of that record alone,
// so a hub that was never started gets one too.
// Hubs of one origin and shortname, such as two clones of one repository, share one farm connection to a peer.
// A run of a hub without it names the shared shortname, the hubs that read it and the way forward.
// A call weighs for its runs each connected live peer the hub may use.
// A peer that keeps a language row off itself refuses the runs of the hub's tiers of that row, and takes the others.
// While no peer is chosen, each tier run stays on this machine and names the cause and the operator's way forward.
// A machine that has not joined, or may not send, has no chosen peer.
// A peer that blocks this machine, or that said it runs no tier run for it, is never chosen.
// The cause then names the step on that peer.
//
// When the machine lacks a package the hub names, `lym peer start` there prints the peer setup script that installs it.
// A package the hub added later reaches the farm machine over the peer link.
// The farm's slot count is its machine's pool,
// so `lym peer slots` there changes it with no restart.
//
// The farm listener provisions the toolchain of each farm language of the hub, and none of one this machine cannot read.
// It reads them in the hub's anchor worktree, where a hub with a Python tier may lack its `.venv`.
// While one cannot be read, a run of its language stays on this machine unless the farm already holds the toolchain.
// The tiers of the other languages still go.
//
// `lym gate farm throttle on` holds a farm machine at one slot and a parallel of 2 for every hub on this machine.
// It is machine state in the farm machine's directory, and a run placed under it says so in its record and summary line.
// It names the farm machine by its public key, so it holds on when the machine is renamed.
// A throttle an earlier build set names no key, and is known by the SSH destination in the record that build kept.
//
// `lym gate farm replace-listener` brings the hub's farm listener onto the installed `lym` and the farm's config.
// It replaces a live listener of another binary, token or list of live peers that records no active run.
// One with an active run it leaves to drain, so no run in flight is cut.
// It also replaces a listener that records a farm lacking only a release of this machine's own `lym`,
// so the farm connects again and is offered that release.
// Such a listener with an active run it leaves as it is, and that farm is offered the release at its next connection.
package gatecli
