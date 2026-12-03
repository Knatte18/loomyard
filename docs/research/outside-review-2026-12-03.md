# An outside review of LoomYard, 2026-12-03

```yaml
date: 2026-12-03
commit: d373068cb
by: Claude Sonnet 5.5
status: acted-on
outcome: >-
  halts were measured again (`56fa1f886`, `stop-classes-remeasure`)
  and each study got an outcome line (`research-index-outcomes`);
  a review catch count landed (`review-catch-count`);
  a file size cap (`production-file-size-cap`)
  and a controlled one-shot comparison (`one-shot-comparison`) are released.
  The operator declined CI and renaming the weaving terms, and does not count tmux as design debt.
  The network traffic (point 6) and review feeding itself (point 2) rest on older reports;
  the operator counts both as fixed before this review was written.
```

Written by Claude (Sonnet 5.5) on Septim against `main` at `d373068cb`, in Norwegian; this is a translation kept as the review stood.

## Conclusion

LoomYard is thorough engineering, and the split between program and agent is in the right place.
What is missing is proof that the machinery gives a better result per unit of cost than a much simpler setup.
The largest risk is that the system grows faster than anyone can keep track of.

## Basis and limits

The review rests on the README, parts of `docs/overview.md`, `PATTERN.md`, the darn recipe,
extracts of `docs/research/` and code, and simple line counts.
The reviewer did not build `lym`, run tests or review the code systematically.
The comparison with other orchestrators rests on prior knowledge, not on a new survey.

## What sets LoomYard apart

- **The program drives the workflow.**
  `lym` owns the steps, the state, git and the gates, so an agent cannot skip a step by forgetting an instruction.
- **Plans are checked against the code.**
  A plan naming a symbol that does not exist is refused before implementation.
- **Review is a governed loop** with a fresh reviewer, a fresh fixer, a judge and a round budget.
- **The system measures itself**, and publishes negative results too.
- **Operation is taken seriously:** resume after a crash, a landing queue, several machines, a test farm and a regression check.
- **The runs are open** in `loomyard-weft`.

## Weaknesses and proposals

### 1. The benefit is not proven

The study samples are small and mostly from LoomYard itself, and in the review studies an agent grades the findings.
In the plan-writer bench the twill plan phase cost 12.41 USD against 2.87 USD for a solo Opus plan,
but a solo plan with the same review rounds was not run.

Proposal: run 20 to 30 real tasks in another repository, paired against a plain Claude Code session with one review.
Measure cost, wall time, human interventions and defects found after landing, graded blind by a human.

### 2. Review feeds itself

According to `docs/research/burler/review-setup-audit-2026-10-28/report.md`,
92 of 94 traceable findings in later Discussion rounds concerned text the previous fixer had changed.

Proposal: decide the recommendation to review later rounds as a delta only; the README lists it as undecided.

### 3. Size and complexity

The repository holds 245 packages under `internal/`, about 340,000 lines of production code,
111,000 comment lines and 560,000 lines of test code, blank lines not counted.
Single files such as `internal/fabricengine/destroy.go` and `internal/shedadapters/bouncer.go` pass 2000 lines.
Every new feature must reckon with all of it, and so must the agents that read it.

Proposal: set a goal to shrink.
Use `docs/research/cleanup/unused-features-2026-11-18/report.md` and similar measurements to remove features,
and consider a cap on file size.

### 4. A high threshold for new users

loom, shed, burler, bouncer, perch, reed, creel, batten, bolt, raddle, heddle and dobby must be learned
before error messages and documentation make full sense.

Proposal: use descriptive words in everything the user sees, and keep the weaving names as internal package names.

### 5. Stops in operation

`docs/research/autonomy/stop-classes-2026-11-27.md` counts 131 unwanted halts on one hub from 13 to 27 November.
62 of them are review escalations, and most stops were settled within minutes by `lym` or the orch.
The long waits were agents waiting for an answer, dead drivers, and agents behind a dialog or a hung command.
Several classes may have been fixed after the measurement.

Proposal: repeat the measurement on the current build, and report halts per landed run as a standing figure.

### 6. Network traffic set off a firewall

This is an incident the user reported, not something the reviewer measured.
LoomYard running in 4 repositories at once, with 10 to 15 agents, sent so much traffic to GitHub
that a workplace firewall flagged it as a brute-force attack.
The reviewer does not know which build ran or which calls made up the volume.

`internal/runpusher` already batches pushes: one interval per branch (`fabric.push_interval_s`, 60 s by default),
doubling on failure up to `fabric.push_ceiling_s`.
The interval applies per target, so the total traffic still grows with the number of runs and hubs.
A search of a sample of the git and GitHub packages found no machine-wide rate limit; the search was not exhaustive.

Proposals, in order:

1. Count git connections and GitHub API calls per machine and hour, by source (push, fetch, polling, `gh`).
2. Add one machine-wide cap across hubs for fetch, push and API calls.
3. Document SSH connection reuse (`ControlMaster`) for Linux and WSL.
4. Let a workplace choose a cautious profile with longer intervals and fewer concurrent runs.

### 7. A fragile base and overlap

LoomYard drives interactive Claude Code and Codex sessions through tmux and hooks.
Changes in those tools can break it,
and Claude Code's own subagents and workflows cover a growing part of the same ground.

Proposal: keep a list of the parts that exist only because the base lacks something, and remove them when the base gains it.

### 8. One developer and little outside control

GitHub showed 0 stars and 0 forks, and the repository has no `.github/` folder with CI.
The tests therefore depend on the hub's own gates being run.
The history of `main` and `prod` has also been rewritten, so older clones cannot fast-forward.

Proposal: add a minimal CI that builds and runs the fastest test tier on every push to `main`,
and note in the README when history is rewritten.

## Priority

1. Measure the network traffic and set a machine-wide cap (point 6), since it can stop use at a workplace.
2. Run the paired comparison (point 1), since it decides what is worth keeping.
3. Shrink the system from that answer (points 3 and 7).
