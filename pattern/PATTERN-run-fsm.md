# PATTERN-run-fsm

## States and the act rule

Rule: Reading or acting on a run's lifecycle state:
only `internal/runfsm`'s states and act rule, over the inputs `pairteardown.ReadRun` reads.

A verb that acts on a run, or a view that draws its state, takes the verdict from `runfsm.Judge`.
While origin's parent lacks a run's work, whether that work is past the merge is read from the local parent branch,
since the landing's push may still be owed.
A run parked on a pending dependency keeps its shed state running, so it reads `Parked` from its park mark.
Only a verb that resolves the park itself sets it aside: a goto, a cancel and the dobby's resume pass.

Held by `TestAct` and `TestDerive` in `internal/runfsm` and by `TestReadRun` in `internal/pairteardown`.

## A transition commits and the run acts

Rule: A transition commits and the run acts at once:
a background pusher brings every commit to origin, records side first, then the code branch.

The transition's commit carries the `Warp-SHA` trailer, naming the code tip, and the `Run-Transition` trailer.
The transition then starts the worktree's pusher, one per target (`internal/runpusher`).
The transition itself pushes, fetches and reconciles nothing, and takes no gate admission.
The tracked intents and the pull-request record keep their own synchronous push.
The landing's board `done` is the parent target's, written once the parent's push landed.

`weaver reset` also marks a transition, outside `statuscommit`, and is the one writer whose code push goes first:
it moves the code branch on origin, then makes its records commit, which names that tip.
It pushes no records itself, so a later push of the pair carries that commit,
and until that lands the run waits, as under "A missing code tip waits".

Held by `TestNew_OrdinaryPath` in `internal/statuscommit`, `TestNewCommitStatusSeam` in `internal/battencli`,
`TestRun` in `internal/runpusher`,
`TestPushPairAnchored_LandsBothSidesAndClassifiesEachRejection` in `internal/fabricengine`
and `TestResetDepsFor_SeamsResetATaskPairThroughTheHub` in `internal/weavercli`.

### An owed push does not hold the run

A push that cannot land because origin is unreachable or a teardown lock is held is owed:
the pusher retries it and writes no owed record, so `PushOwed` stays unset.
A refused push's record keeps its refusal and way forward, `ReadRun` reads it into `PushOwed`,
and the act rule's refusal names that way forward (`FailedPushWayForward`).

Held by `TestPushPairAnchored_LandsBothSidesAndClassifiesEachRejection` and `TestRun`.

## A takeover hands over

Rule: A run whose record holds another machine's takeover hands over, never replays.

A rejected records push that reads another machine's takeover entry at origin's tip
hands the run over through `pairteardown.HandOver`, and a takeover re-runs from what origin holds.
The local pair is kept when the call runs inside it or the run's landing is still owed.
The prime's pusher hands over each batten run its unpushed commits name and replays the rest.

Held by `TestRejectedRecordsPush_ReadsTheTakeover` in `internal/shedengine`,
`TestMerge_LandsAPairOnItsParentAndHandsTheTipsOver` in `internal/fabricengine`,
`TestPushRun_HandsOverOnATakeover` in `internal/pairteardown`
and `TestAdoptIntegration_SecondCloneTakesOver`.

## A missing code tip waits

Rule: A code tip the run's last transition names, missing on origin, makes the run wait;
the owner gives it up after `runfsm.CodeTipGrace`.

A run whose pair stands here and holds the tip is not held, since its pusher owes it.
The owner's dobby pushes a tip its code branch holds and,
past the grace, returns the run to its previous transition.
It does neither while a landing has the run's code worktree on a detached HEAD with a detach marker.

Held by `TestReturnToPreviousTransition` in `internal/shedengine`
and `TestSettleCodeTip` in `internal/battencli`.
