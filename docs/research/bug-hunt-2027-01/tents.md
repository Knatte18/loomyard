# Bug hunt: gates and agents in tents

```yaml
date: 2027-01-02
commit: 8f1626b53
by: hunt-tents, darn writer on claude-opus-5-6
status: acted-on
outcome: >-
  the three filed faults are fixed: the commands `tent-door-misses-commands` names now run outside an agent's tent,
  `lym tent status` names a broken policy (`tent-status-hides-policy`),
  and the next start or the end of the run removes what a refused start left (`refused-tent-leaves-env`).
  No fault that loses work was found.
```

Nothing found here stands in the way of a first trial with reviewers alone.
Keep the kind `sampler` out of `tent.agents`:
the coordinator of a rewrite is told to run `lym shuttle run`, which has no way out of a tent and has not been tried in one.
No Claude session ran in a tent, and the gates' tents were read in the code alone.

## Faults filed

| Note | Weight | What happens | Shown |
| --- | --- | --- | --- |
| `tent-door-misses-commands` | High for `plan`, `burler-fixer` and `sampler`, medium for reviewers | Commands an agent is told to run fail, since they write under the closed `.lym` or need tmux, and the list of commands that run outside lacks them. | By runs in tents |
| `tent-status-hides-policy` | Medium | With a broken policy, `lym tent status` says that the camp runs and names no problem, while every tent is refused. | By a run |
| `refused-tent-leaves-env` | Low | A refused start leaves a file with the hub's environment variables in the run's folder, one per try. | By runs |

The commands of the first note:

| Command | Who runs it | In a tent |
| --- | --- | --- |
| `lym loom insert-card`, `remove-card` | The planner and the fixer of a plan review | Always fails, and calls the failure transient |
| `lym loom parent-review await` | A reviewer and the Bouncer's judge | Fails once the parent's deadline has passed with no answer, and says to run it again |
| `lym rewrite divide` | The sampler | Always fails |
| `lym shuttle await-forks` | A session with forks | Fails under the guide's policy, which has no tmux; the agent then takes each fork's result as it arrives |

## How it was done

Two temporary tests ran the built `lym` and the installed tenter v1.7.0 in throwaway hubs, and were removed.
Shell commands stood in for the agents, started by `lym tent agent` with the access of each kind.
One test used the policy of `docs/guides/gates-in-tents.md` without the pack `go`, and a made-up login.
lym sent that false key to the usage endpoint of the Claude account, which refused it.

## Tried without a fault

- An agent that writes code can commit in its tent under the guide's policy.
- A start with a second Claude account needs no new yes, and sees that account's folder.
- `lym creel post` from a tent in a strand's pane reaches another strand, under the agent's own name.
- A note written with `lym board upsert` from a tent reaches the board.
- `lym loom validate-description`, `validate-discussion`, `lint-comments`, `lint-limits`, `peers` and `lym quarry toc` run in a tent.
- A run whose agent cannot start because the policy is broken ends with tenter's own error in its text.
- `lym loom set-aside` lists in a tent when the lock file of its record exists.
  It fails without that file, but lym makes it together with the record.

## Only read in the code, and not filed

- When the process behind the door has crashed, lym puts `tenter up` off while any command still runs outside.
  Each new call through the door then fails until that command ends.
- Turning the switches off leaves the camp running, and the guide does not say to run `tenter down`.
- A command that runs outside gets the `PATH` of whoever started the camp.
- `_bolt/.lym/tent/sessions` gets an empty file per session and is never emptied.
- While the hub has no camp of its own, one camp of another project whose policy cannot be read stops its first start.
  By tenter's own documents, tenter refuses a new camp then too.

## Seen on this machine

`tenter camps` lists a crashed camp of a lym test from 2026-12-31 whose folder is gone.
A test cut off before its cleanup can leave such an entry.

## Not tried

- A real Claude session: its login, hooks, plugins, transcript and resume.
- Gates in tents, a whole run with both switches on, and a sleep of the machine.
- The orch and the helper agents in tents, and what an orch starts from one.
- `lym shuttle run` from a tent, which the coordinator of a rewrite uses: the test hub had no account to run it on.
