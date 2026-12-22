// Package boardcli is the `lym board` command:
// the task-tracker board's verbs over one `board.json` store, whose entries carry a kind and labels.
//
// Every verb prints JSON through `internal/output`, one object per line, errors included.
// `list` and `find` take `--text` for a compact listing instead; errors stay JSON.
// Every refusal names its way forward.
//
// `open` opens the Board layout of the hub view in the default browser, starting the hub view server when none runs.
// It refuses a run agent's session and a `--board-path` run.
//
// A `PersistentPreRunE` resolves configuration once:
// it loads the Bolt checkout's `_lym/config/board.yaml` through `hubboard.Config`.
// It derives the board data dir from the worktree layout through `lymcwd`.
// The hidden `--board-path` flag overrides the data dir for the detached sync child and skips both,
// so the config is path-only.
// Every verb's board carries the caller's `LYM_STRAND_NAME` as `boardengine.Config.StrandName`.
//
// A payload command's `Use` names its keys in one `{…}` token, written in the grammar `payloadLegend` states once.
// Each parser validates against one `payloadKeys`, and an unknown key is refused.
// The addressing verbs take exactly one key of `entrySelector`: a `slug`, a numeric `id` or a `handle` such as `B4`.
// A payload argument that is a bare handle reads as `{"handle":…}`, and any other bare slug as `{"slug":…}`.
// `upsert` takes `front`, `on_land` and `discussed` only as the entry's stored values, since only lym writes them.
// They mark a front task, its land action and an approved Discussion.
// `upsert` takes `beam`, a project's beam flag, which only `lym beam` sets.
// `upsert` takes `owner_machine` from the effective owner only, and `lym adopt` moves it.
// `upsert` takes `parked`, the operator's reason for a park, from the operator or an orch strand alone;
// `list` carries the park each entry stands under as `parked` and the parked entry as `parked_by`, and `--text` shows it.
// `upsert` takes `triage_skip` from any session: a note's reason full autonomy's triage leaves it out.
// `list` carries it.
// `upsert` takes `motif_reason`, why a bug or enhancement task runs the motif recipe, from any session but a run's agent.
// `entry-types` prints the hub's rule set for what each entry type becomes as a task, as markdown rather than JSON.
// `policy <topic>` prints one topic of the board policy from its spec the same way.
// `intake rules` prints the intake rule set from its spec too.
// `upsert` takes `recur` on a note: the period, daily, weekly or monthly, the prime's dobby files a task from it for.
// `list` carries it too, and `--text` shows it.
// Only the operator or an orch strand sets it, reopens a done such note or changes what it files.
// Any session clears it.
// `upsert` takes `origin_branch`, a string, and `review_pull_request`, an integer: what a sampler task reviews.
// `lym review` files a task with them.
// `get` and `list` carry an entry's `parent_beam`, `root` when the prime is the parent.
// `list` names the machine that owns the hub's prime as `prime_owner`.
// `list` carries each released task's place in its parent's release queue as `queue`, and `queue` moves a task in it.
// The release queue is the order its parent starts tasks in.
// Without `--label` or `--project`, `list --text` shows the root project, the prime, as a P0 row with slug root.
// The row stands before the first project, note or done entry, and last under `--sort`.
// The JSON `tasks` array holds no root row.
// `get` on a project carries its `members`, open apart from done, read from each entry's `project` field.
// `list --project <slug>` keeps only that project's members, `root` naming the entries under no project,
// and those whose project names no project on the board.
// `remove` refuses a project while a member that is not done names it.
//
// `upsert --body-file <path>` reads `body` from a file, or from stdin when the path is `-`;
// it is refused beside a payload `body`, and refused when the file holds a CLI error envelope line.
// `upsert --record-file <path>` replaces an existing entry's stored decision record from a file path only.
// The file must first pass `discussionparser`'s record checks, and a failing file writes nothing.
// The live-branch refusal runs on a probe the verb hands the engine; the verb itself runs no git.
//
// An entry whose status has the run-status form is held by a run.
// These verbs refuse a write that changes a held entry's scope:
// `upsert`, `upsert-batch`, `remove`, `merge`, `set-deps`, `promote` and `intake import` with `into`.
// `set-status` and `prune` never do.
// `rename` refuses to rename a held entry.
// A run agent's session cannot create or promote a task through `upsert`, `upsert-batch`, `merge` or `promote`.
// A session that runs in another hub listing this board's hub in `creel.sandbox_hubs` can, as `sandboxhub` decides.
// The same four verbs add a `warning` naming each step a task's body names that a run's session is refused:
// cloning a hub, writing hub-wide config or creating tasks on another hub.
// A run may take the last two on a hub its own hub lists in `creel.sandbox_hubs`, bar a write of that hub's `creel.yaml`.
// Only the operator or the hub orch takes a refused step, before the task's run starts.
// They also add a `warning` naming each `lym gate test` call in a task's body that the gate refuses a run's agents.
// A whole run of the tmux tier is one such call; `gatecli.RefusesRunAgentCall` judges it over the hub's gate config.
// A saved write whose board files failed to write adds a `warning`.
// Those four verbs, `set-deps`, `set-status`, `remove`, `rename`, `queue`, `intake import` and `prune --apply` add it.
// It names the cause and `lym board rerender`.
//
// A payload's `run_settings` is validated by `configreg.PrepareRunSettings` before the store write.
// A payload's `profile` must name a run profile in the hub's `profiles.yaml`, and `""` clears it.
// A payload's `account` is `auto` or a hub letter, as text, stored as text, and `""` clears it.
// An older build's `default` and account number from 1 to 26, as text or a JSON number, still pass.
// A letter the hub's `claude.account_letters` lacks is refused.
// On the entry's owner machine a value whose account the machine does not register there is refused too.
// Both checks read `shuttleengines.AccountKeeper`; a write from another machine leaves the second to the owner machine.
// A session whose `LYM_STRAND_NAME` carries a slug cannot change any of the three stored values.
// The exception is a beam's orch, on an entry that belongs to its beam both as stored and after the write.
// A run session of a hub that lists this board's hub in `creel.sandbox_hubs` may change the profile alone.
// It may do so on create and on a later write, to any profile none of whose blocks sets `beam.autonomy`.
// The guard stops a mistaken write, not a determined one.
//
// `promote` takes `--recipe <name>`, `--account <value>` and an optional `depends_on`, all set in the promotion's write.
// The promoted task keeps the note's own `depends_on` unless the payload gives one.
//
// A payload's `touches` lists the repository-relative paths the entry's change is expected to touch.
// The board reads a started run's own paths over them, through a reader this package wires.
// They are the paths its branch changed since its parent, read through `fabricengine`.
// They also hold its plan's card targets, read through `planparser`.
// A run whose worktree is not on this machine reads no paths, and its task keeps its touches.
// The sibling notice of a write asks for a chain on shared paths;
// where either task records no paths, it names the shared module labels and asks for touches instead.
// `deps audit` lists each open task's `depends_on` links whose two tasks share no path, and writes nothing.
// `list --text` ends the row of an entry, task or note, that waits on an unmet dependency with `after` and their names:
// a slug of this board, or another hub's entry as its shortname and handle, such as `ten:T3`.
// It shows an entry's project after the labels, as `project <slug>`, then a project's lane, as `lane <lane>`,
// and after that the account a running task runs on, as `account <letter> [<number>]`, read by hubgeom.ListedAccounts.
// The number is the one the task's worktree row on this machine names, and the letter the hub's that maps to it now;
// with no such letter the cell reads `account [<number>]`.
// A task with no row on this machine, and an entry that is no task, show no account.
// A read that fails reads `account not read`.
// `find --text` and a run under `--board-path` show no account column.
// A plain project's `run_settings` hold only the `beam` module's per-task keys other than account.
// A Sketch, or any discussed note whose decision record is stored, becomes a task only with recipe raddle.
// A Sketch whose body changed after its decision record was stored is still promoted,
// and a `warning` names `lym board upsert --record-file` to bring the record up to the body before its run starts.
// `set-status` with a null status on a draft project releases its draft member tasks in the same write.
//
// `get --body` writes the entry's body alone, verbatim.
// `get --record` writes its stored decision record alone, verbatim.
// Kept keys are the board.json keys this binary does not know;
// `get`, `list-full` and the task envelope of `upsert`, `promote` and `merge` print them.
//
// `raddle <slug>` prints, verbatim with no envelope, the approved raddle proposal the raddle store holds for the slug.
// It reads only, and works after the run's landing pruned the Sketch.
// Prune removes the store once neither the Sketch nor any entry it filed is on the board.
//
// The intake verbs work on the hub's own GitHub repository, read through `internal/hubissues`.
// The repository is resolved by `fabricengine.HubRepoURL`.
// Only an intake verb resolves that repository, so every other verb works offline.
// `intake import` prints the slug of the entry it wrote, which for a fold is the entry folded into.
// `intake import` judges the issue's authors from the read that fetched its text and passes the verdict to the board.
// An outsider is any account but the one of the hub's token and those `board.intake_trusted_logins` lists.
// The board refuses an issue an outsider wrote to until the payload's `vetted_comments` says the operator vetted it.
// That is the number of comments the operator read, and the board refuses an issue that now holds another number,
// so a comment added after the vetting is read before it is imported.
// An edit of the issue body or of an existing comment is not seen.
// Only the operator's or an orch's session may say so, and a read that cannot judge the authors writes nothing.
// `intake start` starts the intake agent through `internal/intakeagent` over every open issue no entry records.
// It starts only on the prime's owner machine and never beside a live intake strand.
// Its payload may list issues to leave out while open, and issues already named as waiting, left out while untrusted.
// It prints each left-out issue the listing shows open, marked untrusted where it reads so.
// With more untrusted open issues than `intakeagent.FloodThreshold` it starts no agent, trusted issues included.
// Left-out issues count toward that threshold.
// It then prints `flood` with the first of those issues and their count alone.
// A session of the intake agent's role gets a board that reads the intake record as `boardengine.Config.IntakeListing`.
// `triage start` starts the triage agent through `internal/triageagent` over the notes of one triage line.
// It runs in the prime or a beam, whose dobby concludes the agent from the triage record the verb writes.
// It reads each note again and leaves out, naming them, the notes the triage agent may not take.
// It refuses while any triage record stands.
// It refuses a run agent's session and any machine but the worktree's owner.
// It refuses a payload listing a slug twice.
// It refuses a worktree whose own level gives the autonomy module no note-to-task step.
// A session of the triage agent's role gets a board that reads the triage record as `boardengine.Config.TriageListing`.
// `release-offers` prints, and writes nothing, the draft releases the worktree's autonomy module offers the orch.
// It plans them through `boardengine.PlanReleases`, each entry's level read from its board chain.
// The record lies in the `.lym/beam/` directory of the worktree its name's slug names, or the prime's.
// Such a session's profile change passes the run-settings check, since the board's triage guard judges it.
// Its `intake list`, `import` and `close` take only issues of its listing,
// and its reads write their trust verdicts into the record before any issue text prints or the board is written.
// `intake list` prints only the number of an issue that waits for vetting, under `waiting`, and `close` refuses one.
// Inside a tent `intake close` refuses before any GitHub call,
// and `intake import` writes the board and leaves the issue's comment and close to the operator's host shell:
// its error carries the `close` payload for the operator to run there.
package boardcli
