# Reproducing the trust-dialog hang

Manual, operator-run verification for the startup step inside `internal/shuttleengine.Runner.StartGated`.
It is not automated, because it launches a real, billed interactive Claude session
and changes the `.claude.json` of one of the operator's Claude accounts.

The startup step is verified only by a pass of this recipe on a path the account has never trusted.

## Why the path matters

The trust gate keys on the child worktree's absolute path in the `projects` map of `.claude.json`,
not on worktree freshness.
A repro that reuses an already-trusted path passes silently and proves nothing.
The file is `~/.claude-account<n>/.claude.json`, where `<n>` is the [account](claude-accounts.md) the session runs on.

## Steps

1. Build `lym` from this branch: `go build ./cmd/lym` (cgo required).
2. Choose a hub path containing a fresh UTC timestamp so it cannot have been trusted before,
   for example `$HOME/Code/r5sandbox/trust-repro-<YYYYMMDD-HHMMSS>-LYMHUB`.
   Before you create the hub, run `export LYM_TEST_HUBS="$HOME/Code/r5sandbox"` in a shell,
   and run every later `lym` command of this recipe in that shell:
   a build with no channel writes only the hubs under the directory this variable names.
   Create a fixture hub there with `lym fabric clone`.
3. Before launching, prove that the child worktree's absolute path is untrusted:
   `jq --arg p "<abs worktree path>" '.projects | has($p)' ~/.claude-account<n>/.claude.json` must print `false`.
   If it prints `true`, pick a new timestamp.
4. In that worktree, run `lym loom start`.
   The driver steps the run to its first row that starts an agent session, such as `Discussion-Write` of a tapestry run.
   Confirm that the session's strand is there: `lym reed status` lists it.
5. Baseline without the startup step (optional):
   `tmux capture-pane -p -t <agent pane>` shows the trust dialog ("Yes, I trust this folder") indefinitely.
6. Expected result with the startup step: the dialog is dismissed, and the agent pane shows the session working.
   `jq --arg p "<abs worktree path>" '.projects[$p].hasTrustDialogAccepted' ~/.claude-account<n>/.claude.json`
   prints `true`.
   Check that field, not the entry's presence:
   Claude Code creates an entry for every launch directory, whether or not the gate was accepted.
   A `run.json` under the session's run dir carries `started: true`.
   If the trust dialog never cleared, the row's step fails with shuttle's `ErrNotStarted` message,
   and `startup-capture.txt` in the session's run dir holds the last pane capture.
7. Tear the fixture down afterwards by removing the hub directory.
   The `.claude.json` entry it leaves is harmless.

## Recording the outcome

Record these in the PR or task notes:
the `jq` output before and after step 6,
and a `tmux capture-pane` snippet showing the dialog appear (baseline, optional) and the agent pane proceed past it.
