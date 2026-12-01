# Claude accounts on one machine

lym can spread Claude usage over the accounts registered for a hub on one machine.
Each worktree runs its Claude sessions under one account, which `beam.account` decides.
Which account runs a worktree is machine-local: it is never committed, and no other machine reads it.

## The account setting

`beam.account` takes `default`, `auto` or a registered account number.
The prime's and each beam's `beam.yaml` set it, and the hub's default `beam.yaml` never does.
A task takes the value of the beams above it and the prime; its own `beam.yaml` never sets it.

Each worktree holds a row in the hub's machine-local account file: the value and the account it runs under.
For `auto` that account is the registered account with the most quota left, picked when the row is written.
A task worktree resolves its row when it is made, or at its first launch when it has none, and keeps it.
The prime and a beam follow their value at each launch:
a changed number rewrites the row, and `auto` keeps its account while the hub still registers it.

Every launch checks the row's account.
A fixed number the hub no longer registers refuses the launch, naming the ways forward;
an `auto` row on such a number takes a new pick.
A number whose directory holds no login refuses the launch, naming the directory.
No launch falls back to `default` or to another number.

At a usage limit only an `auto` worktree switches, to the best other registered account.
A fixed worktree waits for the limit's reset.

## Numbered accounts

An account is a number.
Account `<n>` is the login in `~/.claude-account<n>`, derived from the number and never configured.
`default` is the machine's own login in `~/.claude`, run with no `CLAUDE_CONFIG_DIR`.

## The registration key

`claude.registered_accounts` maps each account number registered for the hub to its `windows`.
It lives only in the machine layer, which is per hub, so set it with `lym config claude --layer machine`, never in a tracked file.
`windows` gives, per `five_hour` and `seven_day`, the used percentage from 1 to 100 at or above which the pick passes the account over.

A hub that may use only account 1 registers only 1; another hub on the same machine may register 1 and 2.

```yaml
registered_accounts:
  1: {}
  2:
    windows:
      five_hour: 90
      seven_day: 95
```

`lym config claude --layer machine --set registered_accounts.2.windows.five_hour=90` registers 2 with one threshold,
and `--set 'registered_accounts.1={}'` registers 1 with none.

The retired keys `claude.accounts` and `claude.account_pins` read as absent.
A machine file that still holds them loads, and lym warns once per process, naming the `--unset` that removes them,
such as `lym config claude --layer machine --unset accounts --unset account_pins`.

## The pick

The candidates are the registered numbers whose directory holds a login: a `.credentials.json`, or on macOS the directory itself.
An account blocked by a recorded usage limit, or with a window at or above its threshold before that window's reset, is passed over.
Each remaining account's use is its highest used percentage over its unexpired windows, every window its plan reports weighed;
an account with no reading counts as unused.
The pick takes the lowest use, a tie going to the lower number.
When every candidate is passed over, the pick for an `auto` row takes the one whose block ends first.
A switch at a usage limit takes no fallback and excludes the account that hit the limit.

## Wiring a second account

The operator owns this work; lym only reads the result.

1. Log the account in under its own directory:
   run `CLAUDE_CONFIG_DIR=~/.claude-account<n> claude`, then `/login`.
2. Link `~/.claude-account<n>/plugins` to `~/.claude/plugins`.
   lym's deploy syncs plugins into `~/.claude`, so the link lets it serve every account.
3. Link `~/.claude-account<n>/settings.json` to `~/.claude/settings.json`, so the accounts carry the same `enabledPlugins`.
4. Copy the MCP servers of `~/.claude.json` into `~/.claude-account<n>/.claude.json`, so the accounts load the same tools.
   A transcript copied from one account into another resumes only where the tools it used are present.
5. Link the user-level instruction file as wanted.
6. Register the number with `lym config claude --layer machine` as above.

Logging in, preparing the directories, and whether the use is within the accounts' and the organisation's terms
are the operator's to settle.

## Checking and changing the account

- `lym claude account show` prints the current worktree's row and the `beam.account` it follows with the file that set it,
  and for each registered account its directory, headroom, quota use, the time a usage limit blocks it until, and each usage window.
- `lym claude account set <default|auto|number>` rewrites a task worktree's row for its next Claude launch,
  which carries the session's transcript into the new account's directory.
  A running session keeps its account.
  It refuses the prime and a beam, whose account follows their `beam.yaml`,
  and a session of the task's own run: run it as the operator, for example with `env -C <worktree>`.
- Every session lym launches runs lym's status line, which records the account's usage windows as the session works.
  It shows `<account>: [5h: <n>%] [7d: <n>%]`, such as `account2: [5h: 1%] [7d: 0%]`, or `default: ...` for the default login.
- No `CLAUDE_CONFIG_DIR` of the operator's own or of the `env` module reaches a Claude session lym starts:
  `default` unsets it and a number sets it.
