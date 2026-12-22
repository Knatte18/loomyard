// Package fabriccore holds fabric's rules, as pure functions over what fabric has read.
// A rule's input is the snapshot, the facts read from the hub and from origin,
// and its output is an answer that refuses, asks for another read phase, or lists actions to run.
// The words are "snapshot" and "action list"; neither is called a plan.
//
// The package holds the snapshot, phase, action list and outcome types every rule reads and returns,
// and it is the home of every fabric rule over them.
//
// An action carries every input the one engine runner of its kind needs, as fields a rule sets.
// Where two verbs need that runner to behave differently, the difference is a field of the action too.
// Such fields say what proves the target is the verb's to destroy and what work it must not lose.
// They also mark force, an undo, or a pair the action acts on whole.
// What a runner learned comes back on the action's outcome as produced facts, in fields this package declares per kind.
// A rule, the inverse actions it lists after a failure, and the verb's result read them there.
//
// A snapshot also says which required seams the process has supplied.
// One rule refuses a run that would use a seam that is not supplied.
//
// The failed-push record's rules are here too.
// They merge a new failure and word its notice and way forward.
// They also decide which records leave a push owed or refused.
//
// So are the rules of a side's push.
// They decide the transport retry, the lookup of the branch on origin and the retry of a rejection.
// They also class a failure and word the refusal of a board that was never seeded onto origin.
//
// So are the rules of a pair's origin record and of its beam mark.
// They decide whether the record is marked as a beam's and whether another pair's record is read.
// They also decide how far a read of the commits only origin's branch holds goes.
//
// So are the rules of a pair's push.
// They push the records side again until it lands and class a side that did not.
// They also judge from a branch's local refs whether it is ahead of origin or held there.
//
// So are the rules of judging local branches against origin.
// They choose the branches a reconcile judges, from the worktree lists, the detach markers and the run's parent.
// They decide what is read, when origin is read again and which heads are fetched.
// They also give the verdict on each branch and each entry.
// They give the repair step of a stopped branch, with what that step needs read.
//
// So are the rules of moving the judged branches.
// They order the moves, say whether each branch moves and judge a records branch once its locks were asked for.
//
// So are the rules of removing the pairs of runs origin has ended.
// They decide which pair is torn down next and what each ended entry reports.
// They also decide which branches and failed-push records go with a pair that is gone.
//
// So are the rules of the records push lock.
// They word its holder for a busy report and decide when the holder loop goes round again.
//
// So are the rules of a teardown's remote job.
// They name its failed steps, word the notice of them and give what finishes a teardown that is still pending.
// They also say when the pending record of a gone pair is dropped.
// They also decide the job's remote steps.
// Those steps push the archive tags first, push the branch before its tag and then run each delete on origin.
//
// So are the rules of removing a pair.
// They refuse it, order its local steps, build its remote job and report what it did.
// They also scope the records worktree's dirt that refuses it.
//
// So are the rules of the two sweeps.
// One names the primary records branch, classes each listed records branch and orders the steps of an orphan.
// The other gives the reason each branch on the code store's origin is kept and orders the steps of a candidate.
//
// So are the rules of pruning stale pairs.
// They pick the candidates, say which records worktrees are unowned or protected and list the removals.
//
// So are the rules of a store's daily compaction.
// They say which kind of compaction a store gets and which times a success records.
// They also say which local archive tags are past retention and held on origin.
//
// So are the rules of the owner archive.
// They say which local tips are archived, which tags on origin are listed and in what order.
//
// So are the rules of judging an origin branch under a new pair's slug.
// They say whether it makes the pair live, can be replaced or is refused, and which answer to read next.
//
// So are the rules of the teardown lock.
// They say when a detached push yields with nothing pushed and word the refusal for a held lock.
//
// So are the rules of a records push that meets a takeover entry.
// They name the runs whose entries are read and judge each entry, one read at a time.
//
// So is the flow that takes a run over to this machine.
// It refuses an unsupplied process.
// It orders the archives, the move onto origin, the landings and the dropped mark.
// It also lands the entry on one records branch, retrying a rejected push.
//
// So is the flow that hands a run over to another machine.
// It settles the owed code tip and orders the archives and the parent's reset.
// It words the notice and writes the mark last.
//
// So are the rules of replaying local records commits onto their upstream.
// They say which commits are skipped and how each changed path is carried, and word a conflict stop.
//
// So is the flow of a records replay.
// It narrows the ended set to the runs this machine's own landing has not reached.
// It classes each local commit as dropped, set aside, picked or applied by entry,
// and it restores the starting tip when a step past the picks fails.
//
// So is the flow of a pull.
// It refuses an unsupplied process.
// It brings the weft level by a pull, or by a replay under the replay's locks.
// It moves warp by a reset, refusing a dirty, rewound or unreachable warp and re-anchoring after a rewrite.
//
// So is the flow of the Bolt pull.
// It fetches with no lock, reads under the push and board write locks, and fast-forwards or replays.
// A board whose upstream does not descend from the upstream tip it last held is realigned from that tip.
// Under the locks it first commits the uncommitted files a registered Bolt replayer claims.
// It skips a failed fetch, a board dirty with a file no replayer claims, and a diverged board.
//
// So is the flow of the hub pull.
// It pulls the board, the prime and each local beam in turn.
//
// So is the flow of a pair's fast-forward to its upstream.
// It refuses a merge record, a dirty code worktree and a move that is no fast-forward.
// Otherwise it lists the records pull before the code reset.
//
// So is the flow that reads a code branch's tips.
// It asks for each ancestry answer only while the relation to the upstream depends on it.
//
// So is the rule of when a kept answer about a code HEAD still holds.
//
// So is the flow of the reconcile sweep.
// It walks each pair, recreates or adopts a missing records worktree and records a missing anchor marker.
// It rewires a broken junction set and removes the stale junctions, then compares the warp binding.
// It settles a pair's anchor marker from the marker's reads, refusing a blank one.
//
// So are the rules of the task patch's skip list and of a history that only merges from the parent made.
//
// So is the flow that discards a task branch.
// Its local half tags the tip before it deletes the branch, and builds the job of the half on origin.
// That half pushes every tag it needs before it deletes the branch there.
//
// So are the rules of a merge.
// They hold the closed guard reasons, the merge record and its outcomes.
// They pick the source commit and class a side against its upstream.
// They also make the conclude checks and map the conflicted paths.
// A check over several git answers names the one read it needs next.
//
// So are the flows of a merge-in and of a merge.
// They refuse, read before and under the write lock, and list the sync, the start and the conclude.
// They undo a failed start, and a conflicted merge into a target.
//
// So are the flows that continue a merge, abort it and stage its resolutions.
// They refuse under the write lock for a continue and an abort, and stage nothing before every path is placed.
// They also give the answers of the mid-merge probes.
//
// So is the flow that returns a run to its previous transition.
// It refuses an unsupplied process.
// It reads the transitions and the status at the previous one.
// It lists the rewind and its commit.
//
// So are the rules of the runs origin has ended.
// They say which runs the run ledger on origin ends, at its tip and then through its history.
// They also name the read that decision needs next.
// They also say from a run's status rows whether this machine's own landing has passed its Finalize merge.
//
// So are the rules of the hub workspace file's layout.
// They say which folders each file lists, in what order and under what name.
// They also say which generated beam files are stale.
//
// So are the rules of the exclude lines fabric writes and strips.
// They take the census of a repository's other worktrees, which keeps a line one of them still needs.
//
// So are the rules of the wired and pathspec name sets.
//
// So are the rules of what each junction and the scratch link need.
// They say which junction removals refuse and what an unwire reports.
//
// So is the flow that reads which branch a pair stands on.
// It reads locally first, and from origin only when nothing local names the pair.
//
// So are the rules of an add's pre-flight.
// They refuse a parent an add cannot fork from or a branch another worktree holds.
// They also say whether a new pair moves to another anchor.
//
// So is the flow of an add.
// It refuses an unsupplied process and refuses before anything is made.
// It creates the pair's two worktrees, then wires and records the pair.
// On a failure it lists the inverse of every step it ran.
//
// So is the flow of a checkout.
// It refuses before switching, then switches both sides and re-wires.
// On a failure it switches both back and deletes a records branch it created.
//
// So are the rules of a clone's refusals and ways forward.
// They say what in a hub counts as work origin lacks, and which shortname and anchor a clone takes.
//
// So is the flow of a clone.
// It refuses its arguments before anything is fetched, and reads origin only when a refusal or the hub's name needs it.
// It makes the hub, and tears down a half-built hub on a failure.
//
// So are the rules of a one-repository clone's seed push that failed.
// They say whether origin may have taken it all the same.
// For a push origin never answered, they list origin's ref, withdraw a pushed tip and keep or roll back the hub.
//
// So are the rules of the commit trailers.
// They validate and append them, and read the last value of a key.
// They also parse the records of the trailer scan and list the commits that carry a key.
//
// So are the rules of the correspondence index.
// They rebuild its entries from the scanned trailers and walk them to the newest one still reachable.
//
// So is the flow of a commit.
// It refuses a never-committed path or a secret file before any lock, then commits the warp side before the weft side.
// It composes the weft message and records the correspondence of a weft commit made on a born warp.
// A records commit stages only the pathspec entries that match a path of its worktree.
//
// So are the rules of the anchor.
// They word the refusal of a blank marker and pick the directory a tree's anchor is read from.
// They decide whether taking an upstream in would cross an anchor change, naming the next read it needs.
// They also judge a requested anchor and the uncommitted changes a move would start from.
// They word the way forward of a standing move record.
//
// So are the rules of a move of records content between anchors.
// They say which wired names move and which only stay in the commit.
// They refuse an occupied destination and give the commit its paths and message.
//
// So is the flow of an anchor change.
// It settles the change's kind, whether the records already carry it, and the refusals made before anything moves.
// It lists the unwiring and the move or integration under the weft write lock, then the wiring with no lock.
// A failure before the records commit or branch move lists the undo, and a later one leaves the move record.
//
// So are the rules of the one-repository layout and of the probes a clone makes before any hub exists.
// They read the records namespace from refspecs, name what marks a records store and word an unreadable layout.
// They parse origin's layout and refuse a one-URL clone it rules out.
// They judge whether a records candidate is bound, naming each read that judgment needs next.
//
// So are the rules of reading another pair's records tags and of setting uncommitted paths aside.
// They name the tags only origin holds and order a slug's records tags.
// They parse the uncommitted paths to set aside and name the set-aside tag.
// They also give each commit of a first-parent list its position.
//
// So are the rules of the board branch's squashed history.
// They date each commit of its first-parent chain by its effective day, and read the trailer of a folded commit.
// The fold rule plans which old days of the chain fold, and into which commits, and writes the chain that fold gives.
// A check compares a rebuilt chain with the chain it was built from, before anything is pushed.
// The squash verb's rule orders the owed push, the pull, the import, the leased push and the closing pull.
// Its verdict says whether the attempt squashed, had nothing to fold, was refused or failed.
// The realign verdict judges a board branch whose origin tip does not descend from the tip it last held.
// It moves the branch onto origin's tip, replays its own commits from that tip, or keeps the ordinary replay.
//
// So are the rules of a rewrite.
// They read the values of a branch's remote-tracking reflog.
// From them they judge whether origin rewound the branch past commits this machine holds.
// They also judge whether origin replaced its history with commits this machine never held.
// They also judge whether a local commit is left unpushed.
//
// So are the rules of a committed tree's anchor.
// A marker that is not blank wins, else the shallowest directory holding a wired name, else the fallback.
// They also move a path between two anchors.
//
// So are the rules of reading a run's code tip from origin.
// They say when a kept reading still answers and whether a transition's tip is missing from origin.
//
// So is the rule of restoring a detached code worktree.
// It drops a stale marker, leaves the worktree as it is or checks the marker's branch out again.
//
// So are the rules of a failed push's owing and of a reconcile's fast-forward.
// A busy push lock, an owed takeover pass or only owed failure classes leave a push owed.
// A dirty path the move changes blocks a reconcile's fast-forward, and a held push lock is waited on up to a bound.
//
// So are the rules of what a code reset does to a pair's remote task branch.
// It skips, refuses when origin holds commits the checkout lacks, or updates under a lease on origin's tip.
//
// So is the rule of which pairs a local drop acts on.
// It skips the prime, another run's pair and a detached pair, and acts only on a pair holding commits origin lacks.
//
// So are the rules of reading a pair off the worktree list.
// They decide which live worktree stands on a branch and whether a path is a registered linked worktree.
// They decide whether a task path holds a worktree, a stray directory or nothing.
// They also decide which record paths are present to commit and the newest commit time of a pair's sides.
//
// So are the rules of a commit's merge guard, of a board write's paths and of the reason a pair is not clean.
// They say which merge state refuses a commit, and which written board paths are staged and which recorded as written.
//
// So are the rules of a pair's health.
// They say whether the records branch is the one paired with the code branch.
// They say whether each wired junction is present, a link and pointing at its target.
// They word the junction verdict a code worktree reports.
// They also give the sync line a pair's status reports and the entry a failed pollution scan records.
//
// So are the rules of a hub's code store binding and of a clone's own checks.
// They compare two code store URLs and settle a recorded binding against a supplied URL or the code origin.
// They also say where a hub's repository URL comes from and derive a hub's name from a URL.
// They refuse a clone's unusable directory and a fresh code store with nothing checked out.
//
// So are the rules of reading landings off a branch's first-parent commits.
// They say which commit lands each run and whether a branch is ahead by owed tips alone.
// They also say how a move of the code worktree onto a landing tip ends.
//
// So are the rules of a beam's own line.
// They say whether its parent branch is known and which commits only record state.
// They also say which commits a merged pull request lacks.
//
// So are the rules of what proves a destructive action's target is the verb's.
// One answers for a path and one for a branch, each refusing a target that no proof covers.
//
// So are the rules of which host git operations run and where a records write goes.
//
// So are the rules of which local commits are rescued before a branch moves, and of which config files changed.
//
// So are the rules of what a removal leaves behind, of when a pair is complete and of which code worktrees are skipped.
//
// So are the rules of an archive tag and its namespace.
//
// So are the rules of who may move a worktree's anchor and of what a failed move leaves to do.
//
// So are the rules of removing a pair by the verdict on its run's entry.
// They give the verdict, the removal it asks for and the settling of a pair already gone.
//
// It imports only the standard library and internal/fabriclayout.
// It runs no git, starts no process, touches no filesystem and takes no lock.
// What reads a snapshot's facts and runs an action list lives in internal/fabricengine.
package fabriccore
