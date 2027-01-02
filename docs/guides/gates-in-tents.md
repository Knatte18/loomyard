# Running gates and agents in tents

`tent.gates` puts what lym runs of an agent's code in tents, and `tent.agents` [the agents of a run](#run-the-agents-of-a-run-in-tents) and [the orch and its helpers](#run-the-orch-and-its-helpers-in-tents).

With `tent.gates` on, the tests, builds and verify lines that lym runs on this machine start in tents of `tenter`.
They then see only what the hub's policy opens.
They can write only a task's two worktrees, the build caches,
and the task's folder under `_bolt/.lym/tent/gates`, where they and `lym` hand each other files.
The operator turns it on, from a shell outside any lym session.

## Turn it on

1. Install `tenter`. It needs Linux.
2. Run `tenter init` in the hub's folder, and give `_tenter/policy.yaml` this content:

   ```yaml
   path: ..
   write: [.]
   exclude: [.env, ~/.claude]
   packs: [git, go]
   ```

   - Name the pack of each toolchain the project builds with.
     A program that a tier misses in its tent means that the policy lacks a pack.
     Write one for a program that `tenter` ships none for:
     `_tenter/packs/tmux.yaml` with the line `commands: [tmux]`, and `tmux` under `packs`.
   - Keep the folder of Claude's login under `exclude`: `~/.claude`, and each folder a `CLAUDE_CONFIG_DIR` of yours names.
     A gate's tent leaves the `claude` pack out, and with it what that pack alone kept shut.
     It leaves a `codex` pack of yours out too, so keep the Codex home under `exclude` as well.
   - Put commands that run outside a tent in a pack of their own, never in the policy itself or `packs/default.yaml`.
     A gate's tent leaves such a pack out.
3. Run `tenter up` in the hub's folder, and check the camp with `lym tent status`.
   Run that check again after each change of the policy: `problems` names a fault in it.
4. In the hub's prime worktree, name the tiers that cannot run in a tent, and then turn the switch on:

   ```sh
   lym config tent --set outside_tiers='[tier6, tier7]'
   lym config tent --set gates=true
   ```

   A tier that needs the user bus, or that starts tents itself, cannot run in one.
   What an agent wrote runs unconfined in the tiers you name, so name no other.
5. Run each tier once in a tent and once outside, and compare which tests ran.
   A test that is skipped in a tent leaves the exit code at 0.

## Let the tents have lym commands run outside

An agent in a tent writes the same `lym` commands as anywhere.
Most run in the tent.
Those that write the board or `lym`'s own records of a run, run a gate, read tmux or land code cannot,
and `lym` then has them run outside.
Add this to let it:

1. Write `_tenter/packs/lym-door.yaml`, and put `lym-door` under `packs` in the policy:

   ```yaml
   outside:
     lym-outside: {doorman: lym tent doorman}
   ```

   Keep the name `lym-outside`: that is the one `lym` asks for.
   The installed `lym` must lie where no tent can write, or `tenter` refuses the line.
2. Run `tenter up` in the hub's folder and answer yes.
   A yes lasts until `tenter down`.

`lym tent doorman` judges each call: which command it is, which agent asks and whether what it names is that agent's own.
The commands stand in `internal/tentdoor/table.go`, with the roles that may use each.
Any other command is refused with its way forward.

- A gate goes out only while `tent.gates` is on, so what it runs starts in a tent of its own.
- A tier under `tent.outside_tiers` is refused.
  It runs when the work lands, or when an orch or you run it.
- A gate goes out for the agent's own worktree alone.
  One for another worktree is refused, a repository inside the agent's own included.
- An orch in a tent is the exception to the last two:
  it may run every tier, in every worktree of its hub.
- A gate that runs on after its call has ended is not stopped by `tenter up` or by the end of the agent's tent.
  The same command joins it again.
- After an update of `tenter`, `lym` runs `tenter up` itself, once no command runs outside for a tent.

## Run the agents of a run in tents

**No Claude session has run in a tent yet.**
The policy below is a proposal and has not been tried.
Try it with one reviewer in a hub you can do without before you turn it on where you work.

With kinds of agent named in `tent.agents`, a run starts its agents of those kinds in tents, or does not start them.
A reviewer can write only the folders of its own output in the records worktree.
An agent that writes code can also write the code worktree.
Both can write `.scratch` and lym's logs, and neither can write lym's own files under `_lym` and `.lym`.
`agentAccesses` in `internal/hubgeom/agenttent.go` holds what each kind may write.

1. Give `_tenter/policy.yaml` this content:

   ```yaml
   path: ..
   write: [.]
   exclude: [.env, ./_bolt/.lym/farm, ~/.claude]
   packs: [claude, git, go, lym-door]
   ```

   - lym narrows `write` for each agent, so the policy names no folder of a task.
   - Add each folder a `CLAUDE_CONFIG_DIR` of yours names to `exclude`.
     It keeps a gate's tent out of the login, and the `claude` pack is to open it again for an agent.
2. Give `_tenter/packs/lym-door.yaml` this content:

   ```yaml
   commands: [lym]
   read: [~/.config/lym/machine.json]
   sockets: [<the hub's creel socket folder>]
   outside:
     lym-outside: {doorman: lym tent doorman}
   ```

   The socket folder is the one under `/tmp/lym-<your user id>/creel` whose name starts with the hub's short name.
   They stand in this pack since a gate's tent leaves it out.
3. Run `tenter up` in the hub's folder, and answer yes to the login and to the command outside.
4. Turn `tent.gates` on, as [Turn it on](#turn-it-on) says, before you name `burler` or `burler-fixer`:
   a gate call leaves a tent only then, and a code review that cannot run the tests stops and asks.
   In the hub's prime worktree, name the kinds. Begin with reviewers, which write only records:

   ```sh
   lym config tent --set agents='[burler, bouncer-seed, bouncer-judge, fix-review]'
   ```

   `burler-fixer` is the agent that fixes what a reviewer of the role `burler` found, and it writes code.

To turn it off, run `lym config tent --set agents='[]'`.

- An agent that cannot start in a tent stops the run, and the stop says why.
- A run with a Codex seat stops at that seat's start while the list names any kind, since `tenter` has no pack for Codex.
- A conversation that began in a tent is resumed only in one.
  After you take its kind off the list, its run needs a new session.
  The orch then starts a new session by itself, from its last handoff.
- End a session that began outside a tent before you name its kind:
  a resume by `lym reed` replays the line the session was started with.
- While the list names a kind, `shuttle.run_dir` must be empty or lie under `.lym`.
- Before each start in a run, lym refuses a pair whose links `_lym`, `.lym` and `.scratch` are not its own,
  and renders the instruction files anew.
  It checks the links again when a run in a tent ends and before its gates, before each verify reads its record,
  before `lym reed` replays a stored line,
  and at the start of `lym gate test`, `card-verify` and `red-first`.

### Run the orch and its helpers in tents

The same list takes the agents outside the runs, each by its own name:
`orch`, `agent` (your own agent), `triage`, `intake`, `board-tidy` and `friction`.
It takes the policy and the packs above, and each kind starts in a tent at its next start.

- `agent` can write the code worktree it works in.
  The orch can write the folder of its handoffs and `_lym/landing` of its own worktree,
  where a beam's change description lies, and the others only their own output.
- The orch's commands over the board, beams and runs go out through the door, for any run of its hub.
  What they start runs outside its tent: a run's agents are confined only when the list names their kinds too.
- Some commands are yours while the orch is in a tent:
  `lym config`, `lym fabric git-push`, `lym ide` and `lym adopt --take-hold`.
  The orch is told to ask you.
- Two steps of the orch are untried from a tent:
  reading a pane with `tmux capture-pane`, and the `git fetch` of a beam's archive tags.
- While you are away, the replies of an orch in a tent do not reach Slack.
  Creel takes no command run outside a tent for the orch itself.
  Mail the orch sends by hand, and what you send it from Slack, work as before.

`lym tent status` lists under `outside` each agent that runs outside a tent on this machine, and why.
It lists an agent with no readable run record too, though it cannot tell whether that one is in a tent,
and it does not list a Codex session of `lym shuttle open`.

### What a tent does not stop

- **Links that lead out.**
  An agent can leave a symbolic link in a folder it can write.
  The link gives the agent nothing its policy does not open,
  but a program outside that follows it reads or writes the file it leads to, with your rights.
  Neither `tenter` nor lym looks for such links.
- **The time between two checks of the pair's links.**
  An agent that writes code can replace `_lym` or `.lym` while it runs,
  and until the next check lym outside reads and writes where the new one leads.
- **New files with a meaning of their own.**
  An agent that writes code can make a `.env`, `.mcp.json` or `.claude` in the code worktree where there was none.
- **Its own word.**
  An agent can fake the events of its own run, such as the end of a turn or a usage limit,
  and name another transcript of the same Claude account as its own.
- **What it is there to write.**
  Its code, findings and texts are judged by the reviews and gates alone.

## What to expect

- `lym gate test` ends with a refusal when no tent starts. No test passed or failed then.
- The record of each tier's run says in `tent` whether it ran in a tent.
- A tent has its own `/tmp`, home folder, processes and network.
  The variables of the `env` module reach it, but not `HOME`, `USER`, `PATH` or `TMPDIR`.
- A verify line or a drift command made only of `lym gate test`, `red-first` and `card-verify` calls,
  joined by `&&`, runs outside, and each call makes its own tents.
  A call with `-C` or `--dir`, a comment or anything the shell expands takes the line off that list.
  Any other line runs in one tent, where it finds no `lym`.
- The plan check's Go type load runs its `go list` in a tent too.
  When no tent starts, the check judges references by its weaker import-path scan and says so in its findings.
- A hardener run builds its `.dev-bin` `lym` with `go run ./tools/deploy -dev` outside every tent,
  over code that has not landed.
- Runs on another machine are confined there: [the gate farm](gate-farm.md).
