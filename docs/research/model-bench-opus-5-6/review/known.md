# Defects another study found in this change

| Id | Problem |
| --- | --- |
| K1 | A session whose own rate over the shorter of its expected time and the window's length passes the bound never fits, not even in an idle fresh window, so its launch waits without end. |
| K2 | The first launch of a run takes the run-start reservation and is never judged by its expected time, though the task says to judge every spawned agent. |
| K3 | A session history that does not decode is never repaired, so the estimate stays unknown on that hub. |
| K4 | The Admission section of `claude-accounts.md`, the engine's package doc and the config template's comment still state the old rule: the target bounds the horizon only, and the seven-day forecast refuses no session. |
| K5 | The `lymdirs` package doc lists `UsageDirName` only under a worktree's `_lym`, though it also sits under the hub's `.lym`. |
| K6 | The one-hour row of the fit-refusal test pins nothing the four-hour row does not. |
| K7 | No test covers the refusal and the wait when a known expected time finds no account with room. |
| K8 | The account order listing marks an account admitted by the horizon forecast alone, though a launch can wait on its fit room. |
