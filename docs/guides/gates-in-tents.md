# Running gates in tents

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
Those that write the board, run a gate or land code cannot, and `lym` then has them run outside.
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
- A gate that runs on after its call has ended is not stopped by `tenter up` or by the end of the agent's tent.
  The same command joins it again.
- After an update of `tenter`, `lym` runs `tenter up` itself, once no command runs outside for a tent.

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
