// Package shuttleengine runs one LLM agent as an interactive session and returns its result.
// Callers invoke it once per spawn to run a producer, handler or progress-judge and get its output files back.
// shuttle owns which provider (via an engine), the prompt envelope, and what "done" means.
// It does not own panes, layout, or tmux mechanics: it asks reed for a strand and drives the LLM in it.
//
// Every agent runs as an interactive tmux session, never headless `claude -p`;
// the constraint is economic (subscription coverage), not technical.
// This is why the whole proc -> reed -> shuttle stack exists instead of a plain headless exec.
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
// A Runner takes an EngineSet, which internal/shuttleengines builds from the `shuttle.engine` key.
// Start and Open resolve the choice's Engine, an empty one meaning the set's default, and record the name in run.json.
// Every other engine-consulting operation resolves the engine its run's record names;
// an unregistered name is refused, except in stop and teardown, which resolve no engine.
// Every engine's Prepare runs CheckPromptEngine, which refuses a spec whose prompt engine is another engine's or unset.
// A spec marked HandWrittenPrompt, which only `lym shuttle run` sets, passes.
// Optional engine capabilities extend the Engine interface, and Spec.Requires lists what a run requires of its engine.
// A refusal wraps ErrRequirementsUnmet; ModelKey.Wrap makes the message name the config key the model came from.
//
// # Geometry
//
// shuttle is told its anchor path and worktree root as plain strings at Runner construction, and derives neither.
// NewRunner serves hub geometry, where the anchor is the worktree root or a subdirectory of it.
// NewDetachedRunner serves standalone geometry, where the anchor is outside the worktree root it names.
// Construction validates the pair, and every public method refuses on an unusable one,
// so a swapped or relative pair fails loudly instead of succeeding against the wrong tree.
//
// # Confinement
//
// While tenting is on, every session a Runner launches, started, relaunched or opened, runs inside tenter.
// A run whose Spec sets OutsideTenter is the exception, since its record keeps that:
// its launches, its restarts on a change of the switch and its strand's revivals stay outside tenter.
// tenter runs as the lym binary's own `lym tenter` verb, on Linux alone.
// The session's launch and resume lines run as `lym tenter run -- sh -c '<line>'` from the pane's working directory.
// In a hub every session reads the one policy in `_tenter/` in the hub's Bolt checkout, named by `TENTER_CONFIG_DIR`,
// so a `_tenter/` in a worktree is never read.
// The paths a policy names by placeholder differ between machines.
// So each is passed by `--set` as the value of its placeholder, for the placeholders the policy declares alone:
// `worktree`, `records` (the records worktree paired with it) and `bolt`;
// `hub_dir`, the hub directory that holds the Bolt checkout, the prime and every task worktree;
// `git_dir` and `records_git_dir`, the git directories of the worktree and the records worktree;
// `git_common_dir` and `bolt_git_common_dir`; `lym_bin_dir` and `tenter_bin_dir`, both the lym binary's directory;
// `git_shim_dir`, the directory holding the lym binary's `git` script;
// `lym_temp`, lym's per-user temp root; `creel_dir`, creel's socket root under it;
// `account_dir`, the confined config directory of the account the start runs on, which holds a stand-in login;
// `agent_cache`, the hub's agent cache;
// and `login_file`, that account's real login file, which the policy's trusted route reads and no grant reaches.
// The policy's private `/tmp` and home give a session its temporary files.
// Code started from inside a tent runs in a nested start, which tenter gives a directory of its own under that `/tmp`.
// Such code takes an empty directory under the temp root in place of the account's config directory.
// That directory lasts as long as the starting process's own run directory.
// Each directory under the temp root is created when absent.
// So are Bolt's `.lym/config/`, the gate's prebuilt binaries and the farm listener's directory.
// A policy names those read-only, and tenter refuses a start without them.
// The hub's agent cache, one directory per hub under `~/.cache/lym-agent/`, is created when absent too.
// A policy that does not declare `agent_cache` refuses the start until the operator acts.
// So does a link where that directory belongs.
// Both refusals halt the run for the operator.
// A check start of tenter from the same directory comes before each launch.
// A start tenter refuses fails the launch with `lym tenter approve` as the operator's way forward, and no session starts.
// A refusal for a missing layer names that layer and `shuttle.tenting` off as the way forward.
// Where the policy requires every layer, those replace the approval;
// where the layer was enforced at the approval, the approval stays beside them for a policy that does not require it.
// A policy not approved, or approved on a layer missing now, is refused.
// A policy changed by a pull therefore stops the next launch until the operator approves it.
// The host runs a session's commits under the hub's host git policy.
// While that policy is missing or not approved, a launch, revival or restart into tenter in the hub is refused.
// A worktree root that holds no git checkout has no host git, so a start from it is not refused for the policy.
// The refusal names that policy's directory and how the operator installs and approves it; lym does neither itself.
// A code run starts no session and does not need it.
// The check start also probes, from inside tenter, the paths lym runs or trusts outside every tent.
// They are the files of the engine's account, such as a Claude account's plugin tree and settings;
// Bolt's `_lym/config/` and `.lym/config/`; lym's install directory, which the daemons execute again;
// the gate's prebuilt `lym` binaries, which other sessions' gate runs execute;
// lym's per-user state directory, whose git hooks and launch scripts lym's unconfined programs and a pane's shell run;
// and the git config and hooks of the worktree's repository and of the records store, which Bolt is a checkout of.
// They also include the strand identity directory and the broker run directory under lym's per-user state directory.
// The user's tmux socket directories and reed's socket directory are included too.
// In a hub that records a shortname they include creel's hub socket directory.
// So are the worktree configs of the worktree's checkout and of every checkout of the records store.
// A missing worktree config is probed only where its repository's config turns `extensions.worktreeConfig` on.
// A path the session could write or redirect fails the launch, and no session starts.
// It can redirect a path reached through a symbolic link in a directory it could write.
// The error names each such path and the grants file to change.
// The probed paths also hold the git shim root and the root of the host git policies.
// For a linked worktree they hold its code store's `objects`, `refs` and `logs` too.
// In a hub they hold the records store's, which Bolt is a checkout of.
// Only the host writes these for a tented session.
// The shipped agent policy lets a session write none of them, so a policy that does differs from it.
// The error names that policy's copy over the start's grants file and `lym tenter approve` as the way forward,
// and a report of the error where the approved policy already is the shipped one.
// The check start also probes for reading the npm config files of each Node install fnm keeps under the user's home.
// They are the install's `etc/npmrc` and `lib/node_modules/npm/npmrc`, and such a file can hold a registry token.
// A readable one refuses the start, naming the file, for the operator to remove it or turn `shuttle.tenting` off.
// A launch or revival in the prime is refused whatever the probes find, and however tenter's check start fails:
// the prime's git dir is the code store's common dir, which the policy's grant on a checkout's git dir writes.
// That error names the host shell or `shuttle.tenting` off as the way forward.
// A directory also counts when a directory or regular file at any depth beneath it could be written,
// so a write grant on one plugin's install directory or on `hooks/pre-commit` fails the launch too.
// A link the engine shares into the account's directory, such as a Claude account's plugin tree, is no such path:
// the tent may write that directory, so lym guards the link itself.
// The launch refuses while such a link does not name its shared entry, and probes the shared entry in place of the link.
// A revival puts them back too, and with the switch on refuses on one that still names something else.
// The links are checked again when a run finalizes and when it relaunches its session.
// They are checked too when the stop verb or `lym reed remove` removes a strand.
// Then each link a session inside tenter removed, replaced or retargeted is linked to its shared entry again.
// That is logged and noticed, naming the session, the link and what stood there.
// The notice goes through the runner's notifier, or the one InstallLinkNotifier installed for a runner with none.
// A host session started on the same account while a tented one has a link replaced is not guarded.
// A check start made outside every tent then runs a second start from inside tenter.
// It connects to a canary socket it makes in each tmux socket directory and in reed's.
// It connects too to each socket listed there and to reed's server socket,
// and it binds a socket in each guarded socket and state directory.
// A start that reaches any of them is refused, naming it and the grants file to narrow.
// A revival and a code run resolved outside a tent are checked and refused the same way;
// one resolved inside a tent makes no such check, since it reaches no more than the outer tent.
// A start tenter lets go on without some layers is logged at Warn and noticed through the runner's notifier.
// A launch under a policy that holds a `git_check` section asks reed for a pane that runs in a scope of its own.
// tenter freezes and kills such a session through a child cgroup of that scope;
// reed refuses the launch when the scope cannot be started, and the session never starts uncapped.
// A trailing exit of the pane's shell, and the lines that end an opened session's strand, stay outside tenter.
// With the switch on and no lym binary to run tenter, the session starts without tenter after a warning.
// With the switch off, every session starts unconfined.
// Tenting has four states, which Config.TentingState answers: on, shim, off and n/a.
// State n/a is a kernel that cannot enforce tenter's file grants, one without Landlock at the ABI tenter needs,
// or a host tenter does not run on.
// There every session, revival and code run starts unconfined whatever the switch says.
// No check start, guard, prime refusal or warning applies, and a change of the switch restarts no session.
// The switch is read again at each launch, and the run record keeps whether the session's launch ran inside tenter.
// A waiting run compares that with the switch at most once per half minute.
// When they differ, it resumes the session in its strand once the session is idle, under the switch's new value;
// Runner.TentingChanged answers the same comparison for the orch's watcher.
// A restart into tenter gets a check start of tenter before anything is stopped.
// It probes the engine's paths the session's latest launch recorded beside lym's own.
// A refusal leaves the session running as it is.
// So does a guarded path the session could write or redirect, or a socket it could reach.
// A restart out of tenter at shim likewise gets the check of a launch with the git shim first,
// so a missing or unapproved host git policy leaves the session running inside tenter.
// Any of these is noticed through the runner's notifier.
// An account the worktree resolves to since that launch is first probed at the restart's launch.
// A session opened with no run record is not compared.
// A session whose record names no session, or whose engine resumes none, is never restarted.
// A tented session holds a stand-in login, so its turns end on a failed login once its account's real login lapses.
// When the engine marks such a turn end AuthFailed and is a LoginRenewer, the run renews the login.
// The renewal runs only when the waiting process is outside every tent.
// A login renewed inside one cannot be stored.
// It then resumes the session in its strand, the way a change of the switch does.
// A login that is not renewed leaves the session running, and the turn end is handled as any other API error.
// The renewal is tried again at most once per tentingCheckEvery while that turn end stays pending.
// That is noticed through the runner's notifier once, until a renewal succeeds.
// A session may fail its login again before it ends a turn.
// It is then restarted again only when the login holds a token other than the one the restart resumed on.
// The run's record keeps the restart and the notice, so a Wait that attaches anew repeats neither.
// A tented session that fails its login during a start's load turn is noticed the same way and not renewed;
// the start retries the turn as it does on any API error.
// No run renews a login ahead of its expiry: the prime's dobby does that for the real login of each account.
//
// RevivalWrap is the rewrite of a stored pane line that a resume or relaunch outside a Runner replays.
// The stored line lies where the session can edit it, so a tenter wrap read from it is never trusted:
// a wrap it opens with is removed, and the line is wrapped again under the switch and the policy read at that moment.
// The caller's filter edits the line between the two, where no wrap's quoting holds it.
// An empty line, or one that only exits the pane's shell, is replayed with no check start and no wrap.
// While tenting is on, the whole replayed line runs inside tenter.
// The exception is a strand whose run record keeps its session outside tenter.
// Its line is replayed as with the switch off.
// Inside tenter, the line includes the steps that end an opened session's strand.
// Only a trailing exit of the pane's shell stays outside.
// A shuttle config that does not load, or a check start tenter refuses, replays nothing.
// Nor does a revival the hub's host git policy refuses.
// A shared account link that cannot be put back replays nothing while tenting is on.
// The rewrite also answers whether the strand's pane must run in a scope of its own, from the policy read at that moment.
// A revival that starts a session also records in the strand's run record whether that session runs inside tenter.
// A strand with no run record records it in its opened session's record, when it has one.
// A record that cannot be found is logged at Warn and the revival goes on.
// A record that cannot be written fails the revival when the session starts without tenter.
// It is logged at Warn when the session starts inside tenter.
//
// Runner.RequireTenter and RevivalWrapRequiringTenter are the required-tenter mode.
// With the switch on or at shim and no lym binary, a launch or revival then fails.
// The error names the way forward, and no session starts without tenter or the git shim the switch asks for.
// With the switch off, sessions still start unconfined.
// Runner.RelaunchUnderAccount relaunches a held strand's session under the account its worktree resolves to now.
// It finds the strand's run from its run record and waits the run to its end.
//
// A policy may declare the `account_dir` and `login_file` placeholders, and one that declares the first declares both.
// A start inside tenter then fills them with the confined config directory and the real login file of its account.
// The session there holds a stand-in login, so it holds no real token; the policy's trusted route reads the real one.
// The runner tells the engine through Spec.Confined that a launch runs inside tenter,
// so the engine starts the session on the confined directory, and its resume checks read the same directory.
// An engine's TentAccountReader reads that account, and makes its confined directory ready for the start.
// A launch runs on the account its own launch record names.
// A revival runs on the account of the shuttle run its strand's guid finds.
// A code run runs on the account of the run of the strand that its session's name finds in reed's state.
// With no run, a revival or code run of an opened session runs on the account that session launched on.
// An open records its strand's guid beside the session's launch files, which is how it is found.
// A strand or code run shuttle neither ran nor opened runs on the account a fresh launch takes now.
// A start that needs the account and names none, or names one the machine does not register, refuses.
// The program inside tenter gets the variables the engine gives every start there, and the account's own.
// It gets the tent settings of the hub's language, which place build and package caches in the hub's agent cache.
// It also gets a shell level, so no non-interactive bash it starts on a socket reads the user's ~/.bashrc.
//
// A session's program also gets the lym binary's git shim directory first on PATH.
// `tenting.GitShimDirEnv` names that directory.
// So the `git` that the program and those its shells start find is the shim.
// The rest of a launch's PATH is lym's own, with every link resolved and missing entries dropped;
// a revival keeps the pane's.
// Code lym runs gets lym's PATH resolved the same way with every shim directory removed, and no such variable.
//
// The switch's third value, shim, starts a session outside tenter with that same shim directory first on its PATH.
// The session gets the shim, worktree and code store variables a tented session gets, through `tenting.ShimLine`,
// so the shim sends its git writes to the code store through the strand broker as it does inside tenter.
// Nothing confines the session: a call of the real git by its path skips the shim.
// A start at shim checks the hub's host git policy as a tented start does, since the broker's git runs under it.
// A session of the prime's checkout gets no shim, since the broker runs no git there.
// Neither does a run whose Spec keeps it outside tenter.
// Code lym runs, and every rule that asks whether tenting is on, take shim as off.
//
// CodeRunConfinement answers the tenter that lym's own programs run a worktree's code inside, under the same switch.
// That code is an LLM's even when a program outside every tent starts it.
// The code reads the same `_tenter/` policy with the same placeholder values, after a check start from the worktree root.
// A session can start code inside its own tent, and that code runs in a nested start.
// The nested start reads and writes nothing of the session account's config directory.
// An empty directory fills `account_dir` there and an empty file `login_file`,
// and the code gets none of the account's variables.
// It still reaches the provider through the outer start's proxy, whose trusted route spends the account.
// The account's confined directory is then read by name alone, since no grant there reaches the real login.
// With the switch on and no lym binary to run tenter, or a check start tenter refuses, it is an error.
// The error names the way forward, and the caller runs nothing: such code never falls back to running outside tenter.
// Without tenter's namespaces layer, tenter starts the program in a process group of its own,
// so a timeout or cancel that kills the caller's shell leaves that group running.
// tenter passes on only the variables its policy keeps.
// The variables lym sets for the code it runs are set again inside tenter.
// The tent settings are set there too, and their values win over the caller's variables of the same name.
// That holds for a card's line, a drift step, a rename check, a gate's tier command and a build step.
// Any other variable the code needs, one a gate call inherited included, is one the policy keeps.
//
// # Structure
//
// The pure, hermetic half derives nothing and spawns nothing:
// the config module (shuttle.yaml), the run Spec and its validation;
// the run directory and run.json state, and the age-guarded orphan sweep.
// shuttle.yaml carries no provider key but the neutral `shuttle.deny_python`;
// each engine's own config module holds the rest.
// The run-loop half drives a live agent through the ReedOps seam.
// It is Runner/Run in run.go, Wait in wait.go, and Attach in attach.go.
//
// # Run outcomes
//
// A turn end without every output file never ends a run: Wait holds it and keeps polling the same agent.
// Runner.SetReplyProbe tells a Runner how to ask whether a strand awaits the reply to a question it asked.
// While the run's strand awaits one, a turn end that would end the run or start its gate's evaluation is held,
// so the reply starts a turn in a live session; the hold sends no notice.
// The hold ends once no reply is awaited on two probes in a row and the agent's pane reads idle.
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
// A timed-out run keeps its strand, since its agent may still be live.
// A spec naming the hidden anchor is refused before any strand exists, since reed starts no command for it.
//
// # Notices
//
// Runner.SetNotifier gives a Runner an optional one-line notifier; nil, the default, holds silently.
// An autonomous run (Spec.Interactive false) sends the parent a notice per held turn end;
// a second for a permission or input dialog lym cannot answer, and a third for an edit loop.
// HeldNoticeAgent reads the held agent's strand name back from a held turn end's notice.
// A start whose prompt is still held busy after its last send notices the parent once, naming the strand.
// A tented session that changed a shared account link sends one notice per link, once it has ended.
// An interactive run, a runner with no notifier and Spec.QuietHold hold the turn end silently.
// Agent-written text in a notice is delimited, cut, and stripped of control characters.
// A notice is never typed into a pane.
// Spec.DeadlineNotice warns a run before its deadline stops it:
// once the deadline is its Lead away, the parent gets one notice naming the limit's setting,
// and the session gets one typed line asking it to commit and write down its state.
// A deadline that then moves out by more than the Lead is warned about again once it is the Lead away.
// A notice changes no outcome, and a notifier error is logged and never ends the run.
// RunState.NotifiedOffset and the other persisted offsets keep a reattach from repeating a notice.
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
// The start asks before its run directory exists, again after 15 seconds, the wait doubling to a minute,
// and the engine holds the room that admits it for the launch's Prepare to take.
// A launch estimate set on the runner tells each ask how long the session is expected to run,
// so the engine can admit it only where the account's windows hold it to its end.
// A resume never waits.
//
// # Relaunch under another account
//
// An engine whose AccountSwitcher takes another account relaunches the run's session under it instead of holding.
// A worktree held to one account gets a false answer, and so does one no other account can take: the run waits.
// Its usage-limited turn end, or skill-load turn, is held uncounted until the limit's stated reset.
// A limit that states none holds until UsageLimitFallback after it, and no wait lasts longer than seven days.
// The turn is then sent again once, and another limit starts another wait.
// The deadline counts none of the wait, and a stop or a pause still acts during it.
// RunState.UsageLimitWaits keeps each wait, and Runner.UsageLimitWaitWithin reads them inside a window,
// so a caller that bounds the run by a deadline of its own extends that deadline as it does by the paused time.
// Runner.HoldAtUsageLimit gives a run that no Wait awaits the same wait, one call per poll of its caller.
// The engine is told the worktree's account setting through Worktree.Account, so it reads no hub setting itself.
// A relaunch keeps the run's run directory, strand and GUID, and changes only the process behind the strand.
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
// Its ResumeRunDir names the run directory whose record holds the account the session ran under.
// The resume stays on that account, and the start's orphan sweep keeps that directory.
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
// Once a start of those output files is up, the earlier run is set aside and never resumed again.
// Runner.RetireInterruptedRuns sets aside every interrupted run, for a deliberate restart such as a goto.
// A run that timed out, ended on API errors or was stopped on purpose is never resumed.
//
// # Attach
//
// Runner.Attach answers one question:
// is there a still-live-or-already-finished, never-terminated run for this exact output-file set?
// If so, it waits on that run instead of starting a second agent; a not-found answer is the caller's cue to start one.
// The answer rests on the persisted RunState.Outcome, then the run's file contract, then reed's live-agent evidence.
// Output-file existence alone is not evidence:
// a bounce that re-runs a producer over present files looks like a finished run.
// An absent or unreadable reed state file and a Status() failure are errors, never found == false.
// Attach reconstructs its *Run without calling Start, so no orphan sweep runs there;
// a caller must probe Attach before anything else that could sweep the directory it is looking for.
// Attach and AttachGated first remove the live strand of an earlier run with the same output-file set.
// Only a strand the probe judged respawn-eligible is removed; no other strand is touched.
// Runner.AttachIfLive is the same probe with the removal off.
//
// # Provider-neutral done-when list
//
// An ungated run's strand is registered with its output files as reed's done-when list,
// so reed's resume drops a finished agent strand instead of reviving it.
// A gated run's strand carries none, since its outputs existing does not mean its gate passed.
// An opened session and a run whose Spec sets EndsWithSession carry the exit marker their pane line writes.
//
// # Skill loading
//
// Spec.Skills names provider-neutral skills.
// A spec with a ConfigRole has that role's agents.yaml list put ahead of them.
// shuttle loads them into a fresh session in one turn before the prompt, which needs the SkillLoader capability.
// A skipped skill never fails the launch; only a load turn still open at the run's deadline does.
// A load turn that ends on an API error skips nothing: the launch holds with a back-off and types the load message again.
// The hold's loadHoldMaxAPIErrors-th API error ends the start as api-error, with Result.APIError naming the error.
// That typed turn is the only probe of the API a session has,
// so the prompt line is never typed into a session the API failed.
//
// # Pending prompt
//
// A launch that defers its prompt to a typed line (Launch.PromptLine) records the line in run.json as `promptLine`.
// Run.DeliverPendingPrompt types it through the guarded paste-submit.
// It does so when no turn start carries it past RunState.PromptOffset,
// so a step that died between its skill-load turns and its prompt delivery still gets its task.
// Runner.PromptTaken reads the same turn start for a caller that does not wait on the run.
// The run's events offset is the events file's size just before the prompt is sent;
// readers that replay the events file without Waiting, such as Attach, start there.
//
// # Sending
//
// Every send into a session is verified: it waits for an idle session and types nothing until then;
// it confirms the submission landed rather than only that the text appeared.
// A send that stays held fails with a SessionBusyError wrapping ErrSessionBusy.
// A send that does not land fails with ErrSubmissionNotLanded.
// A draft the send cannot clear fails with ErrSentTextInDraft.
// An operator active in the pane holds the write, so the operator's own typing is never overwritten.
// Run.Send and the gated wait loop's own send share the run's send lock, so two sends on one run never type at once.
// Runner.SendConditioned gives one line to a session only while it is in a named state, and refuses at once otherwise.
// Runner.ClearSession and Runner.CompactSession use the same guarded path.
// So do Runner.ReloadPlugins and Runner.TurnOnRemoteControl.
// Runner.TurnOnRemoteControl and Runner.AwaitRemoteControl report a connection only once the provider records one,
// so a connection the provider refuses, such as by an organization's policy, reads as none.
// A command taken as a prompt fails with ErrCommandTakenAsPrompt instead of confirming.
// A command the pane shows queued behind a running turn is not taken as a prompt;
// the provider runs it once that turn ends.
// A retried clear or compact types nothing when the session has restarted for it since the earlier paste.
// Every interrupt goes through a pane guard that sends the key only to a running turn;
// a pane with no running turn gets no key and ErrNoRunningTurn, and an open rewind picker fails with ErrRewindPickerOpen.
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
// A turn end with a fork or an awaited shell outstanding keeps waiting.
// The wait is bounded by the run's Timeout and the liveness check.
// Spec.AwaitedShellPrefixes names the shells the session awaits; Spec.validate does not inspect them.
// lym kills no shell, since the provider reports no pid: strand removal ends the shells it can.
// AwaitAny and Runner.AwaitForks are the shared capped poll over told paths and over a run's forks.
// AwaitAnyEvery is the poll over paths at a caller's own period, for a caller whose period a test shortens.
//
// # Display marks
//
// Wait shows each Go-side wait in a WaitMarker file (`wait.yaml`) and in a pane mark ReedOps.SetWaitMark sets.
// Both exist only for display and status.
// No shuttle decision reads either, and a failure to write one changes no verdict.
//
// # Session state
//
// Session state has two consumers: Runner.SessionIdle and the verified send's idle wait.
// The optional SessionSignalParser capability reads the events file's hook lines as provider-neutral signals.
// An engine without it reads unknown, and the idle gate falls back to the pane probe.
// The session state is a shadow reading the wait loop never acts on.
// Output files are consulted first only among the output-derived states,
// so a finished run can read dead.
// The first consumer that acts on dead applies PATTERN-shuttle-provider-seam's output check.
// ReadAgentActivity, ReadSessionStates and ReadAgentWaits read files only,
// so a process that runs no shuttle may call them.
// ReadRunOutputs does too: it gives an agent the output paths its run's record holds.
//
// # Startup
//
// Start, StartGated, Run and RunGated run the startup probe before issuing a handle:
// readiness plus dismissal of any one-time startup gate, through the Engine seam.
// No caller outside this package probes readiness or plays gate keys.
// A not-ready provider is torn down and reported as ErrNotStarted from StartGated.
// A provider on its first-run setup or login screen is torn down at once and never launched again;
// its error matches ErrSetupScreen beside ErrNotStarted, and Result.SetupScreen marks the result RunGated returns for it.
// The error names the screen and, from an engine that is a SetupScreenGuide, the operator's step that clears it.
// A start that died with its strand removed is launched again in a fresh run directory.
// This repeats up to shuttle.start_retries times.
// A timed-out start and any failure before the strand registered are never launched again.
// Runner.AcceptStartupGate dismisses the gate of a strand already live, such as one added by hand.
// `TestProviderSeamImportRule` pins that no production file outside this package calls it.
// A production caller is a new decision.
//
// # Brokered runs
//
// A runner built with NewBrokeredRunner runs inside a tent, where no reed socket is reachable.
// It starts, joins and stops runs through a Broker, whose host runner holds each run and records its result.
// Its reed is a BrokerReed, which answers Status and ResolveStrandGUID from the broker's listing.
// It refuses every pane operation with an error wrapping ErrNoBrokerRequest and naming the host shell.
// A start with gate entries is refused the same way, since a gate is a Go value no request carries;
// RunKind starts a named gated kind instead.
// A start or an attach joins a running run whose output-file set equals the spec's, compared as absolute paths.
// It never joins a run with a recorded result or one listed ended, so a later start of the same files starts a fresh run.
// Wait joins a run by its id until the listing holds its result, which alone says the run finished.
// A join past the runner's cap fails wrapping ErrJoinCapPassed and naming the run id.
// JoinRun of that id reads the run, running or finished.
// A run listed ended with no result, or absent from the listing, fails naming the run id.
//
// # Carried operator instructions
//
// Before its orphan sweep, a start finds the newest unfinished run with the same role key.
// It appends that run's carried and operator instructions to the new prompt as one block.
// A start that resumes a session appends no block, since the session already holds those instructions.
// That holds whether its Spec names the session or the start resumes an interrupted one.
// Its run record still keeps them, so a later fresh start of the role carries them again.
// A done or live predecessor and an empty role key carry nothing.
// A Spec with NoCarryOver set has no role key, so it neither takes instructions over nor leaves any to a later start.
package shuttleengine
