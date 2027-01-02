// Package orchcli is the CLI for the hub orchestrator:
// the long-lived session in the hub's prime worktree, or in any beam, that runs the task loop for the operator.
// `BeamUp` and `BeamDown` bring that session up and take it down.
// `RefuseMovedHub` refuses a hub that was moved or copied by hand, or whose move did not finish.
// `RecordUnfinishedMove` and `ClearUnfinishedMove` keep the record that tells of such a move.
// The bring-up of a worktree and the restart of its orch ask it first.
// The watcher's relaunch and the account move do not ask it.
// Its verbs host it as an interactive agent in a reed strand and cycle its context before it fills:
// `status`, `refresh`, `distill`, `withdraw`, `stop`, `rules` and the watcher behind them.
// The orch's procedure lives in its role text, not in this package or the launch prompt.
//
// # The orch in a beam
//
// Every verb runs only in the hub's prime worktree and in a beam.
// There is one orch per worktree, with its own files, strand and watcher.
// In a beam held by its own pawl run's landing, the orch starts alone, with a warning.
// A dobby, relay or runs strand that fails to start is a warning, never a stop.
// `BeamUpWorktree` brings up a worktree's dobby and its orch.
// `RestartOrch` stops a worktree's orch and brings it up again, and leaves its dobby running.
// `BeamUpOptions.SkipOrch` leaves the beam with its dobby and no orch.
// `BeamDown` removes the orch strand, ends the worktree's dobby, then the orch session's registered provider process.
// Each end is role-scoped, so no other process of the beam is signalled.
// The dobby's end marks the run loops below it for resumption by the worktree's next dobby, should one start.
// A step's failure does not skip the later steps, and every failure is returned.
// `OrchLive` reports whether a worktree's orch is live.
//
// # No start during a stop
//
// A stop of a worktree, `BeamDown`, and a stop of the whole hub each hold a lock of their own while they run.
// Meanwhile every start here refuses with `orchengine.ErrStopUnderWay`:
// `BeamUp`, `RestartOrch`, the account move and the watcher's relaunch.
// The watcher's dobby check reads a dobby that is gone as down on purpose.
// The lock goes with its process, so a stop that dies holds back nothing.
// `HubStopUnderWay` and `BeamStopUnderWay` tell a second stop that one is under way.
//
// # The role file and the handoff
//
// `BeamUp` records the orch session's id in orch's state and resumes it after a reboot, a `stop` or a dead strand.
// `stop` records the session's run as interrupted.
// That record keeps the run's directory, and the account the resume runs under, until that resume.
// `BeamUp` launches fresh from the last handoff, else the start stencil, when the session cannot be resumed:
// this machine holds no transcript of it, or it began in a tent and `tent.agents` no longer names the orch.
// A context cycle asks the session for a handoff, following `.lym/orch/note-template.md`.
// `lym orch refresh` requests a clear cycle and `lym orch distill` a compact cycle, whatever `orch.cycle_mode` says.
//
// # The orch's provider process
//
// After each launch `BeamUp` registers the session's provider process under the orch role.
// A resume the provider refuses because a live process holds the session ends the holder when the record names it.
// The report's warnings name a session that a fresh launch replaced, and why.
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
// The watcher's own restart does nothing when its strand was replaced or removed meanwhile.
// A refresh or distill keeps the session's process, so the account reaches the orch only at its next launch.
// `StartAccountMove` starts the hidden `move-account` verb detached, for a change of the orch's account setting.
// The verb waits for the process that started it to exit.
// It leaves the orch unmoved when that process still runs after the wait.
// It then relaunches the live orch whenever the orch's setting resolves to another account.
// An orch with no live strand is left to its next bring-up.
//
// # The cycle request
//
// `refresh` and `distill` write a request marker the watcher acts on at the session's next idle moment.
// A request made under a hub pause waits for the resume.
// `withdraw` removes a pending request of either mode in any phase and never refuses;
// it removes only the marker, never a started cycle's state.
//
// # The watcher leaves a beam it no longer owns
//
// A beam another machine owns loses its orch strand and its processes on this machine.
// While a hold this machine wrote covers the worktree's subject, a foreign owner leaves the strand up.
// The watcher ends every process this machine runs for the subject, except the dobby.
// It removes the strand even when that end failed.
//
// # The watcher relaunches an orch that was left
//
// An orch session ended in its pane, as with Ctrl+C twice, is relaunched by its watcher, in the prime and in a beam.
// The relaunch resumes the recorded session, so the orch keeps its conversation;
// it launches fresh from the last handoff only where `BeamUp` would.
// Its prompt has the orch tell the operator that the stop button on the prime's status bar ends the whole hub.
// In a beam it also has the orch say that the beam's stop button, `lym beam stop <slug>`, ends that beam.
//
// # The watcher starts its worktree's dobby again
//
// A watcher, the prime's or a beam's, checks once a minute whether its worktree's dobby is live.
// A dobby gone at two checks in a row, as one the kernel's OOM killer ended, is brought up again as `BeamUpWorktree` does.
// The orch is told once of that start or of why it failed, in a line signed as the DOBBY program.
// A dobby gone again before it read live is not started again, and the orch is told once more, naming the dobby's log.
// A start that finds the dobby live tells the orch nothing.
// The watcher re-execs onto a replaced binary only between two steps of the check.
// An exec during a step would cut a start halfway.
// A watcher re-exec or restart begins a new absence and may start the dobby again.
// A beam's dobby stays down, and the orch is told nothing, while a run holds the beam's entry, as its landing does.
// So it does while another machine owns the beam or the beam is root-driven.
//
// # Status restarts a dead watcher
//
// `status` gives a live strand with no watcher a new watcher.
// A dead strand gets none: `BeamUp` relaunches strand and watcher together.
// A restart never binds a watcher to a strand `stop` removes.
//
// # The orch rules
//
// A repository's orch rules are the heddle entry `repo-orch-rules`, aimed at heddle's `orch-prompt` target.
// They hold only what holds for that repository alone.
// `lym orch rules --from <file>` replaces that entry's text with the file's content; an empty file clears the rules.
// An entry under the slug `orch-rules` renders until that write, which removes it.
//
// # Config after a binary change
//
// No orch verb reconciles the hub's config after a binary change;
// `lym beam start` does.
//
// # The origin reconcile at bring-up
//
// With `BeamUpOptions.Prepare`, `BeamUp` runs the hub-scope origin reconcile from the prime.
// It runs it before it decides anything about the strand.
// So the orch never acts on a stale view of origin.
// A caller that already judged origin leaves `Prepare` false.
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
// Wherever a bring-up resets the orch state onto a session, it runs two rounds of withdraw and release on the orch strand.
// The first round runs before the bring-up starts or binds a session and before it removes the old strand.
// The second round runs after the reset state is saved, and catches a step an old watcher queued in between.
// A failure of the second round does not fail the bring-up;
// the error text is recorded in the orch state's `fresh_launch_failure`, which the watcher retries on every tick.
//
// # The session-start hook
//
// The orch run's context-after-compaction hook, the provider's,
// runs the hidden verb `lym orch resume-context` from the acting orch's own anchor.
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
// An orch may name any strand and any other strand only itself.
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
// `NotifyParentLasting` takes the same route with a notice that names no run,
// so the teardown of the pair does not drop it unread.
// `NotifyAsker` routes a hold notice to the orch the held agent's own question reached.
// `NotifyAskerHalt` routes a notice of a stopped session the same way.
// `PostAsProgram` signs a request as a lym program alone and posts it straight to its receiver.
// It passes the run relay by, since the relay hands a post on as quoted data.
// `ListHubPairs` sorts the hub's pairs into beams, task pairs and unreadable ones in one walk.
// `HubOrchs` lists every worktree an orch may run in, skipping a pair still being created.
// `InstallPushNotifier`, `InstallReconcileNotifier` and `InstallRunMailDropper` wire notices to those routes.
package orchcli
