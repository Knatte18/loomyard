// Package runpusher is the background pusher that brings one worktree's run commits to origin in order.
// A transition commits its records locally and starts the pusher for its records worktree, never waiting for a push.
//
// # One pusher per target
//
// A Target names the branch a pusher serves.
// It is the records of the prime or of a task pair, the board's branch, or the landing target of the prime's code branch.
// A pair's target carries its run's slug.
// The prime's pusher carries the commits of every batten run and names no one run.
// LockPath is the pusher's lock, one per target.
// A process that holds it is the target's pusher, and a second one exits at once.
// The holder records its pid, its start time and when it took the lock beside the lock.
// A holder can stop attempting while it keeps the lock.
// So a second pusher reads that record and the target's ledger entry first.
// The holder reads as stalled when two things are over an hour past: its taking of the lock, and its due time.
// Its due time is the latest time a live holder starts the owed attempt.
// A holder waiting on the push-now mark records each wake of that wait, and its due time is the next wake.
// The second pusher then ends the stalled holder, a process of its own through runproc, and takes the lock.
// A spawned pusher appends its standard error to a stderr file per target beside the lock,
// and a holder empties that file once it takes the lock.
// Before the end, the second pusher sends the holder SIGQUIT, on which a Go process prints its goroutine stacks there.
// A file that then holds the dump is copied to the target's stalled-stderr file.
// Its takeover's log line names that file, so the wait the holder blocked in shows.
// A record can be missing, or name a process that no longer runs.
// The second pusher then ends the target's pushers registered over an hour ago.
// Runproc ends only a process registered under the hub's owner.
// A holder record marks a pusher run inside a process that hosts its pushers.
// A takeover inside that same process ends such a holder by cancelling its context, which leaves the host running.
// Before the cancel it writes the goroutine stacks of the host to the target's stalled-stderr file.
// The cancel ends the holder's wait for its next attempt, its pause gate waits and its remote git calls.
// It also ends the holder's unbounded waits for a push lock, the push round lock and the remote-refs lock.
// It ends no local git call and no wait on the driver of a pair being removed.
// Nor does it end a wait for the lock of a local record, such as the push ledger or the board's write lock.
// A holder still blocked two minutes after the cancel keeps the lock.
// So does a holder another process hosts, since its end would end that process.
// A restart of the host then frees the lock.
// A holder that cannot be ended is written into the owed entry.
// A start likewise spawns a pusher over a stalled holder, but not within an hour of a takeover that failed.
// The ledger's times are wall-clock times, so the hours the machine slept count.
//
// # Starting
//
// A target's pusher is the pusher verb `lym loom pusher`, or a goroutine of a process hosting its pushers.
// Start and StartIfAhead start it when every start condition holds:
// the lock is free, and no refused push of the target's branch stands, as TargetRefused reads it.
// A pair reads no refusal of a branch origin moved past, rewound or no longer has.
// For a pair, no hand-over mark may name the run, and no Bolt hold of it may stand.
// A pause of the hub or of the run stops its agents and not its push, so the run's commits still reach origin.
// It holds the start only after the pre-push check stopped the target's last pusher, until the pause lifts.
// A refused push, a hand-over mark and a holding pause are written into an owed target's entry as why it is not pushed.
// A pair whose worktree no longer stands starts none and logs nothing.
// A worktree stands while it holds its `.git` entry.
// TargetOf reads it as a pair, and TargetRefused reads it as not refused.
// StartIfAhead also requires something origin lacks, and writes or drops the target's ledger entry as it reads.
// The board is ahead while it holds an uncommitted file or an unpushed commit,
// and every target is ahead while its entry holds a landing.
// The landing target is also ahead while the prime's code branch carries an unsettled landing commit.
// PruneLedger drops the entries of worktrees that no longer stand, keeping any that still owe work.
// A process with FABRIC_SKIP_GIT or FABRIC_SKIP_PUSH set starts none.
// A spawned pusher process is detached and runs in the hub's Bolt directory.
// It is registered under the hub's owner with the push role, so a run's teardown, cancel or hand-over never ends it.
// HostInProcess makes a long-lived process the host of the pushers it starts:
// each then runs on a goroutine of that process through the pusher body the host was given, and nothing is registered.
// The dobby hosts its pushers, so its ticks and the passes it runs spawn no pusher process.
// RestartPusher is the one start a dobby tick and a resume share: a failed start is logged and never fails its caller.
// StartMilestone marks a milestone of the hub for its target and asks that target to push at once.
// It then starts the target's pusher as Start does.
// A transition's commit calls it, so a row's end, a run's stop and a takeover are milestones.
//
// # Running
//
// Run is the pusher's body.
// It takes the lock, then pushes until the target is level with origin, and releases the lock.
// It pushes the target at most once per interval in force, one push attempt with no transport retry of its own.
// A records target pushes at the hub's milestones, not on a timer: one owed when a milestone is marked pushes then.
// StartMilestone marks one.
// So do the push-now attempts of the board, of the landing target and of a target holding a landing.
// A records target that sees no milestone pushes once its work reaches the max age.
// The age counts from when the target became owed or from its last attempt, and that attempt marks a milestone too.
// Every owed pusher of the hub so wakes at the same milestone.
// Each push joins its repository's push round, which sends the branches queued for one remote in one git push.
// Past a capped count of refs they go out in several.
// A detached pusher's start passes the verb's round-window flag,
// and the verb then sets RoundWindow as the time a round waits for the other pushes to queue.
// Each attempt reads the pause first, then runs the guard, reads the pause again and pushes.
// A pair's pusher yields to a Bolt hold of its run alone, whose hand-over pushes the run's tips to origin.
// It never yields to a pause of the hub or of its run.
// A guard error wrapping ErrRescueOwed is an owed attempt.
// The guard pushed the pair's tips to rescue branches.
// The next attempt runs the guard again, so the rescue branches stay current until origin takes the branches.
// A parent target's landings are settled on such an attempt too, with no push of its branch.
// The board's pause read is the pause gate's, so its pusher yields to a pause that covers the hub.
// An owed push doubles the interval up to the ceiling, and a push that lands returns it to the base.
// A network failure keeps the base: the machine's wait on the host, which gitexec keeps, paces the retry.
// No owed push posts a notice.
// Owed attempts that fail in a row with one cause are logged at Warn with it once they repeat, so a stuck retry shows.
// A refused push, a hand-over, a holding pause and a guard stop end the pusher.
// So does a lym binary that two reads in a row find replaced on disk, read at each pass and at the end of each wait.
// That end writes no reason, and a deploy's next start runs the new build.
// The next commit, tick or resume starts it again.
// Run returns why it left a push unpushed and logs it.
// It writes that reason, or the failure that ended it, into an owed target's entry.
// A guard stop is written as a stop of the check, which holds the next start while a pause of the run stands.
// A commit made while the pusher exits is pushed by it or by the pusher that commit started.
//
// The push ledger holds each target's entry: when the push became owed, the last attempt and the interval in force.
// It also holds the last failure of an attempt or of the pusher, and why no pusher pushes the target.
// A pusher that serves the target clears that reason, a stop of the check only once an attempt passes the check.
// A pusher started within the interval waits it out, so the timing holds across pusher processes.
// The entry's push-now mark skips one wait.
// A ledger change carrying it ends a wait early, and so does a new milestone of the hub.
// A level target's entry is removed unless it holds landings, held records, dropped landings or owed hand-overs.
// A parent target is also ahead while it owes a hand-over or the reset past a dropped commit.
// A landing target whose push left every landing standing waits on the push-now mark alone.
//
// # Parent targets
//
// Runs land on the prime's code branch and on a beam pair's code branch.
// The target of the first is the landing target, and the target of the second is the beam pair's own.
// RecordLanding adds a landing to that target's entry.
// It records nothing when origin's parent already holds the tip and the run's board entry is done or gone.
// A parent pass brings the owners up from origin and records again a landing the ledger lost.
// It then settles each landing origin's parent holds, with the run's done write.
// A run whose board entry is gone, as a board sync prunes a done one, counts as done.
// A landing whose settle fails is left for a later pass and holds back no push of the others.
// It drops a landing whose work origin holds under another commit.
// The reset and the hand-over a landing leaves owing are made again on every pass until they succeed.
// The reset is made under the parent lock of the branch, the lock a landing holds while it moves that branch.
// It waits for no one: a lock that is not free at the first attempt leaves the reset owing.
// It pushes the newest tip nothing holds back, and never a commit the parent no longer holds.
// A landing commit no landing records holds back every tip that carries it.
// While its run is still landing, running with a live driver, the run records the landing itself.
// The push is then owed and retried with no notice; otherwise the push is refused.
// Nothing moves while another machine owns the parent or a carried run: the push is refused and recorded.
// A parent target TargetRefused reads as refused starts no pusher; SettleRefused settles it once its way forward ran.
// DecideParentPushRead and StandingFailedPush decide how a landing reads its parent's push from facts already read:
// whether a landing tip is still owed, which refusal read answers, and which failed-push record stands for the parent.
package runpusher
