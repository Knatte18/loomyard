// Package orchcli is the CLI for the hub orchestrator:
// the long-lived session in the hub's prime worktree, or in any beam, that runs the task loop for the operator.
// `BeamUp` and `BeamDown` bring that session up and take it down.
// Its verbs host it as an interactive agent in a reed strand and cycle its context before it fills:
// `status`, `refresh`, `distill`, `withdraw`, `stop`, `rules` and the watcher behind them.
// The orch's procedure lives in its role text (contracts/orchrole), not in this package or the launch prompt.
//
// # The orch in a beam
//
// Every verb runs in the hub's prime worktree and in a beam; every other worktree refuses it.
// There is one orch per worktree, with its own files, strand and watcher.
// `BeamUp` refuses a worktree another machine owns, a worktree with an anchor change standing on it or on the prime,
// and a beam whose board entry a run other than the beam's own landing holds.
// Each refusal names its way forward.
// A beam held by its own pawl run's landing is no refusal: the orch starts alone, with a warning.
// A dobby, relay or runs strand that fails to start is a warning, never a stop.
// `BeamUpWorktree` brings up a worktree's dobby and its orch for a verb that needs the dobby live.
// `BeamUpOptions.SkipOrch` leaves the beam with its dobby and no orch.
// `BeamDown` removes the orch strand, ends the worktree's dobby, then the orch session's registered provider process.
// Each end is role-scoped, the dobby's through `runproc.SuspendRole` and the orch process's through `runproc.EndRole`,
// so no other process of the beam is signalled.
// The dobby's end marks the run loops below it for resumption by the worktree's next dobby, should one start.
// A step's failure does not skip the later steps, and every failure is returned.
// `OrchLive` is the liveness predicate other modules call.
//
// # The role file and the note
//
// `BeamUp` records the orch session's id in orch's state and resumes it after a reboot, a `stop` or a dead strand.
// `stop` records the session's run as interrupted before it removes the strand.
// That record keeps the run's directory, and the account the resume runs under, until that resume.
// When this machine holds no transcript of the session it launches fresh from the last note, else the start stencil;
// the internal/orchengine package documentation's `Continuing after a reboot` section has the detail.
// A context cycle asks the session for an orch note, following `.lym/orch/note-template.md`.
// `lym orch refresh` requests a clear cycle and `lym orch distill` a compact cycle, whatever `orch.cycle_mode` says.
//
// # The orch's provider process
//
// After each launch `BeamUp` registers the session's provider process in `internal/runproc` as `runproc.RoleOrch`.
// A resume the provider refuses because a live process holds the session ends the holder when the record names it.
// A holder lym has not registered refuses the start, naming its pid.
// A resume refused because this machine holds no transcript launches fresh, and the report's warnings say so.
// Any other failed resume fails the start, which launches nothing fresh.
//
// # The orch's account
//
// A `BeamUp` that finds the orch strand alive checks the account its run launched under against the orch's setting.
// Under a letter the launched number must be the letter's; under `auto` the account must be usable.
// A run that recorded no account, or `default`, fails.
// A failed check relaunches the orch with a resume on the account the setting resolves to now, carrying the transcript.
// A `BeamUp` that runs below the orch strand's own pane makes no check itself, since removing the strand would end it.
// It starts the hidden `move-account` verb detached with `--on-failed-check`, which checks and relaunches once it exits.
// A `BeamUp` still running after the verb's wait leaves the orch unmoved, with the reason in the watch log.
// A relaunch that fails with the orch still running puts the run's account back.
// The run of a dead strand is checked the same way before the resume.
// That holds for a strand still listed and recorded in the orch state.
// A check that cannot be made is a warning, and the bring-up goes on with the account the run records.
// The watcher's own restart takes `start.lock`, and does nothing when its strand was replaced or removed meanwhile.
// A refresh or distill keeps the session's process, so the account reaches the orch only at its next launch.
// `StartAccountMove` starts the hidden `move-account` verb detached, for a change of the orch's account setting.
// The verb waits for the process that started it to exit.
// It leaves the orch unmoved when that process still runs after the wait.
// It then relaunches the live orch under `start.lock` whenever the orch's setting resolves to another account.
// An orch with no live strand is left to its next bring-up.
//
// # The cycle request
//
// `refresh` and `distill` write a request marker the watcher acts on at the session's next idle moment.
// A hub pause holds the cycle machine, so a request made under a pause waits for the resume.
// `withdraw` removes a pending request of either mode in any phase and never refuses;
// it removes only the marker, never a started cycle's state.
//
// # The watcher leaves a beam it no longer owns
//
// A beam another machine owns loses its orch strand and its processes on this machine.
// While a hold this machine wrote covers the worktree's subject, a foreign owner leaves the strand up.
// The watcher ends every process this machine runs for the subject, except the dobby.
// It removes the strand even when that end failed; a failing end never keeps the orch up.
//
// # The watcher relaunches an orch that was left
//
// An orch session ended in its pane, as with Ctrl+C twice, is relaunched by its watcher, in the prime and in a beam.
// The relaunch takes `start.lock` and resumes the recorded session, so the orch keeps its conversation;
// it launches fresh from the last note only where this machine holds no transcript of that session.
// Its prompt has the orch tell the operator that the stop button on the prime's status bar ends the whole hub.
// In a beam it also has the orch say that the beam's stop button, `lym beam stop <slug>`, ends that beam.
//
// # The prime's watcher starts the prime's dobby again
//
// The prime's watcher reads once a minute whether the prime's dobby holds its lock, on a goroutine of its own.
// A dobby gone at two reads in a row, as one the kernel's OOM killer ended, is brought up again as `BeamUpWorktree` does.
// The orch is told once of that start or of why it failed, in a line signed as the DOBBY program.
// A dobby gone again before it read live is not started again, and the orch is told once more, naming the dobby's log.
// A start that finds the dobby live tells the orch nothing.
// The watcher re-execs onto a replaced binary only between two steps of the check.
// An exec during a step would cut a start halfway.
// The check keeps its state in memory.
// A watcher re-exec or restart therefore begins a new absence and may start the dobby again.
// A beam's watcher checks no dobby.
//
// # Status restarts a dead watcher
//
// `status` is what the orch and the operator run when the orch goes quiet,
// so a live strand with no watcher gets a new watcher from it.
// A dead strand gets none: `BeamUp` relaunches strand and watcher together.
// `watch.lock` keeps one watcher, and `stop` and the restart serialize on `start.lock`,
// so a restart never binds a watcher to a strand `stop` removes.
//
// # Outside tenter
//
// The orch session runs outside tenter whatever `shuttle.tenting` says, in the prime and in a beam alike.
// A prime's git dir is the code store's common dir, where no session starts under tenter,
// so a tented orch could not restart there; the orch's run record keeps it outside through every resume and revival.
//
// # Inside a tent
//
// Inside a tent (`tenting.Inside`) `status` and `stop` take their reed access through the strand broker.
// They list the caller's scope and end the orch strand through the broker's end.
// `stop` records the run interrupted first.
// A strand that is not live reads as `pane-dead` in `strand_down`.
// A dead watcher is not restarted there: `status` still answers, with a hint naming `lym beam start` from a host shell.
// `watch`, `move-account` and `rc-on` reach reed's tmux server and refuse, naming the host shell as the way forward.
// `refresh`, `distill`, `withdraw`, `rules` and `resume-context` reach no reed server and run as outside a tent.
// `BeamUp` and `BeamDown` refuse, naming the host shell, since they bring an orch up or down on reed's tmux server.
//
// # The orch rules
//
// A repository's orch rules are the heddle entry `repo-orch-rules`, aimed at heddle's `orch-prompt` target.
// They hold only what holds for that repository alone.
// `lym orch rules --from <file>` replaces that entry's text with the file's content; an empty file clears the rules.
// An entry still under the earlier slug `orch-rules` renders until that write, which removes it.
//
// # Config after a binary change
//
// No orch verb reconciles the hub's config after a binary change;
// `lym beam start` does, through `hubreconcile.Ensure`, before it calls `BeamUp`.
//
// # The origin reconcile at bring-up
//
// With `BeamUpOptions.Prepare`, `BeamUp` runs the hub-scope origin reconcile from the prime.
// It runs it once it holds the start lock and before it decides anything about the strand.
// So the orch never acts on a stale view of origin.
// A caller that already judged origin leaves `Prepare` false; the refusals still run.
// The reconcile never refuses the bring-up: a stop, an unreachable origin and a reconcile error are reported.
// A failure after the reconcile ran carries the report's mutations, with `Partial` true when the record is non-empty.
//
// # The prime claim and the end of owned runs at bring-up
//
// After the reconcile, `Prepare` claims the prime for this machine when the board records no prime owner.
// Before it touches any strand, it ends the processes of each owned_elsewhere entry, its dobby too for a beam.
// A subject read as owned elsewhere therefore leaves no process of its runs, its orch or its dobby on this machine.
// A failed claim or end is a warning and never refuses the bring-up.
//
// # Withdrawing around a fresh launch
//
// Wherever a bring-up resets the orch state onto a session, it signs creel calls as the watcher's program
// and runs two rounds of withdraw and release on the orch strand.
// The first round runs before the bring-up starts or binds a session and before it removes the old strand.
// Its failure, a refusal or an unreachable daemon alike, fails the bring-up with nothing started, bound or removed.
// The second round runs after the reset state is saved, and catches a step an old watcher queued in between.
// Its failure does not fail the bring-up;
// the error text is recorded in the orch state's `fresh_launch_failure`, which the watcher retries on every tick.
//
// # The session-start hook
//
// The orch run's spec installs the provider's context-after-compaction hook.
// The hook runs the hidden verb `lym orch resume-context` from the acting orch's own anchor.
// The verb prints the resume pointer as the provider's additional-context JSON and writes the delivery mark.
// On failure it writes no mark, so the watcher types the pointer itself.
//
// # Remote control
//
// With `orch.remote_control` on, a launch of the orch passes the remote session's name `orch.remote_control_name` forms.
// It marks the orch's pane for reed's RC button once the session records its remote control connecting.
// `rc-on` queues creel's remote-control command for an agent under that name, whatever the switch says.
// A click on the RC button runs it for the clicking client's active pane;
// `rc-on --strand <name>` runs it for a named strand of any hub on this machine.
// An orch may name any strand and any other strand only itself; a process in no strand's pane is refused.
// A strand of another hub takes it only from the orch whose role is exactly `orch`.
// That hub's `creel.trusted_hubs` must also list the orch's repository.
// A caller naming another strand waits for the command's outcome and reports whether the session connected;
// one naming itself gets the command typed once its own turn ends, and a later call reports it connected.
// A command still without an outcome is reported queued and not queued again.
//
// # Reaching the orch from another module
//
// A module sends the orch a notice as creel mail and never types into the orch session itself.
// `PrimePaths` is the one accessor for the orch's told paths.
// `NotifyPrime` posts a line to the prime's orch strand and posts nothing, with no error, when none is recorded.
// `NotifyParent` and `NotifyFrom` route a run's notice up its beam chain:
// the orch the walk starts at while reed holds its strand, else the nearest live orch above.
// They route to the prime's orch when none is live.
// `NotifyAsker` routes a hold notice to the orch the held agent's own question reached.
// `NotifyAskerHalt` routes a notice of a stopped session the same way.
// `PostAsProgram` signs a post as a lym program alone.
// `HubOrchs` lists every worktree an orch may run in, skipping a pair still being created.
// The root pre-run's installers wire notices to those routes:
// `InstallPushNotifier`, `InstallReconcileNotifier`, `InstallRunMailDropper` and `InstallLinkNotifier`.
// They serve fabric, the hub config reconcile, pairteardown and shuttle's account-link repair.
// The root pre-run installs them for every lym process.
package orchcli
