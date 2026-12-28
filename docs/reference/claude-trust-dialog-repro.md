# Reproducing the trust-dialog hang

Manual, operator-run verification for the startup step inside `internal/shuttleengine.Runner.StartGated`.
It is not automated, because it launches a real, billed interactive Claude session
and mutates the operator's own `~/.claude.json`.
That puts it outside the Test Tier Purity boundaries any `go test` run must stay inside.

The startup step is verified only by a pass of this recipe on a path this host has never trusted.

## Why the path matters

The trust gate keys on the child worktree's absolute path in `~/.claude.json`'s `projects` map,
not on worktree freshness.
A repro that reuses an already-trusted path passes silently and proves nothing.

## Steps

1. Build `lym` from this branch: `go build ./cmd/lym` (cgo required).
2. Choose a hub path containing a fresh UTC timestamp so it cannot have been trusted before,
   for example `$HOME/Code/r5sandbox/trust-repro-<YYYYMMDD-HHMMSS>-LYMHUB`.
   Create a fixture hub there through lym's own clone flow, `lym fabric clone`;
   pin the exact invocation from `lym fabric clone --help`.
   The fixture must not be hand-assembled, in the spirit of the `hubforge` fixture rule in `PATTERN-test-isolation`.
3. Before launching, prove that the child worktree's absolute path is untrusted:
   `jq --arg p "<abs worktree path>" '.projects | has($p)' ~/.claude.json` must print `false`.
   If it prints `true`, pick a new timestamp.
4. In that worktree, run `lym loom start`.
   The driver steps the run to its first row that starts an agent session, such as `Discussion-Write` of a tapestry run.
   Confirm that the session's strand is there: `lym reed status` lists it.
5. Baseline without the startup step (optional):
   `tmux capture-pane -p -t <agent pane>` shows the trust dialog ("Yes, I trust this folder") indefinitely.
6. Expected result with the startup step: the dialog is dismissed, and the agent pane shows the session working.
   `jq --arg p "<abs worktree path>" '.projects[$p].hasTrustDialogAccepted' ~/.claude.json` prints `true`.
   Check that field, not the entry's presence:
   Claude Code creates an entry for every launch directory, whether or not the gate was accepted.
   A `run.json` under the session's run dir carries `started: true`.
   If the trust dialog never cleared, the row's step fails with shuttle's `ErrNotStarted` message,
   and `startup-capture.txt` is left in the session's run dir as the diagnosis artifact
   (the last pane capture taken before the not-ready teardown).
7. Tear the fixture down afterwards by removing the hub directory.
   The `~/.claude.json` entry it leaves is harmless.

## Recording the outcome

Record these in the PR or task notes:
the `jq` output before and after step 6,
and a `tmux capture-pane` snippet showing the dialog appear (baseline, optional) and the agent pane proceed past it.
