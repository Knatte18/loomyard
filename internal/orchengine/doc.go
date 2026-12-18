// Package orchengine is the engine behind `lym orch`.
// It hosts the hub orchestrator as an interactive shuttle run in the prime worktree's reed session.
// The session is cycled before its context fills.
//
// The orchestrator is one long-lived Claude session that outlives any single context window.
// A detached watcher reads each turn end's context usage from the provider transcript.
// When usage crosses the configured threshold and the session is idle, the watcher has the session write a handoff;
// it then clears the session and resumes it from that handoff.
// A session is never cleared without a written handoff.
//
// # Verbs, and where they run
//
// `lym orch` runs from the hub's prime worktree or a beam only; every verb refuses elsewhere.
// `lym beam start` brings the orch up through `orchcli.BeamUp`, and `lym beam stop` stops it through `orchcli.BeamDown`.
// No orch verb starts it.
// A bring-up is idempotent and leaves one live orchestrator strand and one watcher bound to it.
// It never attaches a tmux client; `lym reed attach` is the only way into the session.
//
//   - status: reports the strand, the watcher and the persisted cycle state.
//   - refresh: writes a clear-cycle request, whatever the token count and `orch.cycle_mode`.
//   - distill: writes a compact-cycle request, whatever `orch.cycle_mode` says.
//     With no watcher live, both request verbs withdraw the marker again.
//   - stop: removes the orchestrator strand; the watcher notices and exits on its own.
//   - watch and resume-context: hidden verbs, not operator verbs.
//
// The verbs, the reed and shuttle wiring, and the strand-identity rules live in internal/orchcli.
// This package holds what sits behind the seam:
// the config, the stencil renders, the persisted state, the start's two decisions, and the watcher.
// It is told every path through Paths and derives none (Told-Geometry Invariant).
//
// # Start prompt order
//
// A start resumes the session State.SessionID records, with the restart pointer and no skill-load turn.
// The resumed session still holds the role and skills it read, so the pointer only says it was resumed;
// it names the role file only when the start's render changed a role file or the recorded phase lies inside a cycle.
// It names the role file too while State.RoleRereadOwed records a reread the session has not yet read.
// A launch whose pointer names the role sets that field, and so do a clear and a compaction;
// only a turn end showing that the session read such a pointer, or the session-start hook delivering it, clears it,
// so a pointer lost unread is named again.
// Only a launch with no session recorded, or whose resume failed to start, picks a fresh prompt (ChooseStartPrompt):
// the resume stencil pointed at State.LastHandoff when that file exists, else the start stencil.
// A PendingHandoff is never chosen, since an aborted cycle may have left it partial.
//
// Every fresh launch prompt is a one-line pointer to the orch role file, which RenderRoleFile renders to Paths.RolePath.
// The role's text is built into the binary (`contracts/orchrole`); no board copy exists, so no hub can edit it.
// Each render reads what the orch's worktree has active through the Paths seams, so each orch reads only that:
// the role points to a request mail's on-demand file only while Paths.Requests reports the mail can reach the orch,
// and otherwise says what to read for a mail from a run released after the render.
// The render is the same at every autonomy level: the role carries no level's answer;
// the orch reads its level and the table through `lym beam autonomy`,
// and the run relay's or the autonomy module's mail carries the instruction a level asks for.
// RenderRoleFile deletes a copy of an on-demand file an earlier release rendered and this one no longer does.
// HubRole renders the role for a reader of the whole hub, and it points to every request mail's on-demand file.
// It also lists the on-demand files the role names, each with the event that sends the orch to it.
// The role file carries no command list and no repository rules:
// it sends the session to `lym help index`.
// A repository's orch rules reach the session through heddle's `orch-prompt` target.
// Every delivery re-renders its file first, so a stencil edit or a new binary applies from the next delivery.
// A render failure makes a start refuse, a note request change nothing, and a clear abort the cycle.
//
// DecideStart maps the strand and watcher liveness pair onto the branch `start` takes:
// already running, spawn a watcher, or relaunch.
// A dead or absent strand always relaunches.
//
// # Permission mode and subagents
//
// The orch run's spec carries `permission_mode: bypass`, the only accepted value.
// LoadConfig resolves an empty value to `bypass` and refuses any other, so each verb refuses before any pane is touched.
// Under `bypass`, the orch session and every subagent and fork it spawns run every tool with no permission prompt.
// The spec also allows the Agent tool and forks, with the fork-context `lym webster` guard still installed.
//
// # Cycle mode
//
// `orch.cycle_mode` is `compact` or `clear`, and an absent or empty value is `compact`.
// `compact` keeps the session id and the Remote Control link; `clear` runs the handoff, `/clear` and resume cycle.
// `orch.cycle_mode` picks the mode of an automatic cycle;
// an operator request carries its own mode, recorded in State.CycleMode.
// Both modes write the note first, and neither clears or compacts before the note gate has passed.
//
// # Remote control
//
// While `orch.remote_control` is on, every orch session starts with the provider's remote control on.
// This covers every launch and resume lym makes.
// It is off unless the operator sets it, so lym never turns remote control on by itself;
// the RC button of a pane turns it on for one agent.
// The reinterpretation FlagRemoteControlDefault flags a hub file that set no value before the default turned off.
// The hub's orch hears of it once.
// Config.RemoteControlSessionName fills the `orch.remote_control_name` template;
// `{machine}::{name}` is the cross-machine address creel uses.
// orchengine records no remote-control state.
//
// # The watcher
//
// Watcher.Run holds watch.lock for its whole life, so at most one watcher runs per prime;
// a second one exits with ErrWatcherRunning.
// On SIGINT or SIGTERM the watcher records State.WatcherStopping,
// and `start` waits for a stopping watcher through WaitWatcherGone instead of reading it as live.
// Too many consecutive tick errors end the watcher, with the reason in State.WatcherExit.
// A tick saves State only while the record still names the strand it loaded,
// so a watcher never overwrites the binding a concurrent `start` recorded.
// Provider and reed interactions go through the Session seam, and deliveries into the orch go through the Creel seam.
// The watcher types into the orch pane only for the hub pause's guarded interrupt.
//
// A watcher told a ConfigReader through WatchConfig takes up a changed orch.yaml at its next tick, with no restart.
// A file that does not load leaves it on the config it has, logged once until the file loads again.
// A cycle already running keeps its mode and trigger and goes on under the new timeouts.
// The thresholds in force are recorded in State, and `lym orch status` prints them beside the configured ones.
//
// A watcher told an OwnerWatch through WatchOwner ends every process this machine runs for the beam, the dobby excepted.
// It does so once the beam's owner is another machine.
// It then stops the orch strand and ends as done, even when the end failed.
// A foreign owner stops nothing while OwnerWatch.UnderAdopt reports an adopt hold this machine wrote in Bolt.
//
// WatchDobby is the watcher process's check of the dobby of its worktree, run on a goroutine of its own beside Run.
// It reads whether the dobby holds its lock every DobbyWatch.Every.
// A dobby that reads not live at two reads in a row is started again, once per absence,
// and the orch is told once of that start or of why it failed.
// A dobby gone again before it read live is told of once more and not started again.
// A start that finds the dobby live tells the orch nothing.
// The check's state lives in memory, so a watcher re-exec or restart may start the dobby once more.
//
// # Idle rules
//
// In phase idle the watcher picks the trigger of a cycle in a fixed order:
//
//   - hard: a known context reading at or over `orch.threshold_tokens`, the hard cap.
//     A hard cap a failed compaction holds yields to a pending request.
//   - requested: a pending cycle request.
//   - soft: a known reading at or over `orch.soft_threshold_tokens` and below the hard cap.
//     The soft trigger posts its own handoff stencil, which offers the session a `defer` reply.
//
// The trigger is recorded in State.CycleTrigger before the cycle's first phase is entered.
// A context reading that cannot be taken is unknown and never triggers a cycle by itself.
//
// The request marker is JSON holding the mode and the request time.
// A pending request at least the handoff timeout old is removed with a log entry, and nothing is acted on.
// A marker that does not parse counts as that old.
// The age excludes the time a hub pause held the watcher's cycle machine.
//
// Every writer and remover of the marker holds the orch state lock,
// and the watcher removes only the request it read.
// A marker that changed since the tick's read leaves a requested start idle.
// A cycle satisfies a same-mode request made during it, and leaves a request of the other mode pending.
//
// A hard or requested cycle acts only when all of these hold:
//
//   - The newest event read is a turn end, EventStop or EventWaiting.
//     A requested cycle after a compact that never completed needs none while no event was read since,
//     since no turn end may follow the abort; creel's idle check still guards the pane (State.RestAfterAbort).
//   - That event was first read at least the idle grace ago.
//     A requested cycle waits no grace, and creel's own idle check still guards the pane.
//   - Creel grants the watcher's hold on the orch strand.
//     A refusal starts no cycle on that tick and is recorded in State.Stuck.
//
// A soft cycle holds the same gates with `orch.soft_idle_s` in place of the idle grace;
// State.LastDeferral must be zero or at least `orch.soft_idle_s` before now.
// A hard or soft cycle first re-reads the context through the newest turn end.
// It fires only if the reading still meets the threshold.
// A requested cycle is not re-read.
//
// # The cycle
//
// The watcher saves State before every side effect, so a restarted watcher resumes from it.
// The persisted phases in clear mode are idle, handoff-requested, clearing and resuming;
// compact mode uses idle, handoff-requested and compacting.
//
//   - handoff-requested: the note request is posted as creel mail naming a new timestamped file under handoffs/.
//     The gate passes at a turn end, read since the phase began, with the requested note file existing and non-empty.
//     A note the orch extends later is cycled on the version present at the first qualifying turn end.
//     A `defer` reply declines a soft cycle whose note is still unwritten and sets State.LastDeferral.
//     In a hard or requested cycle it is refused by mail that asks for the note again (State.DeferRefusal).
//     The gate then waits for a turn end after the orch read that mail, since the mail starts or continues a turn.
//     A refusal still unread when the gate passes is withdrawn, so it never reaches the cleared or compacted session.
//     The phase times out at the handoff timeout, counted from the orch's read of the note request;
//     a refusal does not restart that clock.
//   - clearing: `/clear` is injected once the resume prompt has rendered; creel types it at the orch's next idle.
//   - compacting: LastHandoff moves to the note, and `/compact` is injected with a focus stencil as its argument.
//     A compaction ends without a turn end, so the phase searches the transcript for a compaction boundary.
//     A boundary after the phase was entered completes it and enters the reload sequence.
//     A boundary found while the `/compact` inject is still queued means the session compacted itself;
//     the watcher withdraws its queued items so a second compaction never follows.
//     With no such boundary, the compact never completed, as when the operator interrupts it.
//     A turn end read after the `/compact` was typed returns the phase to idle with `the compact ended without completing`;
//     past the handoff timeout it returns with `compaction timed out`.
//     Either abort holds the automatic triggers for `orch.soft_idle_s` and lets a pending request start next.
//   - resuming: the reload sequence, ending at the resumed session's first turn end.
//   - idle: every return, completed or aborted, releases the creel hold.
//
// The guarantee holds through every restart:
// nothing can reach `/clear` or `/compact` before the named note exists, non-empty, at a turn end of the note phase.
// LastHandoff moves only when a cycle passes that gate.
// A step with a saved id has its outcome read from creel and is never sent again;
// a step with none is looked up in creel's journal and sent only when creel journaled none.
//
// # The reload sequence
//
// `/clear` and a compaction both lose the role, and neither leaves a session that can be relied on to follow its skills.
// A request to load them in context text, such as a compaction hook adds, is not acted on;
// a typed user turn is.
// The sequence runs these steps, each one creel inject with the pending step persisted first:
// plugins, a skills step with an optional retry step, then the one-line pointer.
// The skills step loads the orch role's skills from agents.yaml, the list a fresh launch loads.
// It types the one-turn load message every starting run gets, and classifies its turn the same way.
// Every step times out from its first queueing; a plugins or skills step is then skipped,
// and the pointer step returns to idle with `resume timed out`.
// A skill the provider does not know, or the model did not load, is skipped with a logged cause.
// A turn end counts for a step only if its hook-side time is after the inject's sending, in whole seconds.
//
// The sequence has three entry points:
// after `/clear`, after a compaction the watcher ran, and after an auto-compaction.
// An auto-compaction is found in idle as a main-chain compaction boundary after State.CompactionBaseline.
// It has exactly one turn end after it; the pointer then names no note.
// A `/compact` the operator types writes the same boundary, so it is found and reloaded the same way.
// A fresh launch sets the baseline to the launch time, so no boundary reloads twice.
//
// The provider's session-start hook can deliver the pointer itself after a compaction:
// the hidden `lym orch resume-context` verb renders it through ResumeContext and writes the delivery mark, `resume-mark`.
// The pointer step injects nothing for a mark that carries the pending pointer's text.
// That mark must be dated at or after State.PointerMarkSince.
//
// # The .lym/orch/ layout
//
// Everything orch writes lives under the prime's `<anchor>/.lym/orch/`, declared once in internal/orchcli/paths.go.
// state.json carries the orch session's id and outlives `lym orch stop`.
// handoffs/ holds one file per cycle.
// The one State.LastHandoff names is kept, and `lym cleanup --apply` removes the rest.
//
// # Presence
//
// While the machine's presence is slack, each pointer carries a presence line.
// The caller's Paths say where the presence is read from.
//
// # The creel seam
//
// The watcher reaches creel, the hub's message and inject daemon, through the `Creel` interface.
// That interface sits beside its `Session` seam.
// `orchcli` implements it over the creelcli Go client signing as the `ORCHWATCH` program.
// The engine imports no creel package.
// Another module tells the orchestrator about a change by posting creel mail to its strand (PATTERN-reed-panes);
// it never types into the orchestrator's pane.
//
// # Delivery through creel
//
// Every step of a cycle reaches the orch as a creel post or inject,
// and the watcher holds the orch strand in creel while a cycle runs.
// The step is persisted in State.Pending before it is sent,
// so a restart adopts a journaled step instead of sending it twice.
// A creel failure, an unreachable daemon or a refusal is recorded in State.Stuck and holds the cycle;
// it never ends the watcher.
// A phase belonging to another strand is reset to idle, withdrawing the watcher's queued items to the orch strand.
// A start withdraws around a fresh launch, as the orchcli package documentation describes;
// State.FreshLaunchFailure keeps a failed release or second round, and the watcher retries it before anything else.
// A watcher that dies mid-cycle leaves a hold that lapses within `cycleHoldDuration`.
//
// # Hub pause
//
// A watcher told a PauseWatch reads the pause record on each tick; a slug entry never covers the orch.
// While a live hub entry stands, no context cycle starts or advances.
// At the entry's grace end, a busy orch is interrupted through shuttle's guarded interrupt.
// It is interrupted once more after the settle time.
// This is the one keystroke the watcher types.
// After the entry is resumed, an orch it owns gets the resume line once, posted as creel mail.
//
// # Usage limit
//
// The orch shares the account's usage limit with every session it watches.
// A usage-limited turn end records State.UsageLimitAt, State.UsageLimitResetsAt and State.UsageLimitWakeAt.
// While the limit stands, the watcher starts no cycle.
// It renews its creel hold so no other sender's mail reaches the orch.
// After the wake time it injects a line telling the orch to run `lym tender revive`, repeating until the orch answers.
// The first turn end that is not a usage limit clears the record and releases the hold.
//
// A watcher told a `WatchRestart` asks Session.SwitchAccountOnLimit first and calls OrchRestart.Resume on a switch.
// A refused resume calls OrchRestart.Fresh; a failed restart ends the watcher.
// A restart whose strand was replaced or removed meanwhile launches nothing.
//
// An idle watcher told a `WatchRestart` also asks Session.TentingChanged, at most once per half minute.
// It calls OrchRestart.Resume when the orch's session runs inside tenter where a launch now would not, or the other way.
// A session whose run record keeps it outside tenter never reads as such, so the switch restarts nothing for it.
// It waits until Session.SessionIdle reads the session idle, so a turn in progress ends first.
// A move into tenter can fail: tenter refuses it, or its session could write or redirect a guarded path.
// Such a move comes back as a failed comparison.
// That is logged and restarts nothing.
//
// # A session ended in its pane
//
// Leaving the orch session, as with Ctrl+C twice, ends it in its pane and leaves the strand tracked: StrandExited.
// A watcher told a `WatchRestart` then relaunches the orch, the prime's and a beam's alike, through OrchRestart.Exited.
// The relaunch resumes State.SessionID's session, so the orch keeps its conversation,
// and it launches fresh from State.LastHandoff only where this machine holds no transcript of that session.
// RenderExitRelaunchNote joins either prompt.
// The relaunched orch so tells the operator how to end the beam and the whole hub.
// State.ExitRelaunch records that the session came from such a relaunch.
// A later restart of it joins the note to a fresh launch's prompt and keeps the mark.
// OrchRestart.Fresh after a resume the session refuses at its first turn end is such a restart.
// A note that cannot be made is left out of such a restart, which goes on and keeps the mark.
// A new session id on the same strand, as after a `/clear`, drops the mark.
// A beam's owner check runs first, so a beam another machine owns is stopped instead.
// A session that ended within a minute of its launch is not relaunched, so a session that cannot stay up never loops;
// the watcher ends then, as it does after a failed relaunch.
// A strand reed shows down, as after `lym orch stop` or `lym beam stop`, ends the watcher.
//
// # Binary re-exec
//
// A watcher told a `WatchBinary` check re-execs onto a replaced binary, only at a restart-safe tick:
// the state is in phase idle and no live hub entry stands.
// The watch lock does not survive the exec, so a start may spawn a second watcher in the gap;
// the loser exits as already running, and exactly one watcher remains.
// `lym orch watch` reaps inherited children through `proc.ReapInheritedChildren` before it starts anything.
//
// # Continuing after a reboot
//
// After a reboot, a `lym orch stop` or a dead strand, a start resumes State.SessionID's session with the restart pointer.
// A start records the id of every launch and the watcher keeps it current across `/clear`.
// A start also records the run directory of every launch, State.RunDir, and the resume names it,
// so the resumed session stays on the account that directory records.
// State lives under the worktree's `.lym/orch/`, so the id stays on the machine that ran the session.
// A resume refused because a live process holds the session ends that process when it is this worktree's own orch.
// A holder the orch's start did not register in `internal/runproc` refuses the start.
// A resume refused because this machine holds no transcript of the session launches fresh.
// It launches from the last completed handoff, else the start stencil, and the report names the session it gave up.
// Every other failed resume fails the start, which launches nothing fresh.
// With no session recorded the start launches fresh the same way.
// A fresh orch otherwise comes only from `lym orch refresh` on a live orch.
//
// # Residuals
//
//   - Creel mail handed over between the handoff turn's end and `/clear` is lost from context like any text of that turn.
//   - The transcript and Stop-payload shapes are Claude Code internals, so usage degrades to unknown rather than failing.
//   - In clear mode, reed's resume path replays the launch's `--resume <session-id>`,
//     so after a cycle a reed server rebirth resumes the pre-clear context, and a start then resumes it too.
//
// # Open risks
//
//   - A background task survives `/clear`: its completion notification reaches the resumed session.
//   - A visible plain run in the prime shares the orch pane's window and can squeeze it too short to draw an input box.
//     The idle check then fails and holds every cycle step until the pane is tall again.
//   - The recorded session id is right only while the provider names the parent session id in a subagent's or fork's hook lines.
package orchengine
