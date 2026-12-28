# PATTERN-reed-panes

## Interactive spawn

Rule: Spawning an agent:
an interactive tmux session driven through reed, never headless `claude` with `-p` or `--print`. (test)

Interactive sessions keep subscription coverage, while headless use is moving to API billing.

- `TestInteractiveSpawn_NoHeadlessClaude` in `cmd/lym` scans the module's production Go files.
  Its `allowedHeadlessSpawn` allowlist is keyed by file and admits every finding there;
  each entry's reason says why the flag launches no agent.
- Bound: the scan sees static shapes only,
  so a flag built at runtime, or a launch line assembled from fragments outside `internal/shuttleengine/claudeengine`,
  passes.
- Bound: comments and test files are not scanned.
- An agent's own shell is guarded too:
  `internal/shellguard`'s headless-claude row refuses that launch in every run,
  and steers to a subagent through the Agent tool, which runs inside the session and shows in its pane.

## Pane text injection

Rule: Typing into an agent pane:
reed's guarded paste-submit;
an interrupt key only via shuttle's guards, the guarded picker close and dismissal included;
a covered session held; the orch pane, past its launch's own start lines, and creel journal only via creel. (test)

Text lym types never merges with, submits or wipes an operator's draft.

- Text reaches a pane only through reed's paste-submit,
  which sends the Enter in the same tmux command list when the provider's Enter submits a paste.
  Never reintroduce `send-keys -l` followed by a blind Enter: an operator's keystrokes merge into the gap.
- Reed refuses a text that opens with `%lym`, the sign of the operator's commands to lym (`internal/operatorcommand`),
  since the prompt hook runs such a line as the operator's.
  Text lym or an agent writes into a pane opens with lym's own mark, a slash command or fixed words.
- Shuttle's pre-write guard stands in front of every such write.
  One fresh reading must show the session ready, the input box empty and readable,
  and no operator active in the pane within `reed.operator_quiet_s`.
  A held write fails wrapping `ErrSessionBusy` and writes nothing, and the caller retries later.
- The provider's box reading defines empty.
  Claude's reads a lone `%` (the shell's end-of-line mark), the prompt Claude Code leaves after an API error,
  and placeholder-only text as empty.
  A typed draft still reads as a draft, and so does a restyled placeholder, which fails closed.
  Bound: an operator draft of exactly `%` or of that prompt, typed outside `reed.operator_quiet_s`, reads as empty,
  and a write can merge with it.
- A lone stray character in an idle box is the bounded exception:
  the guard clears it once per send attempt, behind a full guard reading.
  The reading after the clear is the write's guard reading,
  and a box still holding exactly that character reads as empty, so it is submitted at the head of the message.
- The watchdog's `/rename` name repair has no shuttle run:
  it goes out as the same paste-submit behind reed's own idle and activity checks.
- lym sends its own Enter only into a box that holds exactly the sent text or the provider's placeholder for it.
  A box holding anything else, the sent text beside a draft included, gets no key.
- A retry of a send that may have gone out types nothing once the session's events show its effect (`retryLanded`):
  a turn start for text that starts a turn, and the command's own session start for a clear or a compact.
- A send to a strand with no run record reads readiness from the pane alone, keeps no pending-send record
  and never clears its unlanded text, so the next send holds on the box.
- Explicit key deliveries are outside the draft-box rule, since each names its keys itself:
  `Runner.Interrupt`, `Runner.InterruptRestoring`, `Runner.Inject` and `InterruptSequence`;
  the trust-prompt dismissal; the stray-character clear; the restored-prompt clear; and the guarded picker dismissal.
  The interrupt key of `Runner.Interrupt` and `Runner.Inject` follows the guarded interrupt below.

### Guarded interrupt

An interrupt key reaches an agent pane only through shuttle's guarded interrupt and the two guarded picker paths.
Every other path refuses it.

- The guarded interrupt (`Runner.Interrupt`, `Run.Interrupt`) sends only into a ready agent pane
  that a fresh capture reads as running a turn.
  A pane with no running turn gets nothing and `ErrNoRunningTurn`, and a failed capture sends nothing.
- A retrying caller waits at least `Runner.InterruptSettle` after its first key,
  then reads again and retries through the guarded interrupt, so lym's own keys never open the rewind picker.
- The guarded picker close runs before every interrupt and every verified send.
  It sends exactly one key of the interrupt sequence, only into a capture read as the rewind picker,
  never selects an entry or sends a second key, and fails the operation with `ErrRewindPickerOpen`.
- The guarded picker dismissal runs in a verified send's idle wait, with keys the engine names.
  It fires only into a capture read as that known picker with no input box, no running turn
  and no operator active within `reed.operator_quiet_s`.
  It plays at most once per send attempt, then waits the interrupt settle and reads again, and never selects an entry.
- `Runner.InterruptRestoring` sends its key only through the guarded interrupt,
  then clears the prompt the provider restores into the box: no `Escape`, `C-c` or Enter,
  at most two keys per line the box showed.
  It clears only text that appeared in a box read empty before the key, at most once per call,
  and only when the pane is ready with no running turn, a readable box and no active operator.
  The text is the stopped turn's own prompt, already in the transcript;
  when the clear is held, it stays as a draft the next send holds on.
- `Runner.Inject` skips the ready-pane check, so it refuses any input list holding a key of the interrupt sequence
  (case-insensitive, `C-[` read as `Escape`) or a `Text` with a control character,
  whatever its `SettleMS` and neighbours, and names `lym creel interrupt`.
  Bound: another tmux spelling of the interrupt key passes; Inject has no production caller.
- The orch watcher's hub-pause interrupt, through the guarded interrupt, is the one key the watcher sends.

Tests in `internal/shuttleengine` pin it: `TestRun_Interrupt_PlaysEscape`, `TestRunner_InterruptRestoring`,
`TestGuardedPickerClose`, `TestGate_RepromptOverPicker`, `TestDismissPicker_Guards`
and `TestRunner_Inject_RefusesAnyInterruptKey`.

### A pause holds prompts

A line typed into a session a pause covers is refused with a `*PausedError` wrapping `ErrPaused`
(`internal/shuttleengine`'s `doc.go`, "Pause").
`ErrPaused` never wraps `ErrSessionBusy`.
The caller holds the line until the resume or claims the session.

- Coverage is judged by the target's own slug, after the idle wait; a conditioned send's caller reads it itself.
  A caller waits on the slug the error carries.
  A runner told pause geometry with an empty slug judges each target by its strand name,
  and a prime name reads the empty slug, which only a hub entry covers.
- The orch runner alone among production runners that type a line is told no pause geometry,
  so `BeamUp`'s start lines are never held.
- A refused send types nothing, records nothing and never waits.
  Keys are not lines: an interrupt, an inject and the pause's own Esc go through.
- Callers that do not hold: the start's segment-color line is logged and dropped,
  tender revive reports a send error, and `lym loom resume` refuses with the pause's way forward.

Review and the shuttle runner's send tests hold this;
`TestCLI_OrchRunnerReadsNoPause` in `internal/orchcli` pins the orch runner.

### An API error holds the prompt

Rule: A start's own prompt line is not typed behind a skill-load turn the API failed:
the load runs again after a back-off until a load turn ends. (test)

When `loadHoldMaxAPIErrors` load turns end in an API error within one hold, the start ends as api-error.

- A skipped skill stays what the skill's own state says: not installed, or still missing after the retry.
  An API error says nothing about the skill.
- The typed load line is the probe of the API and goes through the same verified send, so a pause holds it too.
- Bound: an attach delivers a pending prompt without judging the API.

`TestStartup_LoadTurnAPIError` in `internal/shuttleengine` enforces it.

### The orch pane

Only creel types into a started orch session from Go, through its `Delivery` seam.

- The launch behind `BeamUp` types its own start lines, the skill load and the prompt line,
  through shuttle's verified send.
- The orch watcher keeps only a hub pause's guarded interrupt.
- Reed's `/rename` repair keeps its own guard.
- Every other module posts a notice or injects text through creel.

### The creel store

Creel decides what is delivered and when, shuttle knows the provider, and reed does the keystrokes.

- Only the creel daemon in `internal/creelengine` writes the creel journal:
  the writer is unexported, and the daemon's `Run` is its only caller.
  Review checks it.
- Every keystroke goes through the `Delivery` seam, which `internal/creelcli` implements over shuttle.
- `internal/creelengine` imports neither `internal/reedengine` nor `internal/shuttleengine` or any package under it,
  checked by `TestCreelStore_DeliverySeamImports`.
- `internal/creelengine` names no tmux command, checked by review.
- Reed never imports creel.

## Display-only options

Rule: Marking a pane waiting: only reed's `SetWaitMark`;
no Go decision reads an option that `internal/reedengine/doc.go` lists as display only, the wait mark's included.

Held by review alone; no test enforces it.
