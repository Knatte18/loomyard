# Files an agent writes that lym acts on outside a tent

```yaml
date: 2026-12-30
commit: 2d24b5fe8
by: tent-files-lym-acts-on, darn writer on claude-sonnet-5-6
status: open
outcome: >-
  open; a config load no longer reads the `.env` of a hub's worktree,
  while the per-task beam lookup, whose keys name no program, still does;
  the orphan sweep no longer removes folders no run made (run-dir-sweep-anywhere),
  the hold on a landing now covers the .claude settings files, .claude/hooks/ and .mcp.json;
  agents write in folders apart from lym's own, and an agent in a tent can write only those of its kind,
  by `--write` at its start and with no `LYM_TENT_…` variable in the policy (docs/guides/gates-in-tents.md);
  a start in a run refuses foreign links and renders the instruction files anew;
  a missing protected name in the code worktree is still open to an agent that writes code.
```

A policy can close almost all of lym's own state, with two `read` lines on the `_lym` and `.lym` folders of the records worktree.
It cannot do so by naming single files: lym replaces its files by rename, and a `read` line on a replaced file is gone.
lym must change before the lines hold and the agent can still work, by roughly 1,500 to 2,500 lines, a guess,
not counting what it takes to run code in a tent.
Today a writer can get round a tent through the links `_lym`, `.lym` and `.scratch` in the code worktree,
a new `.env` there, a protected name such as `.claude` or `.mcp.json` that is missing at the start,
and the files its own run must write beside files lym acts on.
The changes to lym listed below do not close the missing protected name.

## What was tried

tenter v1.4.0 with bubblewrap 0.11.1 on Linux 7.3.0, with plain shell scripts in place of agents.
No Claude ran in a tent, and no policy listed the `claude` pack or a login.
The file trials ran on a pair of the sandbox hub `sand`, with the pack `git`.
The proposed policy below ran on a throwaway folder layout with the same links as a pair, also with the pack `git`.
Each result is one run.

| What was tried from a tent | Result |
| --- | --- |
| Write a file under a `read` folder or `read` file line | Refused |
| Rename over a file with a `read` line, or rename the folder with the line | Refused, `Device or resource busy` |
| Rename a parent or grandparent of a folder with a `read` line | Refused, `Device or resource busy` |
| Hard link a file of a `read` folder into a writable folder | Refused, `Invalid cross-device link` |
| Make a folder that a `read` line names and that was missing at the start | Made, and open for writing |
| Make a new folder that a `read` line with `*` would have matched | Made, and open for writing |
| Write a file, or folder, that lym outside made after the start, under a `read` folder | Refused |
| lym outside replaces a file with a `read` line by rename | The line is gone: the tent writes the new file |
| `lym reed add` outside while `.lym/reed.json` had a `read` line | The same: the tent appended to `reed.json`, and lym then refused its own state file |
| lym outside replaces a file with a `write` line inside a `read` folder | The line is gone the other way: the file is read-only |
| lym outside replaces a file inside a `read` folder | Still closed |
| lym outside removes a `read` folder and makes it again | Open for writing |
| lym outside renames a parent of a `read` folder and makes the path again | The new folder is open; the moved one stays closed |
| `--write` on the records worktree alone, a reviewer's start | The code worktree is read-only, the links `_lym` and `.lym` work, `read` lines hold |
| A `write` folder inside a `read` folder, paths from `${env:…}` | Both work; a script in the tent sees the variables only with an `env` line |
| A writer renames the `.lym` link in the code worktree and makes a folder there | Done: what lym reads at that path is then the agent's |
| A writer makes `.env` in the code worktree, with `exclude: [.env]` | Made: the name matched nothing at the start |

So a `read` line is safe only on a folder that lym never removes or renames, itself or a parent, while a tent lives.

## The files

The rules are the three of closing a way round a tent: a `read` line, a check by lym, or running the content in a tent.
"Outside" means the loom driver, dobby, the landing, the gate or another program in no tent.
The rows of this section were read in the code and were not provoked, but where the trial table says so.
Both a writer and a reviewer can write all of the records worktree today.

### Closed by a `read` line on `_lym` and `.lym`

| File | Who writes it | What lym outside does with it | What an agent gains by changing it | Made after the agent starts |
| --- | --- | --- | --- | --- |
| `.lym/reed.json` | lym | Replays `cmd` or `resumeCmd` into a pane on a resume | Any command, with no tent if the tent stands in the stored line | Rewritten by each strand change |
| `.lym/shuttle/<run>/`: `run.json`, `launch-spec.json`, `settings.json`, `bash-env.sh`, `append-system-prompt.txt`, `prompt.md`, `account.json` | lym | Rebuilds relaunches and resumes, types `promptLine` into a pane, picks the account | The guards, prompt and hooks of a later or another agent | New folder for each run |
| `.lym/verify/verified-tree.yaml` | lym's gate | A matching record skips a gate command | A pass for a tree that was never tested | Yes |
| The gate's `green.json` under `.lym` | lym's gate | Carries passed tiers forward | Tiers that are not run | Yes |
| `.lym/shed/<slug>/steps/loop.pid` | lym's step loop | Teardown and the step loop kill the recorded process group | The kill of a process of the user's | Yes |
| `.lym/loom/merge-record.yaml` | lym | Base of the check that holds a landing with autorun files | The check reads an empty diff | Yes |
| `.lym/loom/handoff-voucher.json` | lym | Suppresses one crash-resume note | A driver that crashed goes unreported | Yes |
| `.lym/loom/untracked-at-start.json` | lym | `lym loom set-aside` moves only files that were not there at the start | A file of the operator's moved away | Yes |
| `.lym/config/<module>.local.yaml` | lym for a run's settings, the operator by hand | A config layer | Keys with no category, such as engines and models of later agents | Before or after |
| `_lym/config/<module>.yaml` | lym, at the operator's `lym config` | A config layer, but for hub-wide modules | Guard keys, `shuttle.run_dir`, review settings | Before or after |
| `_lym/shed/<slug>/status.json`, `seed.json` | lym | The run's next row and recipe | Rows skipped or replayed | Rewritten by each step |
| `_lym/shed/<slug>/go-stop.json`, `go-settle.jsonl` | lym's driver | Halt notices, and which stops were handed back | A hidden or invented halt | Yes |
| `_lym/shed/<slug>/arbiter/`, `tackler/` | lym; each attempt's agent writes its verdict | A verdict can resume a halted run | A resume nobody ruled | Yes |
| `_lym/fabric/origin.json` | lym | Names the parent branch a landing goes into | A landing into another branch | No |
| `_lym/kept/`, `_lym/reviews/<segment>/` records of lym, `_lym/shed/<slug>/pull-request.json` | lym | Landing and review bookkeeping | A forged landed commit, gated head or pull request number | Yes |
| `_lym/discussion/` and the plan under `_lym` | The discussion and planning agents; lym appends decisions and the approval | Gates, red-first, board text, card order | A lifted red-first gate or a changed plan | Appended and rewritten by lym |
| `_lym/project/<slug>/` | A beam's discussion agent and lym | Every member of the beam reads the live record | A decision that binds every member | Yes |
| `_lym/loom/amendment.yaml` | lym, at `lym loom decision add` | The run's routing reads it | A pending amendment dropped, and so not reviewed | Yes |
| `_lym/landing/beam-ready.json`, `beam-landing.json` | lym | The beam's and dobby's steps of a beam's landing | A forged ready mark or landing record for a beam | Yes |
| `_lym/drift/`: `scope.json`, `judged.json`, `expected.yaml`, `judgement.yaml` | lym the first two, the drift agents the others | Decides whether a change of behaviour passes; records that differ from their commit halt the run | A ruling, or an expectation before it is sealed, that lets a change pass | Yes |
| `_lym/raddle/`: `proposal.yaml`, `approval.json`, `state.json` | The raddle agent the proposal, lym the others | Files an approved proposal on the board | A forged approval files a proposal the operator never saw | Yes |
| `_lym/weaver/`: state, `journal.md`, `outcome.yaml`, `reports/` | lym; the agents of a batch write `reports/` | Records batches and the run as done, carries the journal into prompts | Work recorded as done that is not, text in a later prompt | Yes |
| `_lym/parts/` | The planning agents; lym archives old entries inside it | Splits the task into parts and their plans | A changed split or contract | Yes |
| `_lym/usage/` | lym | The run's recorded recipe and profile admit it to a bench pair | A run that may touch another pair on the hub | Yes |

The policy below opens `.lym/logs` and `.lym/scratch` for writing.
`lym cleanup` sweeps the logs, and the teardown copies a pair's trace and verify logs into the hub's archive,
so an agent can put false history there.
`.lym/scratch` is what the `.scratch` link leads to, and no code was found that acts on a file in it.

`shuttle.run_dir` deserves its own mention, since it is a fault without tents too.
A worktree's tracked file may set it to any absolute path,
and the orphan sweep then removes every old folder under it that holds no run record (`internal/shuttleengine/rundir.go`).

### Run in a tent

| What runs | Who writes it | Where lym starts it | What an agent gains | Note |
| --- | --- | --- | --- | --- |
| Tests, builds and build files: `conftest.py`, `package.json` scripts, `build.rs`, MSBuild | The writer | The gate tiers, red-first runs, landing and fixer gates | Code run with the user's rights | A tier that builds the repository's own tool runs the binary it built |
| A plan card's `**Verify:**` line | The planning agent | `lym gate card-verify`, through `sh -c` | Any command | |
| Drift capture and compare commands | The operator declares the command; the writer writes what it runs | `internal/driftengine` | Code run with the user's rights | |
| Formatters and import removers: `node_modules/.bin`, `.venv`, `dotnet format` | A package install, or the writer | `internal/sourceformat`, `internal/unusedimports` | A program of its own run with the user's rights | The program itself lies in the code worktree |
| Rename checks, `go list`, `cargo metadata` with the worktree's config | The writer | `internal/languageconfig`, gate scoping, plan checks | A toolchain setting may start a program | Effect of the worktree's toolchain config not traced |

No `read` line helps here, since the agent must write these files.

### Checked by lym

| File | Who writes it | What lym outside does with it | What an agent gains | The check that is needed |
| --- | --- | --- | --- | --- |
| `.lym/shuttle/<run>/events.jsonl` and the other files the run's hooks write | The run's hooks | Decides turn end, asks and usage limits; names a session and a transcript path | A false turn end or limit, another transcript read | The session id and the transcript path must be the run's own; the rest is the agent's word |
| `_lym/reviews/…` review, verdict, ledger and fixer report | The reviewer, judge and fixer | Decides approval and the next round | An approval of its own work | Written by the role of that file alone: a writer must not reach a reviewer's |
| `_lym/landing/summary.md`, fixer report's `## Fixes` | The writer or the describing agent; the fixer | Title and body of the pull request, landing message | Text published in the user's name | The secret and term checks that exist; the text itself is the agent's |
| `_lym/loom/friction/*.md` | Each agent of the run | Copied to the hub and read by an agent that files issues | Instructions to an agent that files issues | None possible; that agent belongs in a tent |
| `.env` in the code worktree | The operator, or an agent | Expands `${env:…}` for modules that are not hub-wide, so it names `reed.shell`, `reed.tmux` and `claude.binary` | A program of its choice run by lym | lym must not read it for a worktree |
| The links `_lym`, `.lym`, `.scratch` in the code worktree | lym | lym reaches its state through them | All of the state lym reads there | lym must refuse a pair whose links are not its own |

The `.env` row is a fault without tents too.
lym refuses a program's name in a worktree's tracked config, and `.env` gets round that,
where no higher layer sets the key and the variable is unset outside.

### Files in the code worktree that reach later sessions

`CLAUDE.md`, `AGENTS.md`, `PATTERN.md` and `pattern/` are the repository's own, written by its authors and by writers.
lym renders `CLAUDE.local.md`, `AGENTS.override.md`, `PATTERN.local.md`, `pattern.local/`, `.claude/settings.local.json`
and `.claude/skills/board-policy/SKILL.md` at each worktree's anchor, and keeps them out of git.
An agent that changes one of these files steers later agents, and a settings file can also hold hooks that run.
lym runs none of the files itself,
and it expands `@` imports outside only for the user's global file and the files above the repository root,
which an agent cannot write.
No review ever sees a change to a rendered file.
For the repository's own files the rule is a `read` line, for a role whose task does not change them; else review is all there is.
For the rendered files the rule is a check by lym: rendering them again before each start undoes a change to a text file,
but whether lym does so today was not traced.
It does not undo a key added to the settings file, since a render keeps keys it never set (`internal/heddleengine/doc.go`).
A `read` line on a rendered file holds only until lym renders it by rename.
tenter itself locks `.claude`, `.codex`, `.vscode`, `.idea`, `.envrc`, `.mcp.json`, `.husky` and `.githooks`,
when they exist at the start, and the `.git` pointer files.
So an agent in a tent cannot change the settings file or the skill where `.claude` exists at the start,
as it does once lym has rendered them.

## Files made after an agent starts

`read` lines on the two folders `_lym` and `.lym` cover every file and folder lym makes in them later,
since lym makes both with the pair.
Do not name a run's folder, a review round or a state file: the first two are missing at the start of other tents,
and the last is lost at lym's next write.
What no folder line covers is a new path in the writable code worktree: `.env` and a protected name that is missing.

## Where an agent and lym write in one folder

| Folder | What the agent writes there | What lym writes there | Smallest change |
| --- | --- | --- | --- |
| `.lym/shuttle/<run>/` | Hooks: events, activity stamp, batching record, edit records | The launch files and `run.json`; removes the folder after the run (`sweepOrphans`) | Another folder: `<run>/agent/`, with a `write` line |
| `_lym/shed/<slug>/` | Stop markers, arbiter and tackler verdicts | `status.json`, `seed.json` and more | Another folder for what the agent writes |
| `_lym/reviews/<segment>/` | Review, verdict, fixer report | Snapshots, facts, generation and settle records; archives the folder by renaming it and making it again (`archiveRunDir`) | Another folder for each role and round |
| `_lym/landing/` | `summary.md`, `dossier.md` | Archives earlier summaries by rename inside it; writes `beam-ready.json` and `beam-landing.json` | Move the two records out, then `write` on the folder |
| `_lym/loom/friction/` | Friction notes | No notes; removes the folder and makes it again at a run's first seed (`ensureFrictionDirAfterSeed`) | `write` on the folder |
| `_lym/plan`, `_lym/discussion/`, `_lym/project/<slug>/` | The plan or the record | The plan's `approved:` flag, appended decisions | Move the approval out, then `write` on the folder for that role alone |
| `_lym/drift/` | `expected.yaml`, `judgement.yaml` | `scope.json`, `judged.json`, logs | The agent's two files in a folder of their own |
| `_lym/raddle/` | `proposal.yaml` | `approval.json`, `state.json`, staged and returned files | The proposal in a folder of its own |
| `_lym/weaver/reports/` | Batch and fixer reports | The verify gate's report; renames the folder when it archives a run (`internal/weaverengine/archive.go`) | Move lym's report out, then `write` on the folder |
| `_lym/parts/` | The parts file, the part plans, the join record | Archives old entries by rename inside it | `write` on the folder for the planning roles |

A `write` line on a folder that lym renames or removes, or on one below it, holds only while lym leaves it in place,
so no tent that has such a line may live across that step.
A `write` line on one file fits none of these: lym's rename makes the file read-only,
and a tool that writes through a temporary file beside its target cannot write it.
How Claude's `Write` and `Edit` tools fare on such a line was not tried.

The plan's `approved:` flag lies in the plan's own overview file, which the plan check reads
(`internal/planparser`, `SetApproved` and `checkApproved`).
A `write` line on the plan folder therefore lets the planning agent set it,
until the approval is a record of lym's outside the folder.

## What no rule closes

- What the agent is there to write: code and tests that land, the change description and its own verdict or findings.
  Only review and a separate role stand against it.
- What landed code does later with no tent: a deploy script, an action, or a `.claude` hook or `.mcp.json` server
  in a later session of the operator's.
  lym's hold on a landing covers `.vscode/tasks.json`, `.vscode/settings.json`, `.envrc` and `.idea/`, not those two
  (`internal/autorunfiles`).
- The transcripts of the folder a tent starts in are writable with the `claude` pack,
  and lym reads usage, limit notices and session titles from them.
- A pack that opens a shared build cache for writing lets an agent change what a later build links.
- The hooks of a run write what lym reads about that run, so an agent can fake its own turn end or usage limit.

## A proposed policy for one writer and one reviewer

```yaml
path:  ..                                    # the hub
read:
  - .
  - "${env:LYM_TENT_RECORDS}/_lym"
  - "${env:LYM_TENT_RECORDS}/.lym"
write:
  - "${env:LYM_TENT_CODE}"
  - "${env:LYM_TENT_RECORDS}"
  - "${env:LYM_TENT_RECORDS}/.lym/scratch"
  - "${env:LYM_TENT_RECORDS}/.lym/logs"
  - "${env:LYM_TENT_RUN}/agent"              # the run's hook files, once lym writes them there
  - "${env:LYM_TENT_RECORDS}/_lym/loom/friction"
  - "${env:LYM_TENT_OUT}"                    # landing or review folder, once lym's records are out of it
  - "${env:LYM_TENT_MARKERS}"                # the writer's stop markers, once lym reads them from a folder of their own
exclude: [.env, ./_bolt/.lym/farm]           # the farm folder holds a token; nothing to do with writing
sockets: ["${env:LYM_TENT_CREEL}"]
commands: [lym]
env:     [LYM_STRAND_NAME, LYM_BIN, LYM_PARENT, LYM_TRACE_ID, LYM_TENT_RECORDS, LYM_TENT_RUN, LYM_TENT_OUT, LYM_TENT_MARKERS]
packs:   [claude, git, go]
```

- lym sets the `LYM_TENT_…` variables on each `tenter run`; an unset one stops the start.
  A role with no folder for a variable gets the pair's `.lym/scratch` as its value, which opens nothing more.
  A default in the line cannot do this, since a default cannot hold another variable.
  Whether tenter takes two equal `write` lines was not tried.
- A writer starts with `tenter run`, and a reviewer with `tenter run --write "$LYM_TENT_RECORDS"`.
  `_bolt` and the other pairs are read-only for both.
- `LYM_TENT_RECORDS` is the records worktree. A hub that keeps lym's folders in a subfolder of it needs a second variable.
- Tried: the two `read` lines, the `write` lines for the code, the records, scratch, logs, the run's hook files and
  `LYM_TENT_OUT`, `exclude`, `env` for the paths, and the reviewer's `--write`.
  Not tried: the `write` lines for friction and `LYM_TENT_MARKERS`, `sockets`, `commands`, the packs `claude` and `go`,
  and the farm line.
  Also not tried: whether the lym commands and hooks that stay in a tent work with `_lym` and `.lym` closed but for these folders,
  since some of them take lock files under `.lym/locks`.

## What lym must change

The sizes are guesses in changed lines, tests included.

| Change | Lines |
| --- | --- |
| Set the variables and make the folders before each start | 200 |
| Hook files of a run in `<run>/agent/` | 250 |
| Stop markers, verdicts and each review role's files in folders of their own | 500 |
| Drift, raddle and Weaver: the agent's files and lym's in folders of their own | 300 |
| The beam's ready and landing records out of the landing folder | 100 |
| The plan's approval in a record outside the plan folder | 100 |
| No `.env` of a worktree in config expansion | 100 |
| Refuse a pair whose links are not its own before acting on what they lead to | 150 |
| Check the session id and transcript path a run's events name | 100 |
| Refuse an absolute `shuttle.run_dir` from a worktree's tracked file | 50 |
| Render the instruction files before each start | 50 |
| Run gate tiers, `card-verify`, drift commands, formatters and rename checks in a tent | not counted |
| Run the agent that reads the friction notes in a tent | not counted |
| A door outside the tent for the lym commands that write lym's state | not counted |

About 1,900 in all for the counted rows.
Commands that write lym's state from inside a tent, such as `lym reed` and `lym loom` verbs, must run outside it.

## Not covered

- The daemons of creel and the run relay were traced only as far as their pair files;
  prime and beam state only for the beam's ready, landing and project records.
- `_lym/harden/`, and files in `_lym/shed/<slug>/` not named above, were not traced.
- Folders under `.lym` not named above, such as `drift`, `weaver`, `heddle`, `burler`, `gate` and `shed/<slug>/`
  with its `wake.json` and `sampler.json`, were not traced; the `read` line closes them.
- Some agents write under `.lym`, such as the reviewer of the change description in `.lym/landing/describe-review/`
  and the assisting reviewer; the proposed policy has no `write` line for them.
- Symbolic links that lead out of a tent are tenter's, and were not tried.
  The `.lym` link of the trial table is the other case: an agent replaces a link of lym's with a folder.
- Codex was left out, since tenter has no pack for it.
