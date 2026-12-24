# PATTERN-daemon-wakeups

An unbounded wait wakes at most once a second and backs off while idle, and a wait an agent blocks on takes its cap from the keep-warm resolver.

## Unbounded waits

Rule: Unbounded wait wakes at most once a second and backs off while idle. (test)

A process that waits without a bound wakes cheaply:
at most once a second, backing off while nothing changes, and on a file event wherever its substrate offers one.

### What counts

An unbounded wait is a loop that lives as long as a run or a session and has no deadline of its own:

- the detached daemons `lym reed watchdog` and `lym orch watch`,
- the resize watch loop's poll mode in `internal/reedengine/watchloop.go`:
  its timer starts at a two-second base and backs off to a minute while nothing changes,
- the watchdog's bar push in `internal/reedcli/barpush.go`:
  it computes the status bar's fields from five seconds, doubling to thirty while none changes;
  an `internal/fswatch` event on the bar refresh signal or the discover signal also wakes it, as does an entered session,
  never within a second of its previous run,
  and it spawns tmux only to set a field that changed or that a fresh session may lack,
- dobby's loop in `internal/dobbyengine/loop.go`:
  it wakes on a file event, the end of a pass it runs or its timer, at most one tick a second,
  and it doubles the timer from batten's probe interval to a minute while no run is in flight,
- the orch watcher's dobby check in `internal/orchengine/dobbywatch.go`:
  it reads the dobby's lock once a minute and spawns nothing, bar the one start each absence of the dobby allows,
- the land-lock wait in `internal/battenshed/primewaits.go`, of batten's Land row and of the runner of an action's script:
  it polls from one second and doubles to thirty seconds,
- the parent lock wait in `internal/parentlock/acquire.go`:
  it polls from one second and doubles to thirty seconds;
  an `internal/fswatch` event on the branch's lock record also wakes it, never within a second of an attempt's start,
- Finalize's batch wait in `internal/landingshed/finalize_gather.go`:
  it polls from five seconds, doubling to thirty while the set of runs it waits for is unchanged,
  and ends by `landing.batch_wait_min`,
- Finalize's join watch in `internal/landingshed/finalize_join.go`:
  it reads the landing queue every five seconds from the start of a batch leader's gate
  until `landing.batch_restart_min` has passed, and once more at that time, and it spawns nothing;
  like the batch wait, it is listed here though its minutes bound it, which is why its poll stays fixed,
- Finalize's wait to gate again in `internal/landingshed/finalize_outage.go`:
  it wakes once per gate call that judged no code, from two minutes doubling to fifteen,
- Finalize's wait behind queued runs in `internal/landingshed/finalize_stand.go`:
  it polls from five seconds, doubling to thirty while the set of runs it waits for is unchanged,
- the hibernate request's trigger wait in `internal/hibernateengine/watch.go`, run in the prime's dobby:
  it polls from one second and doubles to thirty seconds while its reading is unchanged,
- the capture wait in `internal/driftengine/wait.go`:
  it polls the capture lock from one second and doubles to thirty seconds while the lock stays held,
- the capture start's wait for a child queued for a gate slot in `internal/driftengine/spawn.go`:
  it checks the child's gate wait record from one second and doubles to thirty seconds while the child stays queued,
  and it reads no capture record between those checks;
  the drift capture verb's wait ends at the caller's keep-warm cap,
- the current capture's lock wait in `internal/driftengine/capture.go`:
  it polls the capture lock from one second and takes it once free,
  and it doubles to thirty seconds while the lock stays held,
- the autonomous judge's wait for the parent's answer in `internal/driftengine/verify.go`:
  it waits from one second and doubles to a minute while the ask record is unchanged,
  and returns to one second when it changes,
- the pause hold in `internal/pauserecord/hold.go`:
  it polls from one second and doubles to five seconds while the covering entry is unchanged,
- shuttle's `Wait`,
- a shuttle start's wait for account room in `internal/shuttleengine/accountroom.go`:
  it asks its engine again from 15 seconds, doubling to a minute, while no account admits the launch;
  it spawns nothing,
- the load turn's API-error hold in `internal/shuttleengine/loadturn.go`:
  it wakes once per back-off, from 30 seconds doubling to five minutes while the API keeps failing the load;
  between turns it reads the events file and reed's status every `pollInterval`, floored at one second like every poll;
  while the load waits out a usage limit it wakes every `pollInterval`, floored at one second, to read reed's status,
  until the limit's capped reset, which may lie seven days out,
- `lym shed status --watch`,
- the gate test's CPU watchdog in `internal/gaterun/watchdog.go`:
  it samples once per period, 5 seconds in production, for as long as go test runs;
  it spawns nothing,
- the gate memory guard in `internal/gaterun/memoryguard.go`:
  it samples once a second for as long as a tier's command runs;
  it spawns nothing,
- the detached gate runner's lease read in `internal/gatecli/detachrun.go`:
  it wakes once a second for as long as the run's lease lasts,
- the gate tier run's wait for slots in `internal/gatecli/farmchoice.go`, while a farm is a candidate:
  it weighs this machine's slots against the farm's once a second for as long as the run waits;
  it spawns nothing,
- a farm wait's hold of this machine's one slot on a throttled farm machine in `internal/gatecli/farmthrottle.go`:
  it tries the slot's lock and reads the throttle once a second, until it holds the slot or the throttle ends;
  it spawns nothing,
- the capped gate call's front in `internal/gatecli/detachfront.go`:
  it tries the key directory's lock, looks for the runner's claim and polls the run's exit file once a second each;
  the call's keep-warm cap bounds it,
- the `--until-stop` waiter in `internal/shedverbs/loopwait.go`:
  its event source is `internal/fswatch` on the run's steps directory, and its timer starts at the one-second floor,
- the cancel watch of a batten pass a dobby runs in process, in `internal/battencli/inprocess.go`:
  it reads the run's cancel lock from one second, doubling to thirty seconds while no cancel holds it, and spawns nothing,
- the PR-Review row's wait in `internal/landingshed/prreview.go`:
  it wakes from one second, doubling to a minute while nothing changes;
  an `internal/fswatch` event on the run's pull-request record also wakes it, never within a second of a wake's start,
- the Sampler-Session row's wait in `internal/loomshed/samplersession.go`:
  it wakes from one second, doubling to a minute while nothing changes;
  an `internal/fswatch` event on the run's sampler record also wakes it, never within a second of a wake's start,
- the step watchdog in `internal/shedverbs/loopwatchdog.go`:
  it wakes at most once a second and backs off to a minute while the child shows no change,
- the status panes' loop in `internal/statuspane/pane.go`:
  it polls from one second and backs off to eight seconds while the text shows no change,
- validate-plan's stage reporter in `internal/loomcli/validateprogress.go`:
  after a three-second quiet period it names the running stage,
  and it wakes every fifteen seconds while the run lasts and spawns nothing,
- creel's delivery workers in `internal/creelengine/deliver.go`:
  they probe from one second and double to eight seconds after every wake that delivers nothing,
  and they return to one second on a new post, reply, forward, inject or release and on a wake that delivers,
  and they cap a live, unpaused receiver's wait at its soonest queued inject's remaining TTL, never below one second,
- creel's removed-holder sweep in `internal/creelengine/sweep.go`:
  it runs while a strand holds unread mail, a queued inject or a read, marked, unanswered message;
  its wait runs from 30 seconds, doubling to 50 seconds while the strand-name set is unchanged,
  and a first miss gets a 10-second confirm,
- creel's chase timer in `internal/creelengine/chase.go`:
  it waits one `agedPersistInterval` while the holder's clock runs,
  and it doubles to `chaseProbeCeiling` while the clock is stopped;
  it returns to the base on a running tick or a wake of the holder,
  and it ends when the holder holds nothing chaseable,
- creel's outbound workers in `internal/creelengine/outbound.go`:
  there is one per receiving hub with a pending message to another hub;
  each retries a transient answer from a one-second base, doubling to a one-minute ceiling,
  and the wait is capped at what is left of the message's hour;
  the worker ends at that hour, and a wake changes nothing during the wait,
- creel's machine hour loop in `internal/creelengine/machinemail.go`:
  it wakes at the earliest pending hour of a message to another machine, one hour from its post, and never within a second;
  with none pending it waits for a wake, and a failed pass is retried from one second, doubling to a minute,
- creel's daemon poll in `internal/creelengine/server.go`:
  it asks once a second whether its binary was replaced and whether the UTC day changed,
- creel's waiting verbs in `internal/creelengine/client.go` and `server.go`:
  `post --wait-reply`, `inject --wait`, `read --wait` and `hook-wait` wait on their connection;
  they reconnect from one second;
  the client's connect wait after a spawn also ends when the daemon it started exits, except a lost start race,
- the pusher's wait in `internal/runpusher/run.go`:
  a records target waits for the hub's next milestone,
  at most `fabric.push_max_age_min` from when its work became owed or from its last attempt, whichever is later,
  and between attempts it waits from `fabric.push_interval_s`, doubling to `fabric.push_ceiling_s` while the push stays owed;
  an `internal/fswatch` event on a push-now mark or on the hub's milestone wakes it, never within a second of the wait's start,
- the machine's host wait in `internal/hostwait/hostwait.go`, run inside every remote git call of `internal/gitexec`:
  it probes the host with one short ls-remote, sleeps at most a minute, and reads the record again after each sleep;
  a host that answers the probe ends the wait for the whole machine;
  a process an agent blocks on ends it at the keep-warm cap of the caller's role,
  and refuses the call at once when the standing wait would outlast that cap, so the work stays owed;
  a detached pusher, the dobby and any other daemon install no cap and wait at most the longest host wait in all;
  a call made under the remote-refs lock never sleeps a host wait: the lock's taker waits first, then takes the lock,
- the Go driver's network wait in `internal/sheddriver/drive.go`:
  it waits from 15 seconds, doubling to `fabric.push_ceiling_s` while the stop stays a network failure,
- the Slack relay's loops:
  the outbound read in `internal/slackengine/relay.go`, with the binary check and the retried work after it, from five seconds doubling to sixty;
  the bridge poll in `internal/slackengine/bridgepoll.go`, from five seconds doubling to sixty and never within a second of the previous round's start;
  the holder in `internal/slackengine/holder.go`, its lock wait blocking without waking, its 30-second ping spawning nothing and its reconnect from one second doubling to sixty;
  and the inbox and forwarding-file watch in `internal/slackengine/relay.go`, never within a second of the previous wake's start, with its on-disk fallback from one second to sixty,
- the park wait of `lym loom start` and `lym loom resume` in `internal/loomcli/parkwait.go`:
  it waits from one second, doubling to eight seconds, until the keep-warm cap of the caller's role,
  and gives up the bootstrap lock while it waits,
- the farm connection's heartbeat and silence wait in `lymnet/farmwire/heartbeat.go`:
  it wakes once per heartbeat period, 5 seconds in production, while the connection lives;
  it spawns nothing,
- the farm server's dial loop in `lymnet/farmserve/dial.go`:
  while no candidate completes a handshake its wait runs from 1 second doubling to 30 seconds,
  and at least 1 second separates a lost connection's dial from the redial after it,
- the farm server's policy recheck in `lymnet/farmserve/connection.go`, one per held connection:
  it waits from five seconds, doubling to a minute while the refusal and the slots it reports are unchanged;
  a `lymnet/internal/watch` event on the policy file also wakes it, never within a second of its previous read,
  and it spawns nothing,
- the policy recheck of a peer's held forward in `lymnet/farmserve/entry.go`:
  it rereads the policy once a minute while the peer's ports there are unchanged, and ends once they change;
  it spawns nothing,
- the peer service's policy sync in `lymnet/farmserve/peerservice.go`:
  it syncs the policy from the peer record once a minute;
  a `lymnet/internal/watch` event on the record also wakes it, and no two syncs start within a second of each other;
  it spawns nothing,
- the peer service's discovery loop in `lymnet/peerservice/discovery.go`:
  it wakes once a minute and spawns one `tailscale` per wake, its base and ceiling both a minute so it never backs off further,
  and after a failed read every ten seconds until a read succeeds;
  a `Kick` also wakes it, and its accept loop blocks on accept with no timed wake,
- the peer service's link loops in `lymnet/peerservice/link.go`:
  the reader blocks on `Receive`, and the writer wakes at each recheck and each `Kick`, with sends at least a second apart;
  it spawns nothing,
- the farm server's free-space sampler in `lymnet/farmserve/freespace.go`:
  it wakes once a second, only while a run is active,
- the farm listener's accept loop in `lymnet/farmlisten/accept.go`:
  it blocks on accept with no timed wake;
  it spawns nothing,
- the farm listener's drain wait in `lymnet/farmlisten/drain.go`:
  it reads whether to drain from one second, doubling to eight seconds while the listener does not drain;
  a `lymnet/internal/watch` event on the gate config or the farm token file also wakes it,
  never within a second of the previous read;
  it spawns nothing,
- the farm listener's SSH forward in `lymnet/farmlisten/forward.go`:
  it starts the next SSH session a second after one whose forward held,
  and from one second doubling to 30 seconds while no session's forward holds;
  each round first asks the farm machine for its pinned port, a bounded login;
  it gives up after a capped count of such sessions in a row, marking the forward given up,
  and goes on at the 30-second ceiling wait; it does not wake while a session holds,
- the farm server's handoff in `lymnet/farmserve/handoff.go`:
  its accept loop blocks on accept with no timed wake and spawns nothing;
  a handing start's wait for a draining server wakes from one second, doubling to eight seconds while that server drains,
  and spawns nothing,
- the own-user farm server's sender loops in `lymnet/farmserve/link.go`:
  each loop asks its sender for the hubs once a minute, at least a second apart,
  waits by the doubling backoff, from one second to 30 seconds, after a failed ask,
  and spawns one ssh per ask,
- the own-user farm server's read of the release its machine installed in `lymnet/farmserve/installedrelease.go`:
  it waits from five seconds, doubling to a minute while no other release is installed;
  a `lymnet/internal/watch` event on the release directory also wakes it, never within a second of that event,
  and it spawns nothing,
- the farm user's farm server's read of the release share in `lymnet/farmserve/sharedrelease.go`:
  it waits from five seconds, doubling to a minute, for as long as the server serves;
  a `lymnet/internal/watch` event on the share also wakes it, never within a second of that event;
  and it spawns one probe only for a shared release it takes as an update,
- the farm window's retry in the shell script that `lymnet/peerengine/farmwindow.go` renders:
  it runs `lym farm watch` again after each failure, from 5 seconds doubling to 60 seconds,
  and a second after a watch that Ctrl-C ended;
  it spawns one `lym` and one `sleep` per try,
- the logon task's read of the host's tailnet address in the Windows script that `lymnet/peerengine/windowssetup.go` renders:
  it tries again after each failure for up to ten minutes, from 5 seconds doubling to 60 seconds,
  and spawns one `tailscale` per try,
- the wait for a replaced farm listener's drain in `internal/gatecli/pair.go`:
  it wakes only while that listener drains,
  from one second doubling to eight seconds while the listener's lock stays held;
  it spawns nothing,
- the hub view's watch loop in `internal/hubview`:
  it wakes from one second, doubling to eight while no authorized request comes,
  and each wake checks whether the binary was replaced and whether the idle bound passed;
  the re-exec, the idle exit and a stop wait while an action is in flight, a stop checking once a second,
  and the loop spawns nothing;
  `lym view open`'s wait in `internal/viewcli/open.go` for a server of the other mode to end checks once a second,
  is bounded only by a keep-warm cap, and spawns nothing,
- the anchor move's wait in `internal/fabriccli/anchor.go` for the passes, the hub view actions
  and the runners of the board's actions of the owners whose dobbies it ends:
  it checks every two seconds for as long as a pass is in flight
  or such an owner holds a live view-action or action-runner record,
  and spawns nothing.

A bounded wait that ends within a minute is outside the rule.

### The rule

- **One-second floor.** Any periodic wake is at least one second apart.
  A configured interval below the floor is floored with one Warn naming the key and the floor, and is never refused.
- **Backoff.**
  A wake that spawns a process or captures a pane doubles its wait from a base to a named ceiling while nothing changes,
  and it returns to the base on a change or an event.
- **One event source.** `internal/fswatch` is the one file-event source.
  A tmux hook that touches a file is how tmux state becomes a file event.
- **A test never waits out an interval.**
  A test that wants a fast loop injects a clock or a timing struct, never a sub-second configured value.

### The guard

`cmd/lym/daemonwakeups_test.go` holds the scan:

- Over a declared list of the unbounded-wait files, it fails on a sub-second duration literal,
  and it fails on an integer constant named `…MS` or `…Ms` below 1000.
- A line that must keep one, such as a bounded retry, carries `//lym:one-shot <reason>`;
  a bare annotation without a reason does not let the line through.
- It scans every production file under `internal/` and `cmd/`.
  A `time.NewTicker` or `time.Tick` call outside the declared list fails it.
  The way forward is to list the loop or explain it in the same commit.

### Bound

The scan sees literal shapes only.
A computed sub-second period, or a `time.Sleep` loop in a file the list does not name, is caught by review.
The annotation lets any sub-second literal through on the line that carries it,
so the guard enforces announcement and not absence;
the reason sits on the line itself, where review of the commit reads it.

## Keep-warm cap

Rule: Bounding a wait an agent blocks on: the cap from `shuttleengines`' one keep-warm resolver for the caller's role, never a constant bar its fallback; a long gate run goes on in a detached runner the same command joins.

A configured cap is never below the claude config's floor.
A test that needs a shorter cap builds lym with the floor stamped through the linker, `claudeengine.KeepWarmFloorStamp`,
and sets the cap under that floor;
no config key, flag or environment value lowers the floor.

Held by review alone; no test enforces it.
