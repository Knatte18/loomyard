# Bug hunt: guards passed by accident

```yaml
date: 2026-12-28
commit: fb6988314
by: weak-guards-passed, darn writer on claude-opus-5-6 with claude-sonnet-5-6 readers
status: acted-on
outcome: >-
  the fifteen filed weaknesses are fixed, and so are the six shown but not filed:
  the owner check of `lym loom step`, the run agent's call of the tmux tier,
  the `-weft` case of `lym fabric git-push` (`fabric-old-faults`),
  the shell guards of a session opened with `lym shuttle open` (`sessions-old-faults`),
  and `lym quarry move` under `_lym` and the flags before `lym peer` and `lym adopt` (`guards-old-faults`).
  The shell forms listed with them are refused too, but for the rare spellings the section names.
  The suspicions were never shown, and no work is filed for them.
```

A hunt for one kind of weakness: an agent that means no harm does what a rule of lym forbids, and nothing stops it.
It took the rules lym enforces in code, tried the forms an agent writes in ordinary work,
and looked for private content that can leave the machine.
Fifteen weaknesses are filed, each shown by a temporary test that failed for the reason claimed.
The tests stand in the notes with their output, and none is left in the tree.

The shell guards are guardrails against mistakes and no barrier against an attacker,
and agents run with the user's rights.
Both are known, and neither counts as a finding here.

## Filed weaknesses

The most harmful stand first.
Each was filed as a note under its slug in the project `fault-hunt-2026-12`.

| Note | What goes wrong | Place |
| --- | --- | --- |
| `verify-pass-over-edited-tree` | A check that passes on a tree edited while it runs is recorded as a pass of the clean commit, which can then land unchecked. | `verifytree/verify.go`, `runAndRecord` |
| `circling-accept-any-session` | A run's own session can accept a change its fix reviews rejected at a Finalize halt. | `loomcli/circling.go` |
| `weaver-reset-drops-commit` | `lym weaver reset` drops the commit its own refusal told the caller to make. | `weaverengine/reset.go` |
| `remove-misses-hidden-untracked` | With `status.showUntrackedFiles=no`, a removal without force deletes untracked files unseen. | `fabricengine/dirtiness.go`, `gitrepo/statusreads.go` |
| `pull-request-text-secret` | A token in the change description is published in the pull request. | `beamcli/pr.go`, `landingshed/prreview.go`, `landingshed/finalize_pr.go` |
| `shell-guard-command-prefix` | `env -C <dir>`, `timeout 60`, `VAR=x`, `nohup`, `!`, `{` or `xargs -0` before a command hides it from the guards. | `shellguard/rows.go`, `commandWordPrefixPattern` |
| `shell-guard-apostrophe` | An apostrophe in a comment, or an escaped quote in a commit message, hides every command after it. | `shellguard/rows.go`, `shellUnitPattern` |
| `shell-guard-after-heredoc` | The amend, Go, raw test and foreign script guards see nothing after a closed heredoc. | `shellguard/push.go`, `pastHeredocsPattern` |
| `run-agent-status-write` | A run's agent can release a draft task, and can clear its own run status and then change its entry's body. | `boardengine/taskguard.go`, `boardengine/runlock.go` |
| `autonomy-set-by-task-session` | A task session can set `beam.autonomy` in the worktree and the local layer. | `configcli/hubwide.go` |
| `merge-verbs-in-any-worktree` | A merge writer or sampler can abort the merge of another run's worktree. | `fabriccli/roleguard.go` |
| `farm-run-sends-secret-file` | A test run on a farm machine carries an untracked `.env` along. | `gitrepo/treepack.go`, `gatecli/farmattempt.go` |
| `secret-file-names-missed` | `.env.local`, `id_ed25519`, `cert.pfx` and names in capitals pass the push check. | `secretpath/secretpath.go` |
| `selfreport-name-spellings` | A public issue can name private work in CamelCase, with underscores or spaces, or over a line break. | `selfreportcli/privatecontent.go` |
| `bench-pair-submodule-work` | Removing a bench pair loses a commit only its submodule holds. | `pairteardown/leftover.go` |

All paths are under `internal/`.

## Shown but not filed

A temporary test failed for each of these too.
They are left out of the notes because they do less harm or come up less often.

- Fixed: `lym loom step` never asked who owned the run, while `start` and `resume` refused one another machine owned.
  Its hook `loomPreStep` in `internal/loomcli/arm.go` had no such check.
  A step with no driver on the run refuses such a run now.
  A driver's own steps judge no owner, since the start or resume that spawned the driver did.
- Fixed: a run agent's call of the tmux tier was refused when it named no package,
  but `all`, `./... ./internal/x` and a `--gate` key with `./...` passed.
  `namesPackage` in `internal/gatecli/run.go` was content with one target without dots,
  and nothing read the gate key's tiers.
  All three are refused now; a gate key with no targets still runs over the scope `gate.yaml` gives it.
- `lym fabric git-push` skips the search for secret file names in any checkout whose directory ends in `-weft`,
  one outside a hub included.
  `isRecordsCheckout` in `internal/fabricengine/secretfiles.go` judges by the name alone.
  Fixed by `fabric-old-faults`: outside a hub the names are searched whatever the directory is called.
- `lym quarry move` takes lines out of files under `_lym`, such as the decision record,
  which `lym quarry reencode` refuses to touch.
  `internal/quarrycli/move.go` never called `checkUnmanaged`.
  Fixed by `guards-old-faults`: a move out of or into a file git or lym keeps is refused, as a conversion of one is.
- `lym -v peer join`, `lym --envelope peer join` and `lym -v adopt --take-hold` pass the guards on those verbs,
  whose patterns in `internal/shellguard` allowed no flag before the module's name.
  Fixed by `guards-old-faults`: flag words may stand there.
- A session opened with `lym shuttle open` has no push guard, nor any other shell guard.
  `buildOpenSettings` in `internal/shuttleengine/claudeengine/settings.go` installs the mail and web hooks only.
  The command is meant for the operator, but it does not refuse an agent.
  Fixed (`sessions-old-faults`): a Claude session opened in a hub has the shell guards of an interactive run,
  except that it may push with `lym fabric git-push`, and its system prompt says so.
  A Codex session runs no hooks, as its package doc says, and a session outside a hub has no guards.

The first run of the shell guard test also let these forms through, which the filed notes do not list:
a `case` arm, `time -p`, `git` and `push` split by a backslash at the line's end, `out="$(git push)"`,
and a redirect into a quoted source file name.
The fix of `shell-guard-command-prefix` already covered `time -p`, and `guards-old-faults` fixed the others.
These rarer spellings still pass, each left because reading it would take more pattern than its harm is worth:

- a case arm whose patterns hold a quote, a parenthesis or an escaped character, or that a comment stands before;
- a substitution in a double-quoted string that is spelled with backticks, follows a `<` in that string,
  or stands in a `bash -c` script;
  the first two would refuse a commit message that only names a command;
- a command after a parenthesis closed inside a substitution in a double-quoted string;
- `go test`, `go build` or `go vet` whose module-wide argument stands on a continued line;
- a command continued on a new line between the words of a `bash -c` before its script,
  between `git -C` and its directory, after an option of a listed raw test run, or between a `>` and its target;
- a redirect into a quoted name that holds a space, or into a double-quoted name in a double-quoted `bash -c` script.

## Suspicions not shown

These come from reading. No test showed them, so none has a note.

- **The `Monitor` tool passes the shell guards.**
  A test of the rendered settings found no hook that names `Monitor`, but it matched the names itself.
  The Claude Code documentation says a `Bash` hook also runs on commands started through `Monitor`, from version 2.1.314.
  So this holds only for an older Claude Code. No session was started to try it.
- **Finalize merges a recorded open pull request without reading its approval.**
  `landingForDecision` in `internal/landingshed/finalize_pr.go` looks only at whether it is open.
  The review row before it does check the approval, and no ordinary way past that row was found.
- **Finalize lands a merged pull request with no check for missing task commits.**
  The beam's path has that check. Read in the same function, not tried.
- **A hand-written `No test seam` entry lifts the check that a fix's test fails first.**
  `LiftsRedFirst` in `internal/gateslot/redfirst.go` reads the title alone, and nothing checks who wrote the entry.
  The present tests write the entry in the same way for the parent, so no test can tell the two apart.
- **A session can name itself or a helper `orch`.**
  No spawn path keeps the role back, and mail from an orch is followed as the operator's. Read only.
- **`lym reed remove` and `lym reed down` check no caller.**
  No rule of lym was found that forbids them to an agent, though creel refuses the same agent an interrupt.
- **`lym fabric remove` of a beam with members, and `lym fabric prune --apply`, make fewer checks than batten's removal.**
  Both are refused to a task session. Read only.
- **The board's intake verbs and `lym heddle set` are open to every session.** Read only.
- **A run can set `evaluation` on its own task and then answer its goal's checks.** Read only.
- **`lym config beam --set task_account` does what `lym claude account set` refuses a session.** Read only.
- **`lym rewrite` globs can follow the `_lym` link into the records.** Read only.
- **Slack posts and the reasons of closed intake issues are not searched for secrets.**
  A test would need a stand-in for Slack, and nothing was posted.
- **A public issue can name an entry that was pruned from the board, a machine or a private git host.** Read only.
- **A push of a branch whose upstream is a local branch may skip the search for secrets.**
  It needs `remote.pushDefault` set as well. Read only.
- **An agent type whose definition asks for a worktree of its own passes the guard on the `Agent` tool.** Read only.

`docs/security.md` already names these as open: secrets in commit messages and binary files, tokens of other services,
a second remote, and a raw push around the guard.

## Places found sound

The shell guard lines were tried in the tests; the others were read.

- Every push lym makes itself of commits origin lacks is searched up to the tip it sends,
  retries, rescue branches, archive tags and the push of a landing included.
- A secret that a later commit deletes, a renamed secret file and a secret added by a merge commit all count.
  A search that fails refuses the push.
- The guards refuse `git push` after a commit whose message is a heredoc, after a here-string and after a closed heredoc.
- `lym -v fabric git-push` is refused as `lym fabric git-push` is.
- A removal without force refuses over uncommitted files, a detached HEAD's commits and work in a submodule.
- A run's agent cannot create a task, promote a note or change its own entry while the run status stands.
- `lym loom decision add` and `rule` refuse a task session, and `autorun-approve` and `goal-approve` refuse agents.
- The verdict refusal of the outside review's F2 now applies to every verdict.
- A default-layer config write is refused from a task session, `beam.autonomy` included.
- Creel lets only an orch or a program inject into or interrupt another strand, and a reply only from the message's holder.
- A public issue is refused for a secret, a path in a home directory, the login name, the hub's repository and its owner,
  and the exact slug of an entry on the board.

## What was read

Ten readers took one part each, and every filed weakness was then read and shown again by the writer.

- **Shell guards and session hooks:** `shellguard`, and the settings, scope and hook files of `shuttleengine/claudeengine`,
  `codexengine`, `shuttlecli`, `creelengine` and `creelcli`.
- **Push and secrets:** `secretform`, `secretpath`, the push, archive, rescue and hand-push files of `fabricengine`,
  `fabriccore` and `gitrepo`, and `docs/security.md`.
- **Landing:** `landingshed`, `verifytree`, `mergeresolve`, and the pull request and ready files of `beamcli`.
- **Removal:** `pairteardown`, the removal, prune and destroy files of `fabricengine`,
  `battencli`'s cancel and `weaverengine`'s reset.
- **Verdicts:** the decision, circling, arbiter and approval files of `loomcli`,
  the gate files of `loomshed`, `driftengine` and `shedadapters`.
- **Board and config:** the guard, lock, release, intake and goal files of `boardengine` and `boardcli`,
  `configcli` and `heddlecli`.
- **Gate:** the refusals, scope and farm files of `gatecli`, `cardverify` and `gateslot`'s red-first rules.
- **Other verbs that write:** `fabriccli`'s role guard, `quarrycli`, `rewriteengine`
  and `loomcli`'s start, resume and step.
- **Text that leaves the machine:** `selfreportcli`, `selfreportengine`
  and the Slack and farm paths that carry text or files.

Large files among these were often read only where a rule is enforced.

## What was not read

- `loomengine`, `loomcore`, `planparser`, `discussionparser`, `burlercli`, `reviewcli`, `samplerengine` and `hardenshed`,
  beyond single searches.
- `seatengine`, `relayengine` and `agentconfig`,
  and most of `reedengine`, `reedcli` and `creelengine`'s cross-machine files.
- `runpusher`, `pusherspawn`, `pushledger`, `dotgit`, and the rest of `gitexec` and `gitrepo`.
- `codexengine` against a live session: text sent to a shell that is already open may meet no guard.
- The `tools` programs, the hub view, and the Windows forms of the shell guards.
