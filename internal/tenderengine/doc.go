// Package tenderengine implements the pause, resume, revive and status sequences behind `lym tender`.
//
// Every path and every probe is told through Deps; the engine resolves no working directory and spawns nothing.
// Pair is one hub pair as the sequences see it.
// The hub has one orch per worktree that runs one, and every reading of "the orch" covers all of them.
//
// # Pause
//
// A pause covers the whole hub for an empty slug and one pair for a slug.
// It records an entry and waits a short grace for busy sessions and network operations to finish.
// It then interrupts every covered session still in a running turn with Esc, and reports what it saw.
// A live entry of the same scope adds no entry.
// A program that lifts its pause itself names its process in the request's `Holder`.
// Its pause takes over the live entry an earlier process of the same caller left when it ended before the lift.
// A hub pause someone chose makes a live hub entry theirs,
// so a program's lift leaves the hub paused and names the new caller under `taken_by`.
// A hold is a slug pause whose request carries a hold reason, which the orch sets on one run.
// It stands until a resume names its slug, or until a board entry it waits for has landed.
// A hold over a slug with a live entry sets the reason on that entry.
// A hold can name what lifts it: a board entry that is to land, a step of the operator, or a time.
// An entry resumed during the grace ends the sequence with no Esc.
//
// Each covered session that reads a running turn is recorded in the entry before it is interrupted,
// so a pause killed before its Esc still leaves the session recorded.
// The caller's own session and a session another live entry owns are skipped.
// The engine sends Esc only, never text; it kills no pane, strand or process and never touches the orch.
// A session whose turn ended with background work is sent no key and is listed under `background`.
// A session still running after its last interrupt is reported, not interrupted again.
// A session whose state says a turn runs while its pane shows none is sent no further key.
// It is listed under `turn_not_shown`, since its turn may go on.
//
// # Resume
//
// An empty slug resumes every live entry but the holds; a slug resumes that pair's own entry, a hold included.
// A request that names a landed board entry lifts the slug's hold only while the hold still waits for that entry.
// Either form clears the pause intent of a run before it lifts the run's own entry.
// An empty slug leaves an entry live, listed under `kept`, when the run's intent cannot be cleared.
// It lifts the entry of a run another machine owns and leaves that run's intent alone.
// A resume lifts entries and drives no session beyond giving each one it interrupted one line to carry on.
// An adopt pause is an operator pause: a resume of its slug lifts it.
// A session another live entry still covers moves to that entry with no line.
// So does a session whose line is held back by a live entry added after the lift.
// A resume leaves each orch's session alone.
//
// A lift records each line as owed in the resumed entry before it sends any.
// It clears the mark once the line is sent, found not to be sendable, or left to a live entry that took the session.
// So a resume killed before it sent every line leaves the rest to the next resume that covers those sessions.
// A line stays owed the same way when a resume could not try it, or could not judge its send:
// the liveness reading or the claim failed, or a second pause that has since ended held it.
// A resume killed between a send and its mark repeats that one line.
//
// A lift that lifted at least one entry then spawns the pushes:
// for a pair, its pusher when it holds commits origin lacks.
// It spawns through `Deps.PushPair`, `Deps.PushPrimeRecords` and `Deps.SyncBoardIfOwed`;
// a nil seam spawns nothing.
// The report lists the spawns under `spawned` and a failure under `spawn_failed`; neither fails the lift.
// A pair push is spawned only when the owners can be read, since an unread owner may be another machine.
//
// # Bolt hold
//
// While an adopt hold stands in the board, each machine holds its runs through `bolt-hold` slug entries.
// `SyncBoltHold` settles one dobby's runs against the hold.
// It writes and lifts only `bolt-hold` entries, so an operator's hub entry or slug entry stands.
// A `bolt-hold` entry that carries a hold reason is not lifted once the hold clears:
// it becomes a hold entry of the dobby's, so the run stays held.
// Which of the two happens is decided under the record's lock, so a hold set while the sync runs is kept too.
// While a hold stands, a resume leaves every `bolt-hold` entry standing.
// `Deps.BoltHold` reads the hold the local Bolt records, and a nil seam reads none.
// A resume brings the Bolt up to date through `Deps.PullBolt`,
// and keeps the `bolt-hold` entries of an adopt whose hold and entries land while it runs.
//
// # Revive
//
// An empty slug covers the whole hub; a slug covers that pair.
// Revive never waits for a session.
// It gives one carry-on line, `ReviveLine`,
// only to a session that reads idle-stalled with cause `api-error` at the send's own reading.
// A session a live entry covers is reported `paused` and sent nothing, since resume gives it its line.
// No send is retried, so a second revive finds a revived session busy or done and sends nothing.
//
// A session a revive leaves stopped is listed under `stopped` too, with the reason and the way out.
// One kind is stalled on an API error behind a draft or another held pane.
// The other waits on an answer or ended its turn unfinished.
// A busy or finished session, an orch, and a session a live entry covers are no such stop.
// Nor is a session with no turn since its start or clear, one whose process is gone, or one whose state is unsettled;
// these stay under `skipped` with the state read.
// The engine tells no one of a stop: the caller tells the run's parent and fills in what became of that.
//
// For the hub scope only, Revive then revives each orch `Deps.Orchs` lists.
// It does so through `Orch.InjectRevive` and never types into the orch's pane.
// Two concurrent revives inject at most once.
// Revive sends no key, kills nothing and changes no live entry.
//
// No pause record write lands between a session's coverage reading and its send.
// A pause, resume or orch watcher record write made during a revive waits at most one send's hold.
// An orch session that leaves the stall after its condition is read, within the inject's time to live,
// can still get the line typed.
// That starts one extra turn.
//
// # Status
//
// Status reports the live entries, the network operations in flight, and the holds a pause leaves.
// It adds read-only parts: every live session with its state and coverage;
// the processes running a replaced binary; the processes registered in the owner record with their orphan reading;
// and the owners of local pairs.
// A failed or unsupported reading is reported in its part and leaves the rest of the report unaffected.
// Status reads no transcript and no pane content and writes nothing, so any caller may run it.
//
// # Reap
//
// Reap ends exactly the orphans that a fresh reading of the processes part lists.
// It ends them through the `Deps.EndOwner` and `Deps.EndProcess` seams; a nil seam ends nothing.
// A pid reused since the reading is left alone.
// A reap never ends these, since they are never orphans:
// the hub owner, a pair that exists, a process in a registered worktree and a slug whose batten reads running.
package tenderengine
