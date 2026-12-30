# Bug hunt: sessions, mail and the dobby

```yaml
date: 2026-12-11
commit: b23ba7951
by: bug-hunt-sessions, darn writer on claude-opus-5-5 with claude-sonnet-5-5 readers
status: acted-on
outcome: >-
  every filed fault is fixed, `reed-down-kills-shared-server` in `68aec13a6` and `autonomy-mailbox-head-blocks` in `c3d5a1d59`;
  of the unfiled faults, those that could lose work or a record, hang the dobby or tell the reader something untrue
  are fixed (`sessions-old-faults`), and the rest are left on purpose, each with its reason in the section on unfiled faults.
```

A read-only hunt for faults no test caught in the packages that run agent sessions, carry mail between them and drive runs from the dobby.
It looked for faults that break a run or lose data:
races and missed locks, dropped errors, non-atomic state writes, stale reads, unbounded waits, unchecked paths, and docs the code contradicts.
Every filed fault was confirmed by reading the code at the commit above.
No test, bench or writing verb was run.

## Packages read

`internal/reedengine`, `internal/shuttleengine`, `internal/shuttlecli`, `internal/creelengine`, `internal/creelcli`,
`internal/orchengine`, `internal/orchcli`, `internal/dobbyengine`, `internal/autonomyengine` and `internal/beamcli`,
with callees in `internal/state`, `internal/lock` and `internal/pawlengine` where a verdict needed them.

Coverage was uneven.
- `internal/reedengine`: state, lock, spawn, replace, revive, lifecycle, strand, reconcile and window files read in full; `render/`, `template*.go`, `reinterpret.go`, `parse.go`, `config.go` and the mouse and segment files not read.
- `internal/shuttleengine`: `rundir.go`, `stop.go`, `hold.go`, `manifest.go` and `sessionstate.go` read in full, `wait.go` and `run.go` only at the fault sites;
  `send.go`, `tenter.go`, `gate.go`, `accountkeeper.go`, `carryover.go`, `stepstop.go`, the `waitmark` and `waitshadow` files, `codexengine`, `bashlookup` and most of `claudeengine` not read.
  Whether a session id joined into a transcript path in `claudeengine` is checked was not read.
- `internal/shuttlecli`: `run.go`, `state.go` and `manifest.go` read; the hook, open, agent and await files not read.
- `internal/creelengine`: the journal, fold, receive, machine inbound, verbs, server, forward, outbound, chase and sweep files read; `log.go`, `queued.go`, `reminder.go`, `seam.go`, `command.go`, `geometry.go`, `dial.go` and `protocol.go` not read.
  `internal/creelcli` only grepped.
- `internal/orchengine` and `internal/autonomyengine` read nearly whole; `orchengine/creel.go`, `reinterpret.go` and `template.go` not read; `orchcli` read for `start.go`, `stop.go`, `watch.go`, `refresh.go` and `moveaccount.go`.
- `internal/dobbyengine`: the loop, starts, passes, land, runwatch, runnotice, tidy, leftover, catch-up, pause and stall files read;
  `config.go`, `describe.go`, `triage*.go`, `intake.go`, `nudge.go`, `reinterpret.go`, `launcher.go`, `events.go`, `listing.go`, `view.go` and `tenterpolicy.go` not read.
- `internal/beamcli`: the land, ready, describe, merge-parent, pull request, target, autonomy toggle and hub stop files read;
  `dobbydeps.go` only in part, and the `dobby*.go` wiring files, `orchview.go` and `start.go` not read.

## Filed faults

Ranked by harm, most harmful first.
Each is a board note labelled `bug`.

| Slug | Fault |
| --- | --- |
| `dobby-tidy-notice-stalls-tick` | A board-tidy notice that finds no orch returns its error from the dobby tick, which then skips beam landings, the autonomy tick and the clearing of `owesAll` on every tick until an orch appears. |
| `shuttle-run-record-stale-save` | The waiting process saves its whole in-memory run record, reverting a stop, a set-aside mark or a usage-limit wait another process wrote under the lock. |
| `creel-cross-hub-reply-sender` | A cross-hub reply is never checked against the strand the message went to, so any strand of the receiving hub can answer another's wait. |
| `dobby-land-notice-ends-episode` | The notice that a ready beam's parent is owned elsewhere closes the landing episode, so after the asked-for adopt the beam never lands. |
| `beam-ready-skips-owner-check` | `lym beam ready`, `describe` and `merge-parent` never check the beam's owner machine, so a stale pair can set the final ready flag on a beam owned elsewhere. |
| `reed-down-kills-shared-server` | `Down` kills the hub-shared tmux server after an empty or failed listing taken under a per-worktree lock, killing a sibling's booting session; its doc says it never kills the server. |
| `autonomy-mailbox-head-blocks` | One autonomy mail that fails to forward leaves the whole read unread every tick and stops the tick record, so the module reads as down and posts fall back to the orch. |
| `orch-usage-limit-lost-on-save` | The orch watcher advances its event cursor before a save that can fail, losing the usage limit the tick read. |
| `creel-journal-torn-mid-file` | A failed creel journal write leaves a torn line mid-file, which stops the daemon from starting once later records follow it. |
| `beam-merge-parent-after-ready` | `lym beam merge-parent` files a merge task into a beam already flagged ready, where it never starts and blocks the landing. |
| `dobby-watch-drop-hides-stop` | A run-watch line dropped after three failed posts leaves its reading recorded as told, so the stop is never posted again. |
| `creel-machine-dedup-loses-mail` | Mail from another machine is matched to a held message by sender and sending id alone, so a reused id is answered accepted and its text lost. |

## Faults left unfiled

These were confirmed in the code but not filed.
Each is narrow, documented as intended, overtaken, or ranked below the twelve filed.
The line that opens "Fixed", "Left" or "Overtaken" under each says what became of it;
`sessions-old-faults` made each fix that names no other.

- `internal/reedengine/panebin.go:349-351`: a strand GUID read from the session-writable `reed.json` names a launch script path unchecked.
  Unfiled: a change being landed at the time of the hunt adds a plain-file-name check before the GUID names a file.
  Overtaken: that check has landed.
- `internal/reedengine/strand.go:459-461`: surfacing a hidden strand launches its stored command without the revival rewrite.
  Overtaken: `UpdateStrand` had no production caller, and it has since been removed.
- `internal/reedengine/spawn.go:84-150`: a launch that fails after its pane opened leaves the pane with no state record, reaped only when a live strand or Selvage authorizes the reap.
  Fixed: a failed launch ends the pane it opened.
- `internal/reedengine/lifecycle.go:236-252`: `Resume` drops strands without deleting their launch scripts.
  Left: it costs a few small files.
- `internal/reedengine/spawn.go:157-175`: a relaunch kills the old own-window pane without reaping its process tree, unlike every other kill path.
  Fixed: the relaunch reaps that tree too.
- `internal/reedengine/overlay.go:123-148`: tmux calls run with no timeout while the op lock is held, and the lock wait has none either.
  Overtaken: each tmux call now ends at a timeout, so no holder keeps the lock for good.
- `internal/reedengine/doc.go:228` says the untracked-pane reap runs at one chokepoint; the reconcile paths run it too.
  Overtaken: the doc no longer says so.
- `internal/shuttleengine/wait.go:2078-2083`: a failed outcome write at finalize is logged, and the run reports done with `run.json` still reading running.
  Left: the code documents it as a deliberate trade.
- `internal/shuttleengine/hold.go:436-454`: a hold notice whose notifier fails is lost for good, since its offset was saved first.
  Left: the doc states the at-most-once trade for a crash, and the notifier case shares it.
- `internal/shuttleengine/rundir.go:445-453`: the orphan sweep removes a run directory whose record fails to read for any reason, past its minimum age.
  Fixed: the sweep keeps a directory whose record fails to read,
  and one whose record does not decode while a strand's launch line names it.
- `internal/creelengine/journal.go:342-348`: a day rotation whose high-water write or retention fails still marks the day current, so retention waits for the next day.
  Left: old records stay a day longer, and none is lost.
- `internal/creelengine/verbs.go:402-403` with `server.go:599-623`: a reply to an EXTERNAL waiter is journaled delivered before the write to its connection, which can fail.
  Fixed: a reply whose write fails, or whose client left first, goes to the next wait on the message.
  A client that ends after the write reached its socket is still not seen.
- `internal/creelengine/forward.go:20-48`: `Forward` ignores a reservation, so a message reserved by its holder's read can reach two strands.
  Overtaken: `Forward` is removed.
- `internal/creelengine/receive.go:331-340`: each unconfirmed deliver to a real shortname journals a record, so a local process can grow the journal without bound.
  Left: only a process of the same user can do it, and it could fill the disk without creel.
- `internal/autonomyengine/module.go:166-171`, `mailbox.go:168-172`: a forward sent before the relay record write that then fails is forwarded again next tick,
  against `doc.go:22-23`'s "never forwarded twice".
  Unfiled: it needs a failed write of the relay record.
  Left: it costs a repeated message. The doc's promise, now in `internal/relayengine/doc.go`, is corrected.
- `internal/autonomyengine/forward.go:76`: forward files are written in place with `os.WriteFile` and never pruned.
  Overtaken: they are pruned.
- `internal/autonomyengine/answerer.go:328-377`: an answerer's verdict file is taken as final once it parses, so a valid prefix of a non-atomic write is relayed.
  Left: an agent writes the file with its own tool, and a guard against a cut that still parses is larger than the harm.
- `internal/autonomyengine/doc.go:14` says `Tick` takes four steps; it takes eight.
  Overtaken: the doc no longer says so.
- `internal/orchengine/state.go:422-438`: the cycle-request marker is removed inside the state update before the write that consumes it, so a failed write loses the request.
  Fixed: the marker goes once the write has succeeded.
- `internal/orchcli/start.go:683`, `:881-884`: `start` saves a whole state read before a long relaunch, which can drop a `WatcherStopping` set in between.
  Fixed: the save keeps a stop recorded meanwhile.
- `internal/orchengine/doc.go:174-175` says a step with a saved id is never sent again; `stepOutcome` (`watcher.go:760-769`) re-sends an expired inject every ten minutes with no bound.
  Left: it costs a retry, and the orch reads as stuck meanwhile. The doc no longer says "never sent again".
- `internal/dobbyengine/tidy.go:383-391`: a tidy agent that never writes a report is respawned at every timeout, with no bound.
  Left: it costs one retry per timeout, each with a notice.
- `internal/dobbyengine/leftover.go:130-138`: the leftover pair teardown has no deadline, and while it hangs the dobby never re-execs onto a new binary.
  Fixed: past the limit a pass has, the dobby gives it up and re-execs.
- `internal/dobbyengine/runwatch.go:137-142`: a watch line is posted again when the record write after its post fails.
  Left: it costs a repeated notice.
- `internal/dobbyengine/passes.go:491-495`: a run absent from one listing loses its notice, park and pause memory.
  Unfiled: whether the listing can omit a live run instead of failing was not read.
  Left: it costs a repeated notice, and no listing that omits a live run was shown.
- `internal/dobbyengine/runnotice.go:648`: the notice-key marker is written in place; a crash costs one repeated notice.
  Left: for that reason.
- `internal/beamcli/mergeparent.go:49-97`: two concurrent calls both pick the same merge-task slug, and the second upsert overwrites the first task.
  Fixed: the second call is refused.
- `internal/beamcli/autonomytoggle.go:110-126`: the toggle waits on its lock and its child with no bound.
  Left: it holds up one click of the operator and no run.
- `internal/beamcli/target.go:59-66`: `lym beam start` stats a worktree path built from an unchecked slug; the origin record check refuses it after.
  Left: for that reason, and the stat changes nothing.
- `internal/pawlengine/landrequest.go:92`, `:128`: the await and drain markers are written in place, so a read during the write can post the dobby-down notice twice.
  Left: it costs a repeated notice.

## Places read and found sound

- `internal/reedengine`: `reed.json` saved through the locked atomic writer and every read-modify-write inside the op lock;
  the op lock detecting a replaced lock file;
  launch scripts written by temp file and rename;
  every boot, exit and socket wait bounded;
  pane ids checked against this session before any `send-keys`;
  reap roots taken from alive panes only;
  exact session targets and the literal send-keys payload.
- `internal/shuttleengine`: `updateRunState` holding one lock across read, change and write;
  `Stop`, `recordStop` and the relaunch record leaving a terminal record alone;
  the hold notice's agent text stripped and bounded;
  the deferred hold and the lost-prompt retype bounded.
- `internal/creelengine`: the daemon lock and the socket removal by file identity;
  journal appends serialized and synced before the pool applies them;
  retention writing carries before deleting;
  the outbound worker's deadline, capped backoff and settle guard;
  the sender's pane-ancestry walk bounded, and agent names validated before they name a file;
  the chase repair after a crash and the two-sweep rule for a gone holder.
- `internal/orchengine`: `saveStateForStrand` checking the strand and writing in one locked update;
  the cycle-request marker written atomically under the state lock;
  the watch lock retry, the tick-error stop and `WaitWatcherGone` bounded;
  a step persisted before it is sent and adopted from creel after a crash.
- `internal/orchcli`: the stop verb's start-lock wait bounded, and the watcher restart re-checking the strand under the start lock.
- `internal/autonomyengine`: relay record updates under its lock;
  answerer directories named by integer id;
  the held wait bounded at one hour and the draft offer capped.
- `internal/dobbyengine`: the state file written only by the lock holder through the locked atomic writer;
  `EnsureLive` taking the dobby lock without blocking;
  start dedup by flight and tried maps with a capped backoff;
  catch-up, pause-lift, park, land-notice, knock-off and stall records cleared when their run moves on.
- `internal/beamcli`: landing, ready and land-request records written atomically under a lock and read only for their own slug;
  the merge-state read bounded by its retry window;
  a pull request that stands with a failed record write found again by the next run.
