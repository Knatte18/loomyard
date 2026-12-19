# Which git commands six git-heavy test packages run, and which can batch

```yaml
date: 2026-12-19
commit: 0bcba8d75
by: git-call-census, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; `boardengine-git-calls-rest` acted on ranks 1 to 5 and 7:
  one fetch where one does, commit first in `StageAndCommit`, `ConfigEntries` read in process,
  equal-end ancestry answered in process, `MERGE_HEAD` read from its file
  and the auto-gc settings written only where a store lacks them;
  of rank 9 it built only the in-process answer of `HasUnpushed` and `HasUnpulled` when HEAD is at the upstream,
  and it replaced the template copy's push with in-process writes;
  `fixture-pair-add-followup-603b7a` writes the push's tracking ref, its reflog entry and a first push's upstream in process,
  the `update-ref -m "update by push"` the study left without a proposal;
  ranks 6, 8, 10, 11 and 12 are still open.
```

`lym gate report`'s `package_costs` shows 2,300 to 9,500 git processes per tier for six packages:
`internal/loomcli`, `internal/battencli`, `internal/boardengine`,
`internal/fabricengine`, `internal/fabriccli` and `internal/gatecli`.
This study counts every git process of one tier1 run of each, by command, argv shape and calling function,
splits fixture setup from the code under test,
and ranks the changes that would let fewer processes answer the same questions.

Across the six packages, tier1 started 38,451 git processes.
Twelve changes to the production git layer and its callers would save about 6,300 of them, a sixth,
and every one of them also cuts the git that production verbs run.
The largest single item is a second `git fetch` that every fetch runs, at up to 1,500 processes.
A long-lived `git cat-file --batch` would serve little:
the census holds 74 `cat-file` and 124 `show` calls,
and the busy reads ask about ancestry, refs, config and worktree state, which `cat-file` cannot answer.

## Method

Each package ran once at tier1 on this machine, one call at a time, from `0bcba8d75` plus `528fa1c38`:

```text
lym gate test --tier 1 --host local --no-carry ./internal/<package> -- -parallel 1 \
  -costkit.git-census=<file> -costkit.git-census-env=LYM_FIXTURE_GIT
```

- The census flags of `internal/testkit/costkit` stand in for the `GIT_TRACE` file the study first planned.
  They write git's own trace2 events, `start`, `cmd_name`, `def_repo` and `def_param`, of every git process to a file,
  so each process carries its argv, its repository and whether it carried the fixture marker `LYM_FIXTURE_GIT`.
  Each package's census holds exactly as many processes as its run's own cost line counts.
- `528fa1c38` makes an in-process command run that is given no arguments run with none.
  Before it, cobra read a nil argument list as the test binary's own flags,
  so the census flags failed every such run in `internal/loomcli`.
  After it, `internal/loomcli` still failed three subtests,
  those of `TestValidatePlanCmd_NamesItsStagesOnStderrPastTheQuietPeriod`, which reach cobra by another path.
  Their git is missing from the census; the five other packages passed.
- A **fixture** process carries the marker.
  `internal/gitkit`'s helpers set it, and `internal/hubforge` sets it while it builds a hub.
  A **code** process is any other git.
  `-parallel 1` keeps one test's code git out of another test's hub build, so the split is exact.
  Much fixture git is production code that a hub builder drives, so every proposal below saves on both sides.
- A **child** is a git started by another git, such as the `upload-pack` of a fetch; a **root** is any other.
  A **direct** root is a test or kit running `git` by name;
  a **layer** root goes through `internal/gitexec`, which runs git by its absolute path.
- trace2 carries no Go stack.
  The calling function of each argv shape was found by matching the shape to its call site in the source,
  and the order of the calls shows which verbs ask a read again.
- The runs' times are not compared: `-parallel 1` and the census make them slower than a gate run.

## Totals

| package | git | fixture | code | children | direct roots | layer roots |
|---|---|---|---|---|---|---|
| `battencli` | 8,537 | 3,217 | 5,320 | 2,775 | 561 | 5,201 |
| `fabricengine` | 8,508 | 3,361 | 5,147 | 2,791 | 1,112 | 4,605 |
| `loomcli` | 7,900 | 3,432 | 4,468 | 2,048 | 635 | 5,217 |
| `boardengine` | 5,382 | 3,190 | 2,192 | 1,896 | 828 | 2,658 |
| `fabriccli` | 4,791 | 1,935 | 2,856 | 1,551 | 693 | 2,547 |
| `gatecli` | 3,333 | 1,061 | 2,272 | 452 | 470 | 2,411 |
| all six | 38,451 | 16,196 | 22,255 | 11,513 | 4,299 | 22,639 |

The config and remote-URL lookups took a fifth of the git in the earlier study,
[test-git-call-sources](test-git-call-sources.md).
They are gone: no `config --list` or `remote get-url` ran.

### By subcommand

| subcommand | git | fixture | code | children |
|---|---|---|---|---|
| `rev-list` | 5,300 | 1,753 | 3,547 | 2,263 |
| `config` | 2,681 | 1,581 | 1,100 | 0 |
| `rev-parse` | 2,429 | 829 | 1,600 | 306 |
| `upload-pack` | 2,311 | 542 | 1,769 | 2,311 |
| `diff` | 2,192 | 467 | 1,725 | 0 |
| `commit` | 2,180 | 1,373 | 807 | 1 |
| `add` | 1,875 | 995 | 880 | 0 |
| `for-each-ref` | 1,763 | 836 | 927 | 1,137 |
| `pack-objects` | 1,723 | 1,115 | 608 | 1,699 |
| `push` | 1,341 | 846 | 495 | 0 |
| `receive-pack` | 1,328 | 846 | 482 | 1,328 |
| `ls-files` | 1,304 | 355 | 949 | 0 |
| `unpack-objects` | 1,249 | 820 | 429 | 1,249 |
| `fetch` | 1,134 | 104 | 1,030 | 8 |
| `status` | 1,106 | 120 | 986 | 74 |
| `update-ref` | 996 | 481 | 515 | 0 |
| `worktree` | 968 | 567 | 401 | 74 |
| `ls-remote` | 943 | 209 | 734 | 0 |
| `merge-base` | 613 | 51 | 562 | 0 |
| `log` | 612 | 166 | 446 | 0 |

The children are the transport of pushes and fetches between local repositories, three to five processes each,
and the connectivity checks those run.
Fewer pushes and fetches is the only lever on them.

### The busiest calls and where they come from

| argv shape | git | fixture | code | caller |
|---|---|---|---|---|
| `rev-list --count @{u}..HEAD` | 1,239 | 645 | 594 | `gitrepo.Repo.HasUnpushed` |
| `rev-list <sha>..<sha>` | 1,200 | 176 | 1,024 | `gitrepo.Repo.CommitsNotIn` |
| `diff --cached --quiet --ignore-submodules=none -- <files>` | 1,024 | 234 | 790 | `gitrepo.Repo.StageAndCommit` |
| `ls-remote origin <ref>` | 912 | 203 | 709 | `gitrepo.Repo.ListRemote`, one pattern a call |
| `config -z --get-regexp <pattern>` | 754 | 312 | 442 | `gitrepo.Repo.ConfigEntries`, from fabric's records-layout read |
| `diff --name-only --diff-filter=U -z` | 693 | 180 | 513 | `gitrepo.Repo.ConflictedFiles` |
| `rev-parse --verify --quiet MERGE_HEAD` | 674 | 180 | 494 | `gitrepo.Repo.MergeHeadPresent` |
| `push <path> <ref>` | 630 | 264 | 366 | fabric's pushes |
| `ls-files --others --exclude-standard -z` | 607 | 0 | 607 | `gaterun.UntrackedFiles`, before and after each tier attempt |
| `for-each-ref --format=… <ref>` | 596 | 1 | 595 | `gitrepo.Repo.BranchCheckouts` and ref listings |
| `merge-base --is-ancestor` | 549 | 46 | 503 | `gitrepo.Repo.IsAncestor` |
| `fetch` | 517 | 51 | 466 | `gitrepo.Repo.Fetch`, first fetch |
| `fetch --prune --no-tags origin <refspecs>` | 500 | 46 | 454 | `gitrepo.Repo.Fetch`, second fetch |
| `update-ref -m "update by push" <ref> <sha>` | 499 | 270 | 229 | the push's own remote-tracking ref write |
| `status --porcelain -z` | 489 | 0 | 489 | `verifytree.DirtyPaths` and `gitrepo.Repo.Status` |
| `config gc.auto 0` and `config maintenance.auto false` | 748 | 436 | 312 | fabric's auto-gc switch-off of each store |
| `rev-parse HEAD^{tree} HEAD` | 254 | 0 | 254 | `gatecli`'s `headIdentity` |
| `git --version` | 253 | 5 | 248 | `gitexec`'s git floor probe, once per lym process |

### Per package, the busiest shapes

- `loomcli`: `rev-list <sha>..<sha>` 331, the staged-diff check 324, `HasUnpushed` 305, `MERGE_HEAD` 241,
  `ConflictedFiles` 227 and `merge-base --is-ancestor` 179.
- `battencli`: the staged-diff check 399, `HasUnpushed` 336, `ls-remote origin <ref>` 315, `rev-list <sha>..<sha>` 220
  and the records-layout config read 207.
- `boardengine`: `rev-list <sha>..<sha>` 274, `HasUnpushed` 250, `push` 124, the records-layout config read 117
  and `ls-remote` 111.
- `fabricengine`: `rev-parse --verify --quiet <ref>` 321, `rev-list <sha>..<sha>` 212, `for-each-ref` 205,
  `ls-remote` 199 and `HasUnpushed` 182.
- `fabriccli`: `ConflictedFiles` 129, `ls-remote` 128, `HasUnpushed` 122, `rev-list <sha>..<sha>` 115
  and `for-each-ref` 113.
- `gatecli`: `ls-files --others` 598, `rev-parse HEAD^{tree} HEAD` 254,
  `git --version` 238 and `status --porcelain -z` 232, all code, from the tier attempts and their tree checks.

## Proposals, ranked by calls saved

Each saving is the count in these six tier1 runs.
Every proposal changes production code, since the calls it removes run in production verbs as well as in fixtures;
the note on each says whether what a verb does or answers would change.

| rank | change | saved | production behaviour |
|---|---|---|---|
| 1 | one fetch in `Fetch` where every configured refspec lands under `refs/remotes/`, the branch's remote is `origin` or unset and no `pruneTags` setting is on | up to 1,500 | same refs fetched and pruned |
| 2 | commit first in `StageAndCommit`; run the staged-diff check only when the commit fails | 896 | same commits; one more process on a commit that fails |
| 3 | read `ConfigEntries` in process | 754 | same answers |
| 4 | answer `CommitsNotIn` with no git when both ends are one commit | 674 | same answers |
| 5 | read `MergeHeadPresent` from the `MERGE_HEAD` file | 674 | differs only for an unreadable `MERGE_HEAD` |
| 6 | resolve `rev-parse --verify` of a ref in process | 414 | same answers in a files-backend repository |
| 7 | write `gc.auto` and `maintenance.auto` only when a store lacks them | 332 | same config |
| 8 | keep `CommitsNotIn`'s answer for a pair of commit SHAs for the process | 283 | same answers |
| 9 | keep `HasUnpushed`'s answer for a pair of HEAD and upstream SHAs | 282 | same answers in a files-backend repository |
| 10 | keep the git floor probe's answer across processes | about 250 | a git replaced in place is probed once its stamp changes |
| 11 | ask ahead and behind in one `rev-list --left-right` | 201 | same answers |
| 12 | list several refs in one `ls-remote` | up to 136 | same answers, read at one moment |

Ranks 8 and 11 share calls:
in 110 of rank 11's 201 pairs one call repeats an earlier one over the same two SHAs, which rank 8 counts.
The two together save 374, not 484, and the total above counts them once.

1. **One fetch where one does.**
   `gitrepo.Repo.Fetch` runs `git fetch`,
   then `git fetch --prune --no-tags origin` over the refspecs that land under `refs/remotes/`,
   so pruning never deletes a ref outside them.
   Each of the 500 second fetches started two children on average, 1,500 processes in all.
   Where every configured refspec lands under `refs/remotes/`, which is git's default for `origin`,
   one `git fetch --prune origin` fetches, follows tags and prunes the same refs.
   The first of today's two fetches names no remote, so it fetches the one in the branch's `branch.<name>.remote`.
   The single fetch therefore also needs that setting to be `origin` or unset, as on a detached HEAD.
   With `fetch.pruneTags` or `remote.origin.pruneTags` on, `git fetch --prune origin` also deletes local tags,
   which today's second fetch does not, so neither setting may be on.
   The two-fetch form stays where any of these conditions does not hold.
2. **Commit first.**
   `StageAndCommit` stages, runs `git diff --cached --quiet -- <files>` to learn whether anything is staged,
   then commits; all 1,024 checks of that shape come from it.
   960 of them were followed by a commit.
   Committing first and running the check only when the commit exits non-zero, to tell "nothing staged" from a failure,
   saves the 960 and costs one process on each of the other 64.
   A `pre-commit` hook would then also run on a call with nothing staged.
   `CommitEmpty` is left out: it checks first to refuse a dirty index, which committing first would commit.
   `StageAllAndCommit` is left out too: during a merge whose result equals HEAD,
   it records no commit today, and committing first would record the merge.
3. **Config in process.**
   Fabric's records-layout read, `recordsStoreClaim`, asks `git config -z --get-regexp` for three keys.
   `internal/dotgit`'s `ListConfig` already reads a repository's config in process for `internal/gitexec`.
   The answer is kept per process,
   so the 754 calls come from separate lym processes and separate repositories, not from repeats.
4. **An empty range needs no git.**
   674 of the 1,200 `rev-list <a>..<b>` calls named one commit at both ends, so their answer was empty.
   636 of them ran in the board repository.
   There the Bolt sync asks after each fetch for the commits ahead of and behind the upstream,
   four calls in a row while the two are one commit.
5. **`MERGE_HEAD` from its file.**
   `MergeHeadPresent` runs `rev-parse --verify --quiet MERGE_HEAD`.
   `MergeHeads`, in the same package, already reads the file from the per-worktree git directory,
   which `internal/dotgit` names with no git.
   The two answers differ only when the file is present but names no commit.
   `ConflictedFiles` stays a git call:
   a cherry-pick or a stash apply can leave conflicts with no `MERGE_HEAD`.
6. **Refs in process.**
   `rev-parse --verify --quiet <ref>`, 323 calls, and `rev-parse --verify --quiet HEAD^{commit}`, 91, read one ref each.
   `internal/dotgit` already resolves loose refs and `packed-refs` in process.
   A repository with the reftable backend would keep the git call.
7. **Auto-gc settings once.**
   Fabric sets `gc.auto` and `maintenance.auto` in each store with one `git config` each, every time it runs.
   332 of the 748 writes set a value the same repository already held.
   Reading the config in process first, as in rank 3, skips them.
8. **Ancestry between two SHAs is fixed.**
   283 `rev-list <a>..<b>` calls repeated an earlier call over the same two SHAs in the same repository.
   The commits between two SHAs never change, so `CommitsNotIn` can keep the answer for the process.
9. **`HasUnpushed` for unmoved ends.**
   282 `rev-list --count @{u}..HEAD` calls followed one on the same repository,
   with no commit, push, fetch, ref write, reset or merge between.
   Fabric's push paths ask it per side and again in the anchored push.
   The census sees only the writes of the run it traced, while another process or the operator can commit at any time,
   and a kept "nothing unpushed" would then skip a needed push.
   So the answer is kept under the HEAD and upstream SHAs, both resolved in process on each call, as in rank 6.
   Answering it with no git when the two are one commit would cut more of its 1,239 calls;
   the census does not record how many found them equal.
10. **The git floor probe.**
    Each lym process runs `git --version` once to check git against lym's floor.
    Keeping the answer in the user state directory, stamped with the git binary's path, size and modification time,
    leaves one probe per git install.
11. **Ahead and behind together.**
    201 pairs of `rev-list <a>..<b>` and `rev-list <b>..<a>` ran back to back,
    as in fabric's push classification and the Bolt sync.
    `rev-list --left-right <a>...<b>` lists both sides in one process.
12. **`ls-remote` in batches.**
    136 `ls-remote` calls followed one on the same repository with another pattern and no write between,
    such as a pair's code and records branches,
    and one call with both patterns serves the two.
    A further 122 repeated a call outright.
    Keeping a listing for them is not proposed: another machine can push at any time, so a kept listing can be stale.

Two smaller candidates are left unranked, since the census cannot measure them:

- `gaterun.UntrackedFiles` lists untracked files before and after each tier attempt, 598 calls.
  Where two tiers run back to back with nothing between, the listing after one is the listing before the next.
- The staged-diff check and the `add` before it could become one plumbing sequence,
  but every such form found starts as many processes.

The other busiest calls have no ranked proposal:

- `push <path> <ref>`: none.
  Each push already goes out in its repository's push round, which sends the refs queued for one URL in one `git push`,
  and another URL needs its own process.
- `for-each-ref`: one call already lists every ref its patterns match.
  An in-process read, as in rank 6, could serve a plain listing of names and objects in a files-backend repository;
  peeled tags and worktree paths need more than the refs, and no saving was counted.
- `merge-base --is-ancestor`: keep the answer for a pair of SHAs, and answer equal ends with no git, as in ranks 4 and 8.
  That saves 166 of the 549 calls (75 with equal ends, 91 repeats), outside the table and the total.
- `update-ref -m "update by push"`: none.
  A push to a URL writes no tracking ref, so this call records it;
  a push by remote name would write it, but would hold the remote-refs lock for the whole transfer.
- `status --porcelain -z`: none.
  One process already answers for staged, unstaged and untracked paths, which plumbing would need several for.
- `rev-parse HEAD^{tree} HEAD`: none, although 147 of the 254 calls repeated an answer within one gate call.
  The start-tree read, the detached front and the check before a pass is recorded each read HEAD to notice a commit
  made since an earlier read, so a kept answer could record a pass on a changed tree.

The fixture side that is not production code is the hub template copy:
`commit --amend --no-edit -- .lym-warp` and `push --force origin HEAD`, 328 and 324 calls, with the push's children,
and `fabricengine`'s rig commits of `ended-runs.txt`, 135 each of `add` and `commit`.
The earlier study weighed that path.
