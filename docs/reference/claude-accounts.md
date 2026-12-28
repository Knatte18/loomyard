# Claude accounts on one machine

lym can spread Claude usage over the accounts registered on one machine.
Each worktree runs its Claude sessions under one account, which `beam.account` decides.
Which account runs a worktree is machine-local: it is never committed, and no other machine reads it.

## Accounts, letters and the setting

An account on a machine is a number.
Account `<n>` is the login in `~/.claude-account<n>`, derived from the number and never configured.
Every session lym launches runs on a registered numbered account;
none runs on the machine's own login in `~/.claude`.

Every machine of a hub shares the hub's board, while account numbers differ per machine.
So a hub names its accounts by letter, and each machine maps a letter to its own number.

- `claude.account_letters` lists the hub's letters, single upper-case letters such as `[A, B]`.
  Set it once, in the hub's default layer,
  with `lym config claude --layer default --set 'account_letters=[A, B]'` from the prime.
  A hub worktree's own `claude.yaml` that sets it is refused.
  It is unset by default:
  then no letter is refused as unlisted,
  and the hub's letters are every letter whose number this machine registers.
- `claude.account_numbers`, a machine key, maps a letter to this machine's account number, such as `{B: 3}`.
  Two letters may map to one number.
  A letter it leaves out maps to its position in the alphabet, `A` to 1,
  so accounts 1 and 2 are `A` and `B` with no map at all.

`beam.account` and a board entry's `account` take `auto` or a letter.
`auto` picks among the logged-in registered accounts the hub's letters map to.
A value an older build wrote still loads:

- `default` reads as `auto`.
- An account number from 1 to 26 reads as the letter at that position,
  which counts as listed even while the hub's list lacks it.
- A number above 26 has no letter and is refused, naming the letter list.

A letter written as a letter that a set list lacks is refused, naming the list and the command that adds it.
A letter whose number the machine has not registered is refused,
naming `lym claude account register <n>` and `claude.account_numbers`.
The refusal comes at the board write where this machine owns the entry,
at worktree creation at the latest, and at every launch.

A hub-wide write of `claude.account_letters` is refused while the list lacks a letter that a board entry's `account`,
the prime's own `beam.yaml` or a beam's own `beam.yaml` on this machine names,
and the refusal names each such place.
A `task_account` in a `beam.yaml` is not checked.

## Registering accounts on a machine

One machine-wide registry under the per-user lym state directory holds the registered numbers
for every hub on the machine.

- `lym claude account register <n>` registers n and writes its desktop launcher, `lym-account-<n>`,
  which runs `lym claude login <n>`.
  When `~/.claude-account<n>` is absent it is created.
  Each of `settings.json`, `plugins` and `CLAUDE.md` that `~/.claude` holds and the directory lacks is linked into it,
  in a new directory and an existing one alike;
  an entry already there is never replaced.
  A number whose directory resolves to `~/.claude`, or exists and is no directory, is refused.
  On Windows a file cannot be linked,
  so register refuses while the directory lacks `settings.json` or `CLAUDE.md` and `~/.claude` holds it:
  copy the file into `~/.claude-account<n>` by hand, then run register again.
- `lym claude account unregister <n>` removes n and its launcher, and leaves the directory and its login as they are.
- A machine with no registry yet registers each `~/.claude-account<n>` directory present, once,
  skipping one that resolves to `~/.claude`.
  A registry that holds no number stays empty.
- `lym machine start` keeps one launcher per registered account:
  it adds a missing one and removes one whose number is gone.
- A dev build of lym leaves every launcher as it stands, and each of these verbs then says so in a warning.

The registry is never committed, and no other machine reads it.

## Logging in and running on an account

- `lym claude login <letter>` or `lym claude login <n>` starts Claude in your terminal
  with the account's directory as its config directory, so you type `/login`.
  A letter is the hub's, resolved through this machine's map;
  a number names the account itself.
  The account's desktop launcher runs it with the number, so a monthly login needs no command line.
- `lym claude run <letter|n> [-- <claude arguments>]` starts your own session on the account,
  and refuses one that holds no login.
- Given no account, either command lists the registered accounts
  with the hub letters that map to each and whether each holds a login,
  and asks for a letter or a number.
  On a standard input that is no terminal it refuses, naming the form that passes the account.

## Where an entry's account comes from

Two settings decide the accounts: `beam.account` and `beam.task_account`.
In the prime or a beam, `beam.account` is the account of its own orch,
and `beam.task_account` the account of the tasks below it,
so the orch and its tasks can run on different accounts.
`beam.task_account` is set only in the prime's or a beam's `beam.yaml`,
with `lym config beam --set task_account=<value>`;
a board entry's `run_settings` that carry it are refused.
Its template value `""` leaves the tasks on `beam.account`.

A task's account resolves up the board's project chain, nearest first:

1. The task worktree's pin on this machine, which `lym claude account set <letter>` writes.
2. The entry's own top-level `account` field, on a task, a note or a plain project.
3. Its project's `account`, then that project's project, up to the root.
   A beam on the way contributes the `task_account` in its worktree's `beam.yaml`, else its `account`.
4. The prime's `beam.yaml`: its `task_account`, else its `account`.
5. With nothing set, the template's `auto`.

The prime's or a beam's orch runs on its own `account`, else the nearest `account` above, else `auto`;
`task_account` never reaches an orch.

A task's own worktree files never set either key.
A new beam's `beam.yaml` starts as a copy of its parent's,
so the beam's run drops both keys from it before it first marks the pair a beam,
and the beam follows the order above.
A key set in the beam later is its own and stays, and a landing never carries either key to the parent.
A key set in the beam before its first mark is dropped too, which can happen only while the beam's setup is halted.

A beam whose worktree is not on this machine stops the resolution with an error naming the beam.
Set `account` on the task's own entry, or make the beam's worktree on this machine.
A beam takes no `account` on its entry, so a beam under an absent beam sets it in its own `beam.yaml` instead.

## Rows

Each worktree holds a row in the hub's machine-local account file.
The row holds the resolved value, `auto` or a letter,
and the pick record, the letter and the account number of the latest launch.
For `auto` they are the account the latest pick took, and the first hub letter that maps to it.

- A worktree resolves its setting at each launch, except a resume on a recorded account,
  and a launch that resolves it writes the row's pick record.
  Under `auto` each fresh launch picks anew by the forecast order, so the row's account decides no fresh launch.
  A worktree's creation only checks that its setting resolves, and picks nothing.
- A resume stays on the account recorded in the run directory of its session.
  A resume whose record names `default` or an unregistered account resolves an account afresh
  and carries the transcript there.
- A row is read only for display, unless it carries the pin marker
  or is the prime's or a beam's row, which the orch reserve reads.
  `lym claude account set <letter>` in a task worktree pins the row to the letter,
  which then wins over every place of the chain;
  `lym claude account set auto` there clears the pin and returns the task to the chain.
  A row an older build wrote carries no pin.
- A rebuild keeps the row.
  A new worktree under a reused name resolves afresh, and removing the pair drops the row.
- A worktree that a machine takes over resolves its account afresh there, since rows are machine-local.
- A row an older build wrote, which names `default` as its account or holds no letter, reads as no row,
  and so does a usage record under `default`.

A launch that resolves the setting does so afresh, so a letter follows the machine's map.
A letter whose number the machine does not register refuses the launch, naming the ways forward.
A number whose directory holds no login refuses the launch, naming the directory.
No launch falls back to `~/.claude` or to another number.
A launch told no worktree, such as the operator's own `lym shuttle` run outside a hub,
runs on `auto` over every registered account, and is refused while none holds a login.

## The pick

The candidates are the registered numbers the hub's letters map to whose directory holds a login:
a `.credentials.json`, or on macOS the directory itself.
The pick ranks them in one order and takes the first;
the order works on account numbers, never letters.

### Admission

An account admits one more session when no recorded usage limit blocks it and, with pacing on,
its five-hour window forecasts at most `claude.pacing.five_hour_target`, 95 % by default, with the session added.
The target sits close to the limit and bounds the forecast over the horizon only:
sessions admitted early keep burning past it and can take the window to its limit before the reset.

The seven-day horizon forecast refuses no session:
a day may spend as much of the week as the five-hour windows let it,
and short of its limit the week weighs only in the order.
A launch whose expected session time is known is also held to the seven-day limit to its end,
as the paragraph on expected session time below describes.
With pacing on, a seven-day window already at its limit does refuse, until its reset.

With pacing on, an account the hub's orchs run on is also kept for them once its seven-day window
leaves only the room the orch sessions on it are forecast to need until the seven-day reset.
That room is their measured rate times the time to the reset, so the reserve shrinks as the reset nears.
The rate is the orchs' share of the seven-day rise over the samples of the window's period,
per hour of wall time from the first samples an orch ran in.
So later hours in which no orch ran count as hours they used nothing, and earlier hours do not count.
`claude.pacing.orch_reserve`, 85 % by default, is the least percentage the account is kept past,
and the whole rule while no orch rate is measured.
Those accounts are the ones the rows of the prime and of each beam name,
as each one's latest fresh launch on the machine wrote it.
A task session's pick, its run's start, its launch's wait for room and its usage-limit switch
then refuse such an account while another logged-in account admits the session, and take it when none does.
An orch's own session is never held by the reserve,
so task sessions cannot spend the orchs' account to its weekly limit while another account still has room.

A window's forecast is its used percentage plus its burn times the time to its reset,
counted up to `claude.pacing.horizon`, an hour by default.
The short horizon front-loads each five-hour window:
early in a window the forecast counts only the next hour's burn,
so a fresh window takes sessions as fast as its limit allows,
and only in the window's last hour does the forecast reach the reset.
Room a window still has at its reset, or when the machine goes off, is lost,
while a window spent early can reach its limit before its reset,
and its running sessions then meet the usage limit described under [At a usage limit](#at-a-usage-limit).
A horizon of five hours spreads the forecast burn evenly to the reset instead.
The burn is the summed rate of the sessions active on the account and its open reservations,
with the new session's own.
A reservation is dropped by its launch's first status line call that carries activity,
or lapses ten minutes after it is made, or after a launch takes it.

So at 50 % used with four hours to the five-hour reset and 8 points an hour per session,
five sessions forecast 90 % and are admitted, and a sixth forecasts 98 % and is refused.
Half an hour before the reset the forecast counts only that half hour, and the sixth forecasts 74 % and is admitted.

A rate is measured from the account's samples over `claude.pacing.rate_span`, an hour by default:
per kind of session and model, else per kind, else for the account.
The rise between two samples is shared among the sessions active at the later one,
and is counted only when both samples hold an active session and the same window reset.
A key active for less than `claude.pacing.minimum_active_time`, 15 minutes by default, has no rate,
and neither has a kind, or a kind and model, whose sessions saw no rise:
the next key gives the rate.
The account's own rate counts a rise under one point as one,
so twenty quiet minutes rate a session at 3 points an hour, not zero.
A smaller key's share counts as it is, since a share of one point is often less than a point.
A key active long enough whose sessions saw no rise
caps the rate the next key gives at one point over its own active time,
so a quiet kind is not rated by what a busy one burned at other times.

An account with no rate admits up to `claude.pacing.fallback_cap` sessions, 2 by default,
while its five-hour reading is used to `claude.pacing.fallback_from` or more, 50 % by default.
Below that, or once the reading has reset since it was taken,
the window has room for sessions whose rate is not measured yet, and the forecast alone bounds the account.
An account with no five-hour reading stays under the cap.
The cap's refusal names each session it counts by its kind and the hub it is in,
and for a reservation also the worktree, running and reserved apart,
such as `running build in models, orch in loomyard and reserved build in models/t1`.

A window whose reading has reset reads fresh,
and a window missing from an account's record of other windows never refuses.
A reading that lacks a window drops the stored one once its reset has passed,
so an account whose plan drops a window shows it as absent instead of the old figure.

Dobby starts a task's run only while an account admits it.
It judges the candidates and writes the reservation under one hold of the session ledger's lock,
so reservations from every hub on the machine count against each other;
they do not cross machines.
It reserves a session of the kind and model the run's first agent session will have:
the row it runs for, such as `Darn-Write`, and the model that row's model-spec setting resolves to.
It reads settings and model aliases as the task's worktree will:
the task's run profile and run settings are its local layer, as Seed-Child writes it,
and the prime's local files do not count.
It reserves with no kind or model, and the rate is the account's own measurements, in these cases:

- the run may first launch a session whose model it cannot tell from one setting, such as a review's, an llm driver's,
  or the plan-ahead check of a run with an unlanded dependency;
- that row's model-spec setting is empty, or names a model of an engine that keeps no accounts;
- the first session cannot be read, which is logged and never refuses the start.

The launch that takes the reservation writes its own kind and model onto it.
A refusal leaves the task waiting, and `lym batten overview` shows `account room on <account>` with the forecast.
The worktree's next fresh run launch takes the reservation and runs on the reserved account
while the setting is `auto` and that account is logged in and not blocked;
a launch that settles on another account releases it.

Every other fresh launch in a task worktree whose setting is `auto` waits the same way,
before its run directory exists,
so a running run's later launches and a hand `lym batten run` pass never go ahead on an account that refuses them.
It asks again after 15 seconds, the wait doubling to a minute,
and reserves the account that admits it, which the launch then takes.
The first launch of a run dobby started takes dobby's reservation
and does not wait while its expected session time is unknown.
With a known time it is judged afresh as described below:
a refusal keeps dobby's reservation and the launch waits.

Such a launch is also judged by how long its session is expected to run.
Each session of a run that ends done adds its span to the hub's session history,
under the run's recipe and profile, the row it ran in and its role.
A resumed session's span starts at its first start, not at the resume.
A launch's expected time is the median span of the newest sessions of its recipe, profile, row and role,
ten at most;
with fewer than three such sessions it is unknown, and the launch is judged by the forecast alone.
With a known time an account also needs room for the session to its end:
each window is forecast to the earlier of that end and its reset, with the session's rate added to the burn,
and the five-hour window may reach at most `claude.pacing.five_hour_target`, the seven-day window at most its limit.
A window the session alone would take past its bound over the shorter of its expected time and the window's length
is left out of this check, since no account could ever have that room;
the forecast to the horizon alone judges that window.
An account that admits by the forecast but lacks that room is passed over for one that has it,
and with no such account the launch waits as a refused launch does.
So at 50 % used with four hours to the five-hour reset, 8 points an hour per session and one session running,
a session expected to run four hours forecasts 114 % and waits, though the one-hour forecast admits it at 66 %.
The history is a cache under the hub's board-level `.lym`, so a fresh machine starts without it.

A waiting launch shows in the account block of `lym batten overview` and `lym beam status`
as `launch <worktree> <kind>: waits on account room on <account>`,
with the forecast and how long it has waited;
it leaves the block within three minutes of its last ask.
A launch under a letter, a resume, and the sessions of an orch or the operator do not wait.

### Order

An account a usage limit blocks ranks after every other, the earliest block end first;
when every candidate is blocked, the pick for an `auto` row takes the first of them.
Of the rest, an admitting account ranks first, then the higher weighted total of the factors, then the lower number.
With pacing on, a refusing account whose seven-day window is at its limit ranks after the other refusing ones,
whatever its total.
An account the orch reserve refuses ranks first of the refusing ones.

The factors:

- `claude.pacing.weights.weekly_spend`:
  the weekly headroom the five-hour windows can still reach before the weekly reset, over the hours to it.
  It scores as a multiple of the whole quota spread evenly over the week.
  An earlier weekly reset ranks first, and weekly quota past reach counts as lost.
- `claude.pacing.weights.window_room`:
  the five-hour target less the five-hour forecast with the session, as a share of the target,
  over the horizon as a share of `claude.pacing.horizon`, taken as at most five hours.
  An unused window with no burn and no measured session rate, whose reset lies past that horizon, scores 1,
  and so does a five-hour window the account's plan lacks, since it never binds.

Each factor scores about 1 at its even reference, so the default equal weights give each a like share of the total.
Take two accounts with room in their five-hour windows:
the one with more weekly headroom per hour to its weekly reset outweighs one with a little more five-hour room.

With pacing off every unblocked account admits and the account with the most room left ranks first.

### Settings

Every `claude.pacing` key is a machine key, set with `lym config claude --layer machine --set pacing.<key>=<value>`:
`claude.pacing.enabled`, `claude.pacing.five_hour_target`, `claude.pacing.orch_reserve`, `claude.pacing.rate_span`,
`claude.pacing.minimum_active_time`, `claude.pacing.fallback_cap`, `claude.pacing.fallback_from`,
`claude.pacing.horizon` and `claude.pacing.weights`, a weight per factor.
A `claude.pacing.rate_span` over a day, the age past which samples are dropped, is refused at load.
The retired `claude.pacing.target`, which held every window to one target, reads as absent,
with a warning in the log and in the account overview naming the commands that remove it and set the five-hour target.

## Retired account keys

The retired `claude.registered_accounts`, the `claude.accounts` list and `claude.account_pins` read as absent,
with a warning in the log naming the command that removes them.
While the machine file holds the list,
the next launch, `lym claude account set` or `lym claude account show` migrates it;
`account register`, `account unregister` and `account show --explain` leave it.
Each entry of positive weight whose `config_dir` is `~/.claude-account<n>` registers n in the machine-wide registry,
skipping one that resolves to `~/.claude`.
The retired list is then removed, and so are the pins when the file held them.
The pins have no counterpart there: set `beam.account` in the prime's or a beam's `beam.yaml` instead.
A list naming no numbered directory is left as it is, and so is its warning.

## At a usage limit

The limit is recorded against the account number the run launched under,
in the usage record every hub on the machine reads,
so no hub picks the account again before the limit resets.
A block an older build recorded in a hub's own usage record still counts until it passes.
A run whose resolved setting is `auto`, a pin included,
switches to the first other unblocked logged-in account of the pick's order that the hub's letters map to,
rewrites its run directory's account record and updates the row.
The setting stays `auto`.
A run on a fixed letter waits out the limit's reset, as does an `auto` run with no other candidate.
Neither falls back to `~/.claude` or to an unregistered number.

## The orch's account

`lym beam start`, or any bring-up that finds the orch's session still running,
checks the account the session launched under against the orch's `beam.account`.
Under a letter the session must run on the letter's number.
Under `auto` it must run on an account the hub's letters map to,
registered, holding a login and blocked by no usage limit.
A session recorded on no account, or on `default`, fails.
A failed check relaunches the orch with a resume on the account the setting resolves to now,
carrying the transcript there.
Run from the orch's own pane,
the bring-up hands that check and relaunch to a detached process that runs once the bring-up exits,
and warns that it did;
the outcome is in the orch's watch log.
A bring-up still running when that process gives up waiting leaves the orch on its old account, and the log says so.
Run `lym beam start` again from outside the orch's pane then.
An `auto` orch on a usable account is left alone, even when the pick's order would now take another account first.
A bring-up that finds the orch's recorded strand listed but dead checks it the same way before it resumes the session.
`lym orch refresh` and `lym orch distill` keep the session's process,
so the account reaches the orch only at its next launch.

`lym claude account set <letter|auto>` run in the prime or a beam moves its running orch:

1. When that worktree's own `beam.yaml` sets no `task_account`,
   it writes there the account its tasks resolve to now, so the tasks keep it.
2. It writes `beam.account` through `lym config beam`, which commits it.
3. It starts a detached relaunch of the orch and returns.
   The relaunch waits for the verb to exit, so the orch can run the verb through its own shell,
   then resumes the session on the account the new setting resolves to, and the conversation goes on there.

The verb refuses a worktree whose local override file holds a key it would write, which would win over that write.

A beam below that sets no `account` of its own now follows the new value.
Its orch moves at its next `lym beam start` when its account fails the check:
under a letter, an orch on any other number;
under `auto`, only an orch on an unusable account.
The written `task_account` no longer follows a later change of the account at a place above.

`lym beam create` checks that the new beam's setting resolves to an account this machine can run on
before it starts the beam's run,
so a beam never launches its first orch on an account that refuses it.

## What the views show

- `lym board list --text`, the board README's Account column, each entry's head in `board.html`
  and the hub view's Board panel show the account a task's sessions run on,
  for each task whose worktree holds a row on the rendering machine.
  It is the row's account number with the hub letter that maps to it now, such as `A [1]`,
  or `[1]` when no hub letter maps to it.
  A task with no row there, a note and a project show no account.
  No view shows the setting a row was resolved from or the letter its pick recorded;
  `lym claude account show` in the worktree prints both.
  An open plain project has no row, so its facts line names its account.
- The README's Settings table shows, for the root and each beam, its orch's account in the Account column,
  and its tasks' account, `task_account` else `account`, in the Tasks' account column,
  each with the place that set it.
- A beam's window and `lym beam status` carry an accounts block
  with an entry for each of the hub's accounts registered on this machine, named by letter and number,
  such as `A, B [1]`.
  It shows:

  - each window's use, reset, reading age and forecast, a stale or absent window, and a usage limit's block;
  - the account a fresh `auto` session gets now and why;
  - each launch waiting for account room with its worktree, kind, refusing account, forecast and time waited;
  - warning rows when no account is registered, when `claude.account_letters` maps to none registered
    or when the machine file still holds a retired account key or the retired pacing target.

  The hub's accounts are those its letters map to on that machine while `claude.account_letters` is set,
  so an account the machine registers for other hubs is not in the block;
  with the list empty they are every registered account.
  The board README shows none of this block, since it may be pushed to a public remote.
- `lym claude account show` prints the current worktree's row
  and the `beam.account` it follows with the place that set it,
  then the account number each hub letter maps to and the registered numbers.
  For each registered account by letter and number it prints its directory, whether it admits a session or why not,
  the time its current refusal ends, each window's use, reset and forecast, and its active sessions per kind.
  That time is a usage limit's block's end or the reset of the window that refuses,
  and it is none when nothing refuses or no known reset ends the refusal.
  A `login:` line shows when the account's login runs out:
  the time left and the moment, that it ran out with its `lym claude login` step, or that it is not known.
  An account no hub letter maps to shows by its number alone, such as `[2]`.
  In place of its admission it says that no session of the hub runs on it.
  With pacing on, an account the hub's orchs run on names the orch reserve that keeps it for them.
  Its last line names the account a fresh `auto` session would take now, and why;
  in a task worktree that pick holds the orch reserve.
  `lym claude account show --explain` prints the latest picks on the machine, newest first:
  each candidate's factors, total, admission and whether it was chosen.
- Every session lym launches, your own `lym claude login` and `lym claude run` sessions included,
  runs lym's status line.
  It records the account's usage windows as the session works,
  in one record per account that every hub on the machine shares.
  It shows `<account>: [5h: <n>%] [7d: <n>%]`, such as `Account A [1]: [5h: 1%] [7d: 88%]`.
  The account shows as the board names it, by the hub letters that map to it and its number;
  outside every hub it shows by its number alone, such as `Account [1]`.
- The status line also stamps its launch in the machine's session ledger
  with the account, hub, kind of session, model and last activity,
  and samples the account's windows with the kind and model of each session active on it in the last ten minutes.
  It samples when a window changes or a minute has passed.
  The ledger also keeps reservations, a record of each pick and each launch waiting for account room.
  A waiting launch is dropped three minutes after its last ask;
  entries, picks and samples older than a day are dropped.
  The ledger and the samples live under `claude-accounts` in the per-user lym state directory.
- A launch's status line also caches its line under `claude-accounts`.
  For half a minute after each recorded call it prints that line without running lym,
  so it records a reading at most about every half minute, and its refresh each minute still samples the account.
- When lym weighs an account for an admission, a pick or the account views,
  and has not tried a reading of its own in the last ten minutes,
  it takes one from Claude's account usage endpoint, also while sessions run on the account.
  That reading replaces the stored one at an unchanged reset time, lower or higher,
  so an early reset of the account's usage shows at the next such reading.
  Between two of them a status line raises the stored figure and never lowers it,
  and a session with no answer since the last one, such as an idle session, does not change it.
  The request carries the access token in the account's `.credentials.json`.
  The usage reader renews no token, so it skips one near its expiry,
  and a darwin login, held in the keychain, gives none.
  A failed request is logged and the stored reading stands.
  Each account is tried at most once per ten minutes across the machine's hubs.

`lym claude account set` in a task worktree pins or unpins at the worktree's next Claude launch,
which carries the session's transcript into the new account's directory.
A running task session keeps its account.
It refuses a session of the task's own run:
run it as the operator or an orch in the anchored directory of the task's worktree,
for example with `env -C <anchored directory>`.
In the prime or a beam it moves the orch instead, as [The orch's account](#the-orchs-account) describes.

No `CLAUDE_CONFIG_DIR` of the operator's own or of the `env` module reaches a Claude session lym starts:
every launch sets it to the account's directory.

A gate lym starts itself, such as a row's verify, runs its tiers on the account of its worktree's sessions.
In a worktree that has no account yet, it takes the one the next launch would take, a pin included.
A gate an agent calls keeps the account of the agent's session when that is a registered one with a hub letter,
whatever the `env` module names,
and a tier whose own `env` in `gate.yaml` sets `CLAUDE_CONFIG_DIR` keeps that value.
When no account can be chosen, the gate says so in its output and runs all the same.
The gate's run record names the account's letter as `account_letter`.
No account directory goes to a farm, so a tier that needs a login has to run on this machine.

## Wiring a second account

1. Register the number with `lym claude account register <n>`.
   It links `plugins`, `settings.json` and `CLAUDE.md` of `~/.claude` into `~/.claude-account<n>` where it lacks them,
   so lym's deploy, which syncs plugins into `~/.claude`, serves every account,
   and the accounts carry the same `enabledPlugins`.
2. Log the account in with `lym claude login <n>` or its desktop launcher, then `/login`.
3. Copy the MCP servers of `~/.claude.json` into `~/.claude-account<n>/.claude.json`,
   so the accounts load the same tools.
   A transcript copied from one account into another resumes only where the tools it used are present.
4. When the number is not the letter's position, map the hub's letter to it with
   `lym config claude --layer machine --set 'account_numbers={B: 3}'` from the prime.

Logging in, preparing the directories, and whether the use is within the accounts' and the organisation's terms
are the operator's to settle.
