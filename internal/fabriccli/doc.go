// Package fabriccli is the `lym fabric` command, driving `internal/fabricengine`.
// It is the one git-coordination module over a hub's code side (warp) and records side (weft).
// Every weft branch is its warp branch's name plus the uniform suffix (`fabriclayout.RecordsBranchName`).
// The clone-time primary is included.
//
// # Required seams
//
// Call `InstallRequiredSeams` at start:
// it installs the run-records paths, the run locks and the status codec the engine requires.
//
// # Clone
//
// `lym fabric clone` wires the whole hub in one command, with no follow-up activation step.
// Warp junctions are excluded through the warp's `.git/info/exclude`, never a committed `.gitignore`.
// The warp URL and the shortname are recorded once in the board's binding files:
// `fabriclayout.WarpBindingFileName` and `fabriclayout.ShortnameFileName`;
// the one-argument form derives the hub from them.
// A `--shortname` that a live hub of the machine record, or a hub beside the new one, has is refused before any clone.
// A shortname read from the records that such a hub has gives only the envelope's `warning`.
// A failed render of heddle's files never fails the clone: the envelope's `seam_warning` names `lym heddle render`.
//
// `--reset` tears down only a real fabric hub; a directory named `<name>-LYMHUB` without hub content is left alone.
// `--discard-work` accepts the loss of the work origin lacks, and never that of a pair or an unfinished teardown.
// That work is the stores' unpushed commits, uncommitted changes, stashes and the ignored files lym did not write.
// The unpushed commits are those of the code, the records and the board.
// `--subpath` must stay inside the warp repo.
// `--force-bootstrap` bypasses the weft-candidate guard.
// It does so only for a new weft remote that is neither empty nor lym-anchored.
//
// `--single-repo` takes one URL, the code repository, and seeds a one-repository hub:
// its records and board live under origin's records namespace.
// A plain one-URL clone of an origin holding that board joins it.
// A failure between a seeded clone and its board push removes the seeded hub.
//
// A dev build that joins a hub that is not its sandbox leaves that hub's config as it stands.
// It writes the first config of a new hub, the repo defaults included.
//
// # Add
//
// `lym fabric add --parent <slug>` forks the pair from that live pair of the hub.
// `--adopt-local` makes it over a local branch that already exists.
// Only `--adopt-local` and batten's resume may set `AdoptLocal`,
// so that no unattended run adopts a stale local branch under a reused slug.
//
// A `lym fabric push` that meets the pair's teardown lock held exclusive pushes nothing.
// It returns an ok envelope with `push_skipped`, the commits left local for the pair's next push.
//
// # Remove
//
// `lym fabric remove` ends the pair's reed session before removing a worktree, so no strand outlives it.
// Pending run records in the weft worktree are committed before the archive tag is made,
// so only changes outside the record paths need `--force`.
//
// The removal first runs the run-scope origin reconcile of the slug, since another machine may own the run by now.
// For a hub with no origin remote, or a pair whose task worktree is already gone, the local board decides.
// An ended or owned_elsewhere verdict removes the pair in local mode:
// no archive-tag push, no remote branch step, no board write.
// A `--remote` it drops is named in `remote_skipped_reason`.
// Any other verdict runs the ordinary request.
//
// The removal's network traffic, and its teardown child's, is exempt from every live pause.
// `--force` still answers dirtiness only.
//
// A pair whose task worktree was already removed by hand is finished:
// the remaining teardown runs, and the envelope reports `finished: true` and the `steps` performed.
// A path at the task worktree's location that is not a registered linked worktree is reported in `stray_path`.
// That path is never deleted.
// With `--remote`, a pending-teardown record of a slug of which nothing remains is settled:
// the archive tags origin lacks are pushed, the record is dropped, and `steps` is `pending_teardown`.
//
// A pair a checkout left on another branch also loses the slug's own branches.
// The slug's own records tip is archived.
// The slug's own code and records branches are deleted locally, and with `--remote` on origin too.
// The code branch the pair stood on is deleted locally alone.
// That branch's records branch goes as any pair's does.
// The envelope then names `own_branch`,
// and a kept own branch its reason in `own_branch_kept_reason` or `own_sibling_branch_kept_reason`.
//
// With `--remote`, a weft repo with no origin reports `remote_skipped_reason` and still exits 0.
// A failed remote deletion exits non-zero with `remote_branch_error`.
// A weft branch that moved on origin since the archive read it is kept with `remote_branch_kept_reason` and exits 0.
// A task branch not yet landed is kept on the warp origin with `remote_code_branch_kept_reason`.
//
// # Cleanup
//
// The primary weft branch is the weft pairing of the branch the Bolt checkout is on, and stays protected.
//
// The weft sweep's dry run makes no network call without `--remote`.
// With `--remote` the sweep also lists each weft branch that only the weft origin holds, as `origin_only`.
// It leaves out the branch of a run another machine owns, and one whose need it cannot tell:
// a slug the local board lacks, or a name that ends in such a run's slug or a standing run's.
// Any other branch whose run stands at its entry on origin's board is listed as skipped and kept.
// So is one whose slug has a local set-aside tag on a commit carrying the review mark, since its author owns it.
// `--apply` archives origin's tip and deletes the branch there, and keeps one that moved since the listing.
// When origin or its board cannot be read, `origin_only_skipped_reason` names the cause and the exit code is unaffected.
// A weft repo with no origin reports `remote_skipped_reason` once and exits 0;
// a failed remote deletion exits non-zero with the reason in `entries[].remote_error`.
// `--apply` exits non-zero when a local branch deletion fails; a protected entry exits 0.
// `--apply --remote` pushes a slug's local `archive/<slug>/*` tags before it deletes that slug's weft branch on origin.
// It pushes the tags origin lacks, including one a takeover kept when it dropped the pair's local commits.
//
// The warp task-branch sweep `--remote` adds runs after the weft sweep.
// A branch is fabric-managed when the weft origin holds its weft branch or an `archive/<slug>/*` tag.
// The tag counts only when the branch is the slug itself or the configured branch prefix and the slug.
// A branch whose tip is the head commit of a merged pull request counts as landed, whatever the default branch holds now.
// `--apply` deletes only candidates, leased to the tip observed;
// a failed deletion exits non-zero with its reason in `warp_entries[].error`.
// When GitHub cannot be reached, every task branch is kept and `warp_skipped_reason` names the cause.
// The weft sweep still runs and the exit code is unaffected.
// On a one-repository hub, `plain_archive_tags` lists each archive tag under origin's plain `refs/tags/`.
// Each entry carries the commands that move it under the records namespace.
// A listing that fails is named in `plain_archive_tags_error`, which replaces `plain_archive_tags`.
// It leaves the exit code alone.
//
// # Anchor
//
// `lym fabric anchor [<slug>] [--set <dir>]` prints the anchor of the named worktree, the acting one when none is named.
// With `--set` it moves the anchor.
// An unfinished run refuses the move.
// A run the prime's record names cancelled counts as ended, whatever the kept pair's own status says.
//
// A move ends the dobbies it must, sparing the push, sync and orch roles, and starts them again on every path out.
// The move first waits while an owner it ends holds a live `view-action` record.
// A failed start is `dobby_start_error` with the way forward `lym beam start`, and the verb exits 0.
// A prime's move also ends and restarts the hub's Slack relay; a failed start is `relay_start_error`.
// An error from finishing the move, after the move record was removed, fails nothing and is reported as `push_error`.
// The verb holds no lock against a session, a hand pass or a `lym beam dobby` started meanwhile.
//
// # Pull
//
// A `lym fabric pull` that re-anchors the records reports the fields below.
// Its baseline is in `anchor_warp_sha` and `anchor_weft_sha`.
// Its new anchor commit is in `reanchor_weft_sha`.
// The refusal over a task branch that origin rewound names the two ways to settle it.
// A pull run again after a refusal judges the branch as it then stands, so it may refuse for another reason.
//
// # Push by hand
//
// `lym fabric git-push` runs git push with the arguments after `--`.
// It makes the check for secrets that every push of lym's makes.
// It works in any repository, one outside a hub included.
// It is what a way forward names where no other verb does the push.
//
// # Parent locks
//
// A verb that takes a parent lock first writes the ledger landings that a standing landing-queue move mark
// on that branch owes.
//
// # Merge
//
// Conflicts are a result of `merge-in`, not a failure to run again differently:
// the pair stays mid-merge until every conflict is resolved, staged and concluded, or the merge is aborted.
// `merge-stage` is required because `merge --continue` gates on the git index.
// It is also required because `git add` cannot stage a path through a junction.
// A `--continue` with conflicts remaining lists them in `unresolved`, separate from `conflicts`,
// so a script tells a conflict result from a hard failure by the `conflicts` key alone.
// It refuses a recorded merge that git has dropped, with nothing left to commit, and names `merge --abort`.
// Only `merge-in` resolves conflicts in its own worktree;
// `merge` self-aborts on a conflict with `fabricengine.ErrMergeInRequired` naming the source branch.
// `merge --abort` resets the code to its pre-merge commit.
// On a branch with commits made since the merge started it keeps them and removes the merge record alone.
// It refuses when a git merge is live on such a branch.
// It also refuses when the record names a conclude commit, or the branch's head is, or for a squash may be, that commit.
// A merge task's darn writer may run these verbs in its own worktree:
// `merge-in`, `merge-stage`, `merge --continue` and `merge --abort`.
// A sampler session may run the same four in its own worktree.
// Either is refused them in any other worktree of the real hub.
// The in-flight warning on `merge-in` names the Weaver run.
// An already-up-to-date `merge-in` and a hard failure carry no `warnings` key.
//
// # Sandboxed-role guard
//
// A task session's strand, any role but the orch, runs only the reader verbs on the real hub.
// It runs every verb in a hub under its own worktree's sandbox root, `.lym/harden-sandbox` at the worktree's anchor.
// The guard judges the directory the verb acts in: the cwd or a clone's `--into` destination.
//
// A darn writer on a run with the research, groundwork or driver profile makes its own bench pairs on the real hub.
// A bench pair's slug is the task's slug, `-b` and a positive number.
// The writer runs `add` and `remove` from its task worktree or its records sibling,
// and an `add` takes neither `--parent` nor `--adopt-local`, so the pair forks from the task branch.
// The recipe and the profile are those of the run's identity record in that worktree, `_lym/usage/run.json`.
// The writer's exemption covers no slug that a batten run directory names, since that pair is another run's.
// A slug that only a board entry names passes, since the guard reads no board.
package fabriccli
