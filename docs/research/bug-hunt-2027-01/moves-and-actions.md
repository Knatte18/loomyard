# Fault hunt: moving a hub, board actions and stopping a hub

```yaml
date: 2027-01-02
commit: 8f1626b53
by: hunt-moves-and-actions, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

Moving a hub, running an action and stopping a hub hold up well, also when they are cut off.
Four faults were shown by a test, and they are filed in three notes.
None of them loses code or records.

## Faults filed

Ranked by harm, most harmful first.
Each note is labelled `bug` under the project `new-parts-faults`, with what happens, how to show it, the files and an advised fix.

| Slug | Weight | What happens |
| --- | --- | --- |
| `moved-hub-mail-fails` | medium | creel keeps the other hub by its folder. Once one of two hubs is moved, an answer to an earlier question is refused or comes back after an hour, and so does a message that still waited. |
| `stop-all-leaves-action` | medium | `lym beam stop --all` leaves a running action's script and runner alive and reports no failure. |
| `cut-off-move-passes` | low | A move cut off after its first mending step passes for a finished one. lym then starts with sessions and state that name the old folder. |
| `cut-off-move-passes` | low | A move refused because an action runs calls it a landing, and advises the stop that does not end it. |

## How it was done

The code was read first, and each suspicion worth it was then tried in a temporary test, run through `lym gate test`.
The tests stand in the notes as steps, and not in the repository.

- **Mail:** two real creel daemons, with a fake list of hubs that gives the moved hub its new folder.
  A reply with no hub moved arrived, so the move is what breaks it.
- **Stop:** a real process registered as an action's runner, with the real reap and the real end of the hub's services.
  The pause, the tmux steps and the dobby's end were stubbed, and what they do with an action is only read.
- **Move:** a real throwaway hub with a pair and stored state.
  The cut was made by running the first mending step alone.

No hub in use was changed.
The records of one that had been moved earlier the same day were searched for its old path, by reading alone.
Its creel journals of the last days still hold it.

## Read in the code only, and not filed

- A stop of an action that lands between the script's success and the record of it marks the action as stopped.
- The recorded result of an action is not flushed to disk, so a power cut can lose it.
- An action whose runner dies just before the script starts is marked as failed, though nothing ran.

Each needs an interruption within a moment, so none was filed.

## Held up

Shown in the trial of a cut-off move:

- The same call again mends what the cut left, also after the hub was moved once more.

Read in the code, with no fault found:

- The refusals of a move, and the rewrite of links, strand tables, run records, approvals, the push ledger and the hub view.
- A runner that dies, a script that outlives its runner, and an action stopped while it waits for a lock.
- The batten passes, which run in the dobby's own process and so end with it.

A setting that holds the hub's path stays as it was after a move, and the command does not name it.
The trial showed it for a tier's `dir` in `gate.yaml`.
`docs/guides/moving-a-hub.md` says so, so it is no fault.

## Not tried

- A move or a stop on Windows or macOS.
- A whole stop with live agents, a tmux server and a real action.
- A move with a large session history, and how long its later steps then take.
- .NET and TypeScript build folders after a move; the guide says that the command does not name them.
- `stop-all-orch-restarted`, which was known and is being fixed.
