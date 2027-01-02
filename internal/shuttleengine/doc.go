// Package shuttleengine runs one LLM agent as an interactive session and returns its result.
// A run serves one spawn, such as of a producer, handler or progress-judge, and yields its output files.
// shuttle owns which provider (via an engine), the prompt envelope, and what "done" means.
// It does not own panes, layout, or tmux mechanics: reed does.
//
// Every agent runs as an interactive tmux session, never headless `claude -p`;
// the constraint is economic (subscription coverage), not technical.
//
// The only channel in and out of a run is files:
// the prompt is handed to the provider as the launch argument (never typed into a live pane),
// and the agent writes its structured result to a file the caller reads.
//
// # Shuttle Provider-Seam Invariant
//
// The verdict/output contract is provider-invariant, which is what makes engines swappable.
// shuttleengine defines the Engine interface and its value types, and never imports a concrete engine implementation.
// Concrete engines import shuttleengine, not the reverse.
// Only internal/shuttleengines and an engine's own directory import a concrete engine.
// Nothing here names a tmux command or a Claude specific:
// panes are reed's vocabulary, reached only through ReedOps, and provider grammar is the Engine's.
// seam_enforcement_test.go enforces the import rule module-wide, in TestProviderSeamImportRule.
// UserSetupSource is the seam through which one engine hands another the user's Claude setup;
// only internal/shuttleengines wires a concrete source to it.
//
// # Engines
//
// An engine is a per-LLM adapter that launches and drives its provider as a tmux session.
// A Runner takes an EngineSet, configured by the `shuttle.engine` key.
// An empty engine choice means the set's default, and a started run's run.json records the engine's name.
// Every other operation on a run uses the engine its record names; stop and teardown use none.
// Every engine's Prepare runs CheckPromptEngine, which holds a spec to a prompt engine of that engine's own.
// A spec marked HandWrittenPrompt is exempt from that check.
// Optional engine capabilities extend the Engine interface, and Spec.Requires lists what a run requires of its engine.
// A refusal wraps ErrRequirementsUnmet; ModelKey.Wrap makes the message name the config key the model came from.
// shuttle.yaml carries no provider key but the neutral `shuttle.deny_python`;
// each engine's own config module holds the rest.
//
// # Geometry
//
// shuttle is told its anchor path and worktree root as plain strings at Runner construction, and derives neither.
// NewRunner serves hub geometry, where the anchor is the worktree root or a subdirectory of it.
// NewDetachedRunner serves standalone geometry, where the anchor is outside the worktree root it names.
//
// # Run directories
//
// Each run has a directory of its own under the root that `shuttle.run_dir` names, marked as made for a run.
// What the session's hooks write, the events file among it, lies in a folder of its own there, which HookDir returns.
// The launch files and run.json lie beside that folder, since only lym writes them.
// A start removes the old directories of runs whose strand is gone.
// It leaves every directory that neither the marker nor a run record shows to be a run's, whatever the root is.
//
// # Run outcomes
//
// A turn end without every output file never ends a run: Wait holds it on the same agent.
// Runner.SetReplyProbe tells a Runner how to ask whether a strand awaits the reply to a question it asked.
// While the run's strand awaits one, a turn end that would end the run or start its gate's evaluation is held,
// so the reply starts a turn in a live session; the hold sends no notice.
// The hold ends once no reply is awaited and the agent's pane reads idle.
// A run ends only as done, died, timeout, api-error or a mechanism failure.
// A died run whose session stood stalled on an API error when it died says so on Result.DeathCause.
// Result.APIError carries that error's text.
// An api-error run whose re-sends did not clear its stall says so on Result.DeathCause too.
// A hold never extends the run's deadline, and each Attach starts a fresh deadline.
// RunState.Outcome records whether a run ever ended, so "has this run already ended?" is a fact on disk.
// The run deadline counts awake, unpaused time.
// It counts no time a skill-load turn is held on an API error and no time the run waits out a usage limit.
// Nor does it count the time its session waits on a gate call of its own.
// Runner.SetGateWaits tells a Runner how to read those gate waits; a runner never told reads none.
// Nor does it count the time a gate closure reports it waited, on GateResult.Waited.
// A timed-out run keeps its strand, since its agent may still be live.
//
// # Tents
//
// Runner.SetTents tells a Runner how the agents of the kinds in Config.TentAgents start in tents.
// A runner never told starts no agent of a named kind.
// An engine offers to run its sessions in a tent through TentSessions;
// while any kind is named, an agent of a run on an engine without it does not start.
// A refused start matches ErrTentRefused.
// The end of a run removes the hub's variables that a start no tent came of left in the run's hook folder.
// A conversation that began in a tent is resumed only in one;
// the refusal matches ErrResumeNeedsTent, and a caller may start the work over on it.
// ReadOutsideAgents tells which agents of a worktree run outside a tent, each with the reason.
// It also returns the strands that its run records name.
//
// # Notices
//
// Runner.SetNotifier gives a Runner an optional one-line notifier; nil, the default, holds silently.
// An autonomous run (Spec.Interactive false) sends the parent a notice per held turn end.
// It sends another for a permission or input dialog lym cannot answer.
// The dialog's notice names the attach command with the path of the lym binary that runs the session.
// It waits until the provider has had time to end the dialog by itself.
// HeldNoticeAgent reads the held agent's strand name back from a held turn end's notice.
// A start whose prompt is still held busy after its last send notices the parent once, naming the strand.
// A session's first refusal of the turn sent again after a usage limit's reset sends one more.
// So does its first refusal of the skill load held before the prompt.
// An interactive run, a runner with no notifier and Spec.QuietHold hold the turn end silently.
// Agent-written text in a notice is delimited, cut, and stripped of control characters.
// A notice is never typed into a pane.
// Spec.DeadlineNotice warns a run before its deadline stops it:
// once the deadline is its Lead away, the parent gets one notice naming the limit's setting,
// and the session gets one typed line asking it to commit and write down its state.
// A deadline that then moves out by more than the Lead is warned about again once it is the Lead away.
// A notice changes no outcome, and a failure to send one is only logged.
// A reattach repeats no notice.
// A turn end is not notified when the parent has nothing to answer:
// a usage-limited one; one built from a waiting turn end with RequirementBackgroundWake;
// and one an operator instruction began.
// After the last of these the agent is typed one line per run naming its missing output files.
// That holds for every autonomous run, with or without a notifier.
// A turn end that is an API error across a detected sleep is first given one automatic continue line.
// A run with Spec.APIErrorRetries re-sends such a turn after a back-off, then ends OutcomeAPIError.
// A run with none re-sends it once after the stall has stood for a bound.
// It ends OutcomeAPIError once that re-send does not clear the stall, or when no re-send can be delivered.
// A usage-limit stall goes to the account switch as a held turn end's limit does.
// With no switch to take it, the stall is left standing.
// A turn end the engine marks ModelRejected ends the run OutcomeAPIError at once.
//
// # Pause
//
// Runner.SetPause tells the runner a pauserecord.Geometry; a runner never told one reads every target uncovered.
// A start waits at entry while a pause covers the geometry's slug, and starts nothing while held.
// A line typed into a session a pause covers is refused with a *PausedError, which wraps ErrPaused, and nothing is typed.
// Keys are not lines: an interrupt, an inject and the pause's own Esc are delivered under a pause.
// While a pause covers a run, Wait skips the deadline check, sends no notice and evaluates no gate.
// The first uncovered tick evaluates a gated arrival as if it had just arrived.
//
// # Account room
//
// An engine with the LaunchRoomKeeper capability holds a fresh start until an account has room for its session.
// A launch estimate set on the runner tells the engine how long the session is expected to run,
// so the engine can admit it only where the account's windows hold it to its end.
// A resume never waits.
//
// # Relaunch under another account
//
// An engine whose AccountSwitcher takes another account relaunches the run's session under it instead of holding.
// A run whose worktree is held to one account waits, and so does one no other account can take.
// Its usage-limited turn end, or skill-load turn, is held uncounted until the limit's stated reset.
// A limit that states none holds until UsageLimitFallback after it, and no wait lasts longer than seven days.
// The turn is then sent again once, and another limit starts another wait.
// The deadline counts none of the wait up to the reset, and a stop or a pause still acts during it.
// It counts the time after the reset, so a session that refuses the turn, as over a draft, cannot hold the run for ever.
// The parent is told of the first refusal.
// RunState.UsageLimitWaits keeps each wait, and Runner.UsageLimitWaitWithin reads them inside a window,
// so a caller that bounds the run by a deadline of its own extends that deadline as it does by the paused time.
// Runner.HoldAtUsageLimit gives a run that no Wait awaits the same wait, one call per poll of its caller.
// A relaunch keeps the run's run directory, strand and GUID, and changes only the process behind the strand.
// It launches from the spec the run was started with, also when the waiting handle attached.
// The run directory keeps that spec.
// The record carries RunState.RelaunchingAt while it happens, and an attach reads such a record as live within its bound.
// A failure of any relaunch step ends the run as a strand that died.
//
// # Opened and unawaited sessions
//
// Runner.Open opens a named interactive session with no prompt in a window of its own.
// It needs the SessionOpener capability, writes no run directory or run.json, and is refused while a pause covers it.
// Runner.StartSession starts a session that carries the rendered prompt and is never awaited.
// The Spec sets Unawaited and names no output file, and the caller stops it through StopStrand.
// The run record reads running until a stop ends it.
// A Spec that also sets EndsWithSession needs no stop:
// as an opened session does, its strand removes itself when the provider exits, and a resume drops it.
// A Spec with ResumeSessionID resumes that session through the engine's resume capability.
// When the run it names holds that session under an older id, the start resumes the newer one.
// Its ResumeRunDir names the run directory whose record holds the account the session ran under.
// The resume stays on that account.
// Once the resumed session is up, the run that directory holds is set aside.
// The new run's record keeps the session's first start, so the session's end reports its whole span.
// That span includes the time between the interruption and the resume.
//
// # Stop verb
//
// Run.Stop and Runner.StopStrand remove a run's strand after recording the stop in run.json.
// The record reads "stopped", a record-only terminal outcome that is never a Result.Outcome.
// A record already terminal keeps its outcome,
// and a record still reading running whose output files all exist keeps running, so a stop never hides finished work.
// The record is written first; a failed write leaves the strand untouched.
// Runner.StopFinishedStrand is for a run no Wait finalizes.
// In process it records such a run done when its output files all exist, and reports the session's end.
// A stop that removes the strand reports the session's end after the removal.
// So does a run whose own end removes the strand.
// A provider may write what a session cost only as its process exits.
// Runner.StopStepRuns and Runner.StopOrphanedStepRuns apply the same record-then-remove order to every run of a step.
// They record each stop as interrupted, since the step ended before the run's work did.
// Runner.RecordInterruptedStop records such a stop and leaves the strand to its caller.
// That caller removes the strand itself and resumes the session later.
// A run whose agent cannot be addressed is stopped only when its engine proves no process holds its session;
// otherwise it stays running and is listed under StepStopReport.Held.
//
// # Resuming an interrupted session
//
// A start resumes the session of its role's newest earlier run.
// It does so when that run declares the same output files and its session ended before its work did.
// A crash, a reboot or a killed pane ends a session that way.
// Such a run died, reads running with its waiter gone, or carries a stop recorded as interrupted.
// The resume needs the engine's SessionResumer capability.
// A resume check that refuses, as for a missing transcript, starts fresh.
// The resumed session takes no skill-load turn, and its prompt opens with a line telling it to continue its work.
// It names the skills the earlier run was launched with, when that run's directory records any.
// Once a start of those output files is up, the earlier run is set aside and never resumed again.
// Runner.RetireInterruptedRuns sets aside every interrupted run, for a deliberate restart.
// A run that timed out, ended on API errors or was stopped on purpose is never resumed.
//
// A provider may give a session a new id, as at a resume, while RunState.SessionID keeps the id the launch named.
// Every holder lookup of a run therefore takes the newest id its events name, and so does a wait on outstanding forks.
// The provider may leave earlier turns and forks out of the new session's record.
// The usage read and the fork audit therefore read the recorded id and every id the events name.
// They count a turn, a spawn call or a fork that several of those records hold once.
// An engine whose records cannot be joined reads the newest id's usage alone, so its reading may be short.
// A relaunch that resumes the session keeps the ids from before it in RunState.EarlierSessionIDs, which both read too;
// a relaunch that starts a new session drops them.
// The fork audit leaves out a newest id that shows no turn, unless the run's record holds it.
// Forks and usage of an earlier run that this one resumed are read only as far as a session of this run holds them.
// A resume takes the newest id a turn end names, else the recorded one.
// The provider keeps no transcript for a session that never took a turn.
// A live holder of a newer id than the resumed one refuses a resume that shuttle launches;
// the replay of a stored line makes no holder check.
// Only events past RunState.LaunchOffset count, since earlier ones may name a session a relaunch replaced.
// CurrentSessionRevival puts the resumed id into a strand's stored resume line when that line is replayed.
//
// # Attach
//
// Runner.Attach answers one question:
// is there a still-live-or-already-finished, never-terminated run for this exact output-file set?
// If so, it waits on that run instead of starting a second agent; a not-found answer is the caller's cue to start one.
// The attach spec decides how the run is waited on.
// It decides how the session is relaunched only when the run directory holds no readable launch spec.
// Output-file existence alone is not evidence:
// a bounce that re-runs a producer over present files looks like a finished run.
// An absent or unreadable reed state file and a Status() failure are errors, never found == false.
// Attach runs no orphan sweep;
// a caller must probe Attach before anything else that could sweep the directory it is looking for.
// Attach and AttachGated first remove the live strand of an earlier run with the same output-file set.
// Only a strand the probe judged respawn-eligible is removed; no other strand is touched.
// Runner.AttachIfLive is the same probe with the removal off.
//
// # Provider-neutral done-when list
//
// An ungated run's strand carries its output files as its done-when list,
// so a resume drops a finished agent strand instead of reviving it.
// A gated run's strand carries none, since its outputs existing does not mean its gate passed.
// An opened session and a run whose Spec sets EndsWithSession carry the exit marker their pane line writes.
//
// # Skill loading
//
// Spec.Skills names provider-neutral skills.
// A spec with a ConfigRole has that role's agents.yaml list put ahead of them.
// The function given to Runner.SetSkillFilter first narrows the ones the spec adds.
// shuttle loads them into a fresh session in one turn before the prompt, which needs the SkillLoader capability.
// A skipped skill never fails the launch; a load turn still open, or still refused, at the run's deadline does.
// A load turn that ends on an API error skips nothing: the launch holds with a back-off and loads the skills again.
// The deadline counts no back-off after an API error, but it counts the time a busy session refuses the load.
// Repeated API errors end the start as api-error, with Result.APIError naming the error.
// The prompt line is never typed into a session the API failed.
//
// # Pending prompt
//
// A launch that defers its prompt to a typed line (Launch.PromptLine) records the line in run.json as `promptLine`.
// Run.DeliverPendingPrompt types it when no turn has started on it,
// so a step that died between its skill-load turns and its prompt delivery still gets its task.
// Runner.PromptTaken tells a caller that does not wait on the run whether such a turn has started.
//
// # Cut-off starts
//
// A start holds a lock in the run directory, and its record reads `startPending`, until the start has finished.
// A session may have its task before then, since a launch line can carry the prompt.
// A pending record whose lock is free belongs to a start that ended without finishing, such as one killed midway.
// Runner.CutOffStarts lists such runs of the roles it is told, for a caller to end with StopStrand.
// A run whose strand a teardown or a stop failed to remove is listed too, whatever outcome its record holds.
//
// # Sending
//
// Every send into a session is verified: it waits for an idle session and types nothing until then;
// it confirms the submission landed rather than only that the text appeared.
// A send that stays held fails with a SessionBusyError wrapping ErrSessionBusy.
// A send that does not land fails with ErrSubmissionNotLanded.
// It wraps ErrUnlandedTextCleared too when the text was cleared from the input box, and a retry then types it again.
// A turn start seen after that clear means the text went out after all, so a send that starts a turn then succeeds.
// A draft the send cannot clear fails with ErrSentTextInDraft.
// An operator active in the pane holds the write, so the operator's own typing is never overwritten.
// Two sends on one run never type at once.
// Runner.SendConditioned gives one line to a session only while it is in a named state, and refuses at once otherwise.
// Runner.ClearSession and Runner.CompactSession use the same guarded path.
// So do Runner.ReloadPlugins and Runner.TurnOnRemoteControl.
// Runner.TurnOnRemoteControl and Runner.AwaitRemoteControl report a connection only once the provider records one,
// so a connection the provider refuses, such as by an organization's policy, reads as none.
// A command taken as a prompt fails with ErrCommandTakenAsPrompt instead of confirming.
// A command the pane shows queued behind a running turn is not taken as a prompt;
// the provider runs it once that turn ends.
// A retried clear or compact types nothing when the session has restarted for it since the earlier paste.
// Every interrupt sends its key only to a running turn;
// a pane with no running turn gets no key and ErrNoRunningTurn, and an open rewind picker fails with ErrRewindPickerOpen.
// When the session's state says a turn runs and the pane shows none, the interrupt sends no key either.
// It then fails with ErrTurnNotShown and logs the pane's text with its width and height.
//
// # Gates
//
// A gated run's GateSpec entries answer passed, failed or pending.
// A failed entry with budget remaining is re-prompted with one line.
// The line names the findings file, or is the entry's own Reprompt line.
// GateResult.Terminal finalizes the run at once with no re-prompt.
// A re-prompt held by a busy session spends no attempt.
// A strand that can take no keys resumes the writer's session in a fresh strand.
// The run directory and gate state are kept.
// A pending answer holds the run at a turn boundary without re-prompting or counting a failure.
// A deadline or liveness finalize evaluates each entry's optional Final closure in place of Gate.
// While an entry's closure runs, Runner.SessionIdle reads the writer's session busy.
// Runner.Send then refuses the session with ErrSessionBusy.
// So no line typed from outside starts a writer turn beside a gate fixer working in its worktree.
//
// # Background work
//
// A turn end with background work outstanding (EventWaiting) is judged by the output files and what is outstanding.
// A gated run with an output file missing holds it at once.
// An ungated run with every output file present finishes done.
// A turn end with a fork outstanding keeps waiting.
// The wait is bounded by the run's Timeout and the liveness check.
// lym kills no shell, since the provider reports no pid: strand removal ends the shells it can.
// AwaitAny waits on told paths and Runner.AwaitForks on a run's forks, each for a capped time.
// AwaitAnyEvery waits on paths at a caller's own period.
//
// # The forks' target
//
// Spec.ForkTargetDir names a git worktree the run's forks must leave unchanged.
// MarkForkStart marks the start of a span ahead of a fork, and Runner.AwaitForks marks its end.
// Forks spawned after such an end open a new span, so what the session does between two waits is in none.
// The audit of a done run compares each span and sets ForkAudit.Target; the policy over it is the caller's.
// It also names, per subagent, the edits the subagent made in the target with the edit tools, in a span or not.
// A span whose end was not marked is compared with the end of the run, and reported apart.
// An untracked file that came and went is no change but one of ForkTarget.PassedFiles.
// Such a file is there neither at the start of the first span nor at the end of the run.
// HEAD, the index and every tracked file must also be at that end as they were at that start.
// An engine whose tool hooks can tell a fork's call refuses the fork's writes as well.
// ForkReport leaves a refused edit out of its write counts, and marks each shell command call a hook refused.
//
// # Display marks
//
// Wait shows each Go-side wait in a WaitMarker file (`wait.yaml`) and in a pane mark ReedOps.SetWaitMark sets.
// Both exist only for display and status.
// No shuttle decision reads either, and a failure to write one changes no verdict.
//
// # Session state
//
// The optional SessionSignalParser capability reads the events file's hook lines as provider-neutral signals.
// An engine without it reads unknown, and the idle gate falls back to the pane probe.
// The session state is a shadow reading the wait loop never acts on.
// A session reads as asking until every open ask has ended.
// It then reads as a running turn, or as the turn end the first ask came after.
// An engine that reports no ask end leaves it asking until the turn ends or a new one starts.
// Output files are consulted first only among the output-derived states,
// so a finished run can read dead.
// The first consumer that acts on dead checks first whether all the run's output files exist.
// ReadAgentActivity, ReadSessionStates, ReadDialogWaits and ReadAgentWaits read files only,
// so a process that runs no shuttle may call them.
// ReadRunOutputs does too: it gives an agent the output paths its run's record holds.
//
// # Startup
//
// Start, StartGated, Run and RunGated issue a handle only once the provider is ready,
// with any one-time startup gate dismissed.
// A gate is confirmed only from a fresh capture that shows the caret on its accepting option;
// until then each probe only moves the caret.
// No caller outside this package probes readiness or plays gate keys.
// A not-ready provider is torn down and reported as ErrNotStarted from StartGated.
// A provider on its first-run setup or login screen is torn down at once and never launched again;
// its error matches ErrSetupScreen beside ErrNotStarted, and Result.SetupScreen marks the result RunGated returns for it.
// The error names the screen and, from an engine that is a SetupScreenGuide, the operator's step that clears it.
// A start that died with its strand removed is launched again in a fresh run directory.
// This repeats up to shuttle.start_retries times.
// A timed-out start and any failure before the strand registered are never launched again.
// Runner.AcceptStartupGate plays one step of dismissing the gate of a strand already live, such as one added by hand.
// `TestProviderSeamImportRule` pins that no production file outside this package calls it.
// A production caller is a new decision.
//
// # Carried operator instructions
//
// A start finds the newest unfinished run with the same role key.
// It appends that run's carried and operator instructions to the new prompt as one block.
// A start that resumes a session appends no block, since the session already holds those instructions.
// That holds whether its Spec names the session or the start resumes an interrupted one.
// Its run record still keeps them, so a later fresh start of the role carries them again.
// A done or live predecessor and an empty role key carry nothing.
// A Spec with NoCarryOver set has no role key, so it neither takes instructions over nor leaves any to a later start.
//
// ReadNewestTurn tells what started the newest turn of a strand's running run by the same reading:
// a text the operator typed, or anything else, such as the prompt or a send.
// A command that acts on the operator's word reads it there, since the session that runs the command cannot give it.
package shuttleengine
