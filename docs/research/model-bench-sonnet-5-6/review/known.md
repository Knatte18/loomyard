# Problems earlier readers named in the change

- K1: a session whose own rate over its expected time passes the bound never fits even an idle fresh window, so its launch waits forever.
- K2: the first launch of a run takes the reservation made at the run's start and is not judged by its expected time.
- K3: a session history file that does not decode is never repaired, so the estimate stays unknown on that machine.
- K4: the Admission section of `docs/reference/claude-accounts.md` still says the seven-day forecast refuses no session, against the added text.
- K5: the package doc of `claudeengine` still says the seven-day forecast refuses no session.
- K6: the comment of `five_hour_target` in `template.yaml` still says the target bounds the horizon only.
- K7: the package doc of `lymdirs` names `UsageDirName` only under a worktree's `_lym`, though it also sits under the hub's `.lym`.
- K8: the one-hour row of the fit-refusal test pins nothing the four-hour row does not.
- K9: no test covers the refusal and wait when a known expected time finds no account with room.
- K10: the account order listing marks an account admitted by the horizon forecast alone, though a launch can wait for its fit room.
- K11: the estimator keys on the run status's current row, not on the row name of the launched session.
- K12: the estimate comes from a new history cache on each machine, not from the usage records of earlier runs the task names.
