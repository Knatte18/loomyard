# A darn run on a TypeScript sandbox hub

```yaml
date: 2026-12-11
commit: 54b780b015
by: typescript-hub-trial, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  the `node_modules` finding was acted on: a TypeScript hub's agent sessions export `npm_config_yes=false`
  and use an npm cache of their own, so npx neither fetches unasked a package the project does not hold
  nor runs one cached outside that cache; the `fresh-hub-reconcile-notice` finding was acted on,
  since a new hub's clone now marks every config reinterpretation without applying it;
  the `hub-language-setup-by-hand` finding was acted on, since `lym config preset typescript` writes the guide's
  scoper, build step, tier, inert paths, refused raw runs and lens set into the hub's config;
  the `trial-writer-cannot-wire-hub` finding was acted on, since filing a task whose body asks its run
  to clone a hub, write hub-wide config or file tasks on another hub now warns that those steps are taken before the run;
  the `ts-farm-node-toolchain` finding was acted on (`ts-farm-node-toolchain`), since the hub was paired
  and its vitest tier passed on the farm with fnm's Node, with no change to lym;
  the `ts-language-skills-missing` finding was acted on, since the scribe plugin now ships TypeScript comment,
  testing and build skills and `lym config preset typescript` names them in `language.skills`;
  the other findings wait on their own notes.
```

One darn task with profile `light` ran on a new hub over a small TypeScript project and landed with no halt.
The gate narrowed the writer's test run to the new vitest file, and the landing gate ran the whole suite.
The gaps found are in hub setup, `node_modules` in a fresh worktree, Go-only output, the farm and agent skills.

## What ran

The session writing this report seeded the code repository `lym-typescript` with a word-counting library:
two modules and their vitest tests under `src/`, `package.json`, `package-lock.json`, `tsconfig.json`
and a `.gitignore` holding `node_modules/`, `dist/`, `coverage/` and `.vitest/`.
It ran `npm install`, `npx tsc --noEmit` and `npx vitest run` there, which passed before the push (3 tests).
The machine is Neve with its system Node 22.

The hub, shortname `ts`, was cloned from that repository and a records repository.
A task session may not run `lym fabric clone`, so the hub's orch ran the clone, the config and the task start.
The config followed [typescript-hub.md](../languages/typescript-hub.md):
`beam.pull_request` off, `gate.scoper` typescript, the guide's `gate.build`, one vitest `tier0` with `all_targets: src`,
`inert_paths`, `refuse_raw`, `farm.enabled` with `farm.toolchains: [typescript]`, and `lenses.lens_set` typescript.
During the run the orch also set `beam.window_placement` to `same`,
which picks the desktop for the task's terminal window and was a display choice the run did not need.
The session writing this report watched the `ts` run read-only, and wrote the report and the notes.

The task added `topWords` in a new `src/top.ts` with its test.
The writer and the code reviewer ran on Opus, the fixer and the judge on Sonnet, the hub's defaults.
About six minutes passed from the task's filing to the landing commit on `main`.
The one review round found that ties sorted accented words by code unit, and the fixer corrected it.

## What was seen

| Area | Result |
|---|---|
| Gate tier | Every call ran `npx vitest run` with the JUnit reporter and counted its tests from the file. |
| Build step | The first call's `npm ci` and `tsc --noEmit` took a few seconds; later calls skipped the install. |
| Test reach | The writer's gate and the fixer's re-run selected `src/top.test.ts` alone; the fixer also made two gate calls naming that file itself. |
| Landing gate | Ran `src` whole: 9 of 9 passed. |
| Red-first | Not exercised: the task was an enhancement, and red-first judges a `bug` run. |
| Drift | Not exercised: `drift.enabled` is false in the template, so no regression scope was recorded. |
| `node_modules` | Absent in the fresh task worktree until the first gate call; see below. Teardown removed the worktree with it. |
| Farm | Every tier run was placed on this machine, cause `gate.farm.listen is empty`. |
| Finalize | Landed one commit on `main` with no pull request, then tore the pair down. |
| Git excludes | `.git/info/exclude` held only the hub's own entries. |

The test reach case is narrow: the change added a source file and its test,
so no test was reached through an import of a changed module that other tests share.
The first of the fixer's two named calls failed 1 of 6 on the accented-word test,
and the next passed 6 of 6 once the tie-break was fixed.
That red-then-green order came from the fix round's instruction to see a changed test fail,
not from lym's red-first check, which judges only a `bug` run.

Comment lint read no file and the language row has no formatter, as on every row but Go's.
No rename tool ships for TypeScript, as the setup guide says, and a darn run has no plan that would need one.

## Findings and their notes

Each finding was filed as a board note under the slug given.

- `ts-worktree-no-node-modules`:
  before the first gate call, the writer ran `npx tsc --noEmit` in its worktree.
  With no local `node_modules`, npx downloaded the unrelated registry package `tsc@2.0.4` and ran it.
  The writer got no type check from it and committed; the gate's build step type checked the commit afterwards.
- `ts-tier-go-notices`:
  vitest tier runs printed the `-trimpath` notice, which speaks of `runtime.Caller` and `go.mod`,
  and `started 0 test binaries in tier0`.
  The note was merged into the task `tenting-read-fails-closed`, whose `Go notices on a non-Go hub` section carries it.
- `ts-farm-node-toolchain`:
  the new hub is not paired with a farm,
  and by `internal/farmlisten/node.go` the system `/usr/bin/node` is no toolchain a farm can be sent.
  The second point was read from the code, not run.
- `ts-language-skills-missing`:
  the agents loaded only the language-neutral skills, since no TypeScript comment, testing or build skill exists.
- `hub-language-setup-by-hand`:
  the clone leaves the scoper `none`, and every TypeScript setting is typed in by hand from the guide.
- `fresh-hub-reconcile-notice`:
  the clone warned that the build changed what two values in the brand-new hub's config mean.
- `new-board-no-feature-type`:
  the new board has the types `bug` and `enhancement` only, so the first task filing, labelled `feature`, was refused.
- `trial-writer-cannot-wire-hub`:
  the task asked its writer to clone, configure and start the hub, and a task session is refused those steps.
