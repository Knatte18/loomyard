# PATTERN-daemon-wakeups

## Unbounded waits

Rule: Unbounded wait wakes at most once a second and backs off while idle. (test)

An unbounded wait is a loop that lives as long as a run or a session and has no deadline of its own,
such as a detached daemon.
It wakes at most once a second, backs off while nothing changes,
and wakes on a file event wherever its substrate offers one.
A bounded wait that ends within a minute is outside the rule;
one that only a deadline of minutes bounds is held to it,
though Finalize's join watch (`internal/landingshed/finalize_join.go`), which spawns nothing, keeps a fixed poll.

- **One-second floor.** Any periodic wake is at least one second apart.
  A configured interval below the floor is floored with one Warn naming the key and the floor, and is never refused.
  `pacedwait.Pause` (`internal/pacedwait`) holds the floor for a wait on a timer and one change channel,
  however often the change comes.
  A wait that takes more sources, as dobby's loop and the run pusher (`internal/runpusher`) do, may hold the floor itself.
- **Backoff.** A wake that spawns a process or captures a pane doubles its wait from a base to a named ceiling
  while nothing changes, and returns to the base on a change or an event.
  These waits keep a fixed interval while they spawn, each within the bound given:
  - shuttle's `Wait` reads the run's files every `shuttle.poll_interval_ms`,
    and reed's status, which spawns, only every `shuttle.liveness_every_n_polls` polls;
    in a state that needs the pane it also captures it at its polls,
    as while a dialog stands on it or a turn start holds a gate send;
  - dobby's loop (`internal/dobbyengine/loop.go`) reads its runs, and so reed's status,
    every `notice_probe_s` while a run is in flight,
    and doubles its wait up to a minute while none is;
  - shuttle's load-turn hold reads reed's status every `shuttle.poll_interval_ms` while a load turn is open
    or a usage limit holds it, and doubles its wait after an API error;
  - `lym orch watch` reads its strand's status every `orch.poll_interval_ms`,
    and ends after `maxConsecutiveTickErrors` failed ticks in a row;
  - the peer service's discovery loop (`lymnet/peerservice/discovery.go`) spawns one `tailscale` a minute,
    and one every ten seconds after a failed read;
    each wake also spawns one `ssh` for each login of a peer that has an SSH destination and no direct link;
  - a Windows host's status feed (`lymnet/peerengine/windowshost.go`) spawns its reads once a minute,
    and otherwise only when a listed program, the farm's CPUs or the operator's choice changed;
    it learns of a choice from one follower process it keeps, and its looks every five seconds spawn nothing.
- **One event source.** `lymnet/filewatch` is the one file-event source, which lym's packages reach as `internal/fswatch`.
  A tmux hook that touches a file is how tmux state becomes a file event.
- **Host wait.** A taker of the remote-refs lock through `HoldRemoteRefs`, as each fetch, pull and push is,
  waits out origin's host wait first, and no call under the lock sleeps one (`internal/gitrepo`'s package doc).
  A taker through `WithFetchesHeldOff`, as a gc that prunes, and a tag write wait for no host.
  Dobby's loop sleeps none between two of its own waits, and the hub's reconcile none under the hub lock,
  nor does the stencil seed ahead of a command:
  each holds `gitexec.HoldHostWaitsUnslept`, so a remote call is refused and tried again later.
- **A test never waits out an interval.**
  A test that wants a fast loop injects a clock or a timing struct, never a sub-second configured value.

### The guard

`TestDaemonWakeups_UnboundedWaitsStayAboveTheFloor` in `cmd/lym`:

- In the files of `unboundedWaitFiles`, it fails on a sub-second duration literal
  and on an integer constant named `…MS` or `…Ms` below 1000.
- A line that must keep one, such as a bounded retry, carries `//lym:one-shot <reason>`;
  a bare annotation without a reason does not let the line through.
- A `time.NewTicker` or `time.Tick` call in a production file under `internal/`, `cmd/` or `lymnet/`
  that the list does not name fails it.
  List the loop or explain it in the same commit.

Bound, left to review:

- The scan sees literal shapes only, so a computed sub-second period passes,
  as does a `time.Sleep` loop in a file the list does not name.
- The annotation lets any sub-second literal through on its line,
  so the guard enforces announcement and not absence.
- `unboundedWaitFiles` does not hold every unbounded wait, so review holds the others.

## Keep-warm cap

Rule: Bounding a wait an agent blocks on:
the cap from `shuttleengines`' one keep-warm resolver for the caller's role, never a constant bar its fallback;
a long gate run goes on in a detached runner the same command joins.

A configured cap is never below the claude config's floor.
A test that needs a shorter cap builds lym with the floor stamped through the linker, `claudeengine.KeepWarmFloorStamp`,
and sets the cap under that floor;
no config key, flag or environment value lowers the floor.

Held by review alone.
