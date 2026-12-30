# Claude accounts on one machine

lym can spread Claude usage over the accounts registered on one machine.
A worktree's account setting, `beam.account` or a task's own override,
decides which account its Claude sessions run under.
The setting is committed; the account a worktree holds is machine-local, and no other machine reads it.

## Accounts, letters and the setting

An account on a machine is a number.
Account `<n>` is the login in `~/.claude-account<n>`.
Every session lym launches runs on a registered numbered account;
none runs on the machine's own login in `~/.claude`.

Every machine of a hub shares the hub's board, while account numbers differ per machine.
So a hub names its accounts by letter, and each machine maps a letter to its own number.

- `claude.account_letters` lists the hub's letters, single upper-case letters such as `[A, B]`.
  Set it once, in the hub's default layer,
  with `lym config claude --layer default --set 'account_letters=[A, B]'` from the prime.
  A hub worktree's own `claude.yaml` that sets it is refused.
  It is empty by default:
  then no letter is refused as unlisted,
  and the hub's letters are every letter whose number this machine registers.
- `claude.account_numbers`, a machine key, maps a letter to this machine's account number, such as `{B: 3}`.
  A letter it leaves out maps to its position in the alphabet, `A` to 1.

`beam.account` and a board entry's `account` take `auto` or a letter.
`auto` picks among the logged-in registered accounts the hub's letters map to.

A letter that a set list lacks is refused, naming the list and the command that adds it.
A letter whose number the machine has not registered is refused,
naming `lym claude account register <n>` and `claude.account_numbers`.
A hub-wide write of `claude.account_letters` is refused while the list lacks a letter that a board entry's `account`,
or a `beam.yaml` of the prime or a beam on this machine, names; a `task_account` is not checked.

## Registering accounts on a machine

The registry of numbers is one per machine, for every hub on it.

- `lym claude account register <n>` registers n and writes its desktop launcher, `lym-account-<n>`,
  which runs `lym claude login <n>`.
  It creates `~/.claude-account<n>` when absent,
  and links into it each of `settings.json`, `plugins` and `CLAUDE.md` that `~/.claude` holds and the directory lacks;
  an entry already there is never replaced.
  A number whose directory resolves to `~/.claude`, or is no directory, is refused.
  On Windows a file cannot be linked,
  so register refuses while the directory lacks `settings.json` or `CLAUDE.md` and `~/.claude` holds it:
  copy the file into `~/.claude-account<n>` by hand, then run register again.
- `lym claude account unregister <n>` removes n and its launcher, and leaves the directory and its login as they are.
- A machine with no registry yet registers each `~/.claude-account<n>` directory present, once.
- `lym machine start` keeps one launcher per registered account.
- A dev build of lym leaves every launcher as it stands, and warns.

## Logging in and running on an account

- `lym claude login <letter|n>` starts Claude in your terminal on the account, so you type `/login`.
  The account's desktop launcher runs it with the number.
- `lym claude run <letter|n> [-- <claude arguments>]` starts your own session on the account,
  and refuses one that holds no login.
- Given no account, either command lists the registered accounts and asks.
  On a standard input that is no terminal it refuses.

## Where an entry's account comes from

In the prime or a beam, `beam.account` is the account of its own orch,
and `beam.task_account` the account of the tasks below it.
`beam.task_account` is set only in the prime's or a beam's `beam.yaml`,
with `lym config beam --set task_account=<value>`.
Its default `""` leaves the tasks on `beam.account`.

A task's account is the first of these that is set:

1. The task worktree's pin on this machine, which `lym claude account set <letter>` writes.
2. The entry's own `account` field, on a task, a note or a plain project.
3. Its project's `account`, then that project's project, up to the root.
   A beam on the way contributes the `task_account` in its worktree's `beam.yaml`, else its `account`.
4. The prime's `beam.yaml`: its `task_account`, else its `account`.
5. `auto`.

The prime's or a beam's orch runs on its own `account`, else the nearest `account` above, else `auto`.
A task's own worktree files never set either key.
A new beam's `beam.yaml` gets neither key from its parent, and a landing never carries them to the parent.

A beam whose worktree is not on this machine stops the resolution with an error naming the beam.
Set `account` on the task's own entry, or make the beam's worktree on this machine.

`lym claude account set <letter>` in a task worktree pins the task on this machine,
and `lym claude account set auto` there clears the pin.
It takes effect at the worktree's next fresh Claude launch;
a running session, and a resume of it, keep their account.
It refuses a session of the task's own run:
run it as the operator or an orch in the anchored directory of the task's worktree,
for example with `env -C <anchored directory>`.
In the prime or a beam it moves the orch instead, as [The orch's account](#the-orchs-account) describes.

## When an account is used

- A fresh launch under `auto` picks an account anew.
  A resume stays on the account its session ran under.
  When that account was not recorded or is no longer registered, the resume settles on one anew.
- A fresh launch whose letter has no registered number, or whose account holds no login, is refused.
  No launch falls back to `~/.claude` or to another number.
- On macOS lym cannot see a login in the keychain, so an existing account directory counts as logged in.
- A launch outside a hub runs on `auto` over every registered account.
- No `CLAUDE_CONFIG_DIR` of your own or of the `env` module reaches a Claude session lym starts.

## Pacing and waiting

With `claude.pacing.enabled`, the default, lym measures each account's usage
and holds back a session an account is forecast to have no room for.

- An account admits a session while no usage limit blocks it
  and its five-hour window's forecast, with that session,
  stays at or under `claude.pacing.five_hour_target`, 95 % by default.
  The forecast reaches `claude.pacing.horizon` ahead, 1 hour by default,
  so sessions admitted early can still take the window to its limit before it resets.
- A seven-day window at its limit refuses until its reset.
- Before lym has measured a usage rate on an account,
  one whose five-hour use is at least `claude.pacing.fallback_from`, 50 % by default, or unread,
  takes at most `claude.pacing.fallback_cap` sessions, 2 by default.
- An account the hub's orchs run on is kept for them once its seven-day use passes
  `claude.pacing.orch_reserve`, 85 % by default, or higher as the reset nears,
  while another account admits the task session.
- A fresh launch in a task worktree under `auto` whose expected session time is known from the hub's earlier sessions
  also needs room in both windows to the end of that time.
- A dobby holds back a task's start until an account admits it, under a fixed letter too.
- A fresh launch in a task worktree under `auto` waits while no account admits it.
  A launch under a letter, a resume, and the sessions of an orch or the operator do not wait.
- `lym batten overview` and `lym beam status` show what waits and why.
- With pacing off, every account without a usage limit admits.

Every `claude.pacing` key is a machine key,
set from the prime with `lym config claude --layer machine --set pacing.<key>=<value>`;
`lym config claude` describes each.

## At a usage limit

A limit that stops a session of a run or an orch is recorded against the account number, for every hub on the machine.
Until it resets, `auto` picks the account only when a limit blocks every other one.

- A run or orch on `auto` switches to another logged-in, unblocked account.
- One on a fixed letter, a pinned task included, waits for the reset, as does an `auto` one with no other candidate.

## The orch's account

`lym beam start` checks that a running orch's account still fits its `beam.account`:
the letter's number, or under `auto` a registered, logged-in, unblocked account of the hub.
A session that fails the check is relaunched with a resume on the account the setting resolves to.
Run from the orch's own pane, the check runs after the command exits, and its outcome is in the orch's watch log;
if the log says the orch was left on its old account, run `lym beam start` again from outside the pane.
`lym orch refresh` and `lym orch distill` keep the session's process,
so a new account reaches the orch only at its next launch.

`lym claude account set <letter|auto>` run in the prime or a beam moves its running orch:

- It keeps the tasks on the account they resolve to now,
  by writing `beam.task_account` there when the file sets none.
  A later change of the account at a place above no longer reaches them.
- It commits `beam.account` and relaunches the orch in the background, and the conversation goes on.
- It refuses a worktree whose local override file holds a key it would write.
- A beam below with no `account` of its own takes the new value,
  and its running orch moves at its next `lym beam start` only when its account no longer fits.

## What the views show

- `lym board list --text`, the board README, `board.html` and the hub view
  show the account of each task whose worktree on the rendering machine holds one, such as `A [1]`.
  `[1]` means no hub letter maps to it.
- A beam's window and `lym beam status` carry an accounts block:
  each account's usage, resets and forecast, the next `auto` pick and each launch waiting for room.
  The board README shows none of this block, since it may be pushed to a public remote.
- `lym claude account show` prints the worktree's account and where it comes from,
  each account's usage and why it admits or refuses, and when its login runs out.
  `--explain` prints the latest picks and what decided them.
- Every session lym launches runs lym's status line, such as `Account A [1]: [5h: 1%] [7d: 88%]`.
- lym also reads an account's usage from Claude's account usage endpoint,
  at most once per account per ten minutes on the machine,
  sending the access token in the account's `.credentials.json`.
  lym never renews a token: it skips an expired one, which a Claude session on the account renews.
  A macOS login, held in the keychain, gives no such reading.

## Gates

A gate call lym starts itself runs its tiers on the account of its worktree's sessions.
Any other call keeps the `CLAUDE_CONFIG_DIR` it was started with when that names a registered account with a hub letter.
A tier whose own `env` in `gate.yaml` sets `CLAUDE_CONFIG_DIR` keeps that value.
No account directory goes to a farm, so a tier that needs a login has to run on this machine.

## Wiring a second account

1. Register the number with `lym claude account register <n>`.
   The linked `plugins`, `settings.json` and `CLAUDE.md` of `~/.claude` then serve every account.
2. Log the account in with `lym claude login <n>` or its desktop launcher, then `/login`.
3. Copy the MCP servers of `~/.claude.json` into `~/.claude-account<n>/.claude.json`,
   so the accounts load the same tools.
   A transcript copied from one account into another resumes only where the tools it used are present.
4. When the number is not the letter's position, map the hub's letter to it with
   `lym config claude --layer machine --set 'account_numbers={B: 3}'` from the prime.
   That sets the whole map.

Logging in, preparing the directories, and whether the use is within the accounts' and the organisation's terms
are the operator's to settle.
