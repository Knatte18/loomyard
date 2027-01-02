// actiondoc.go holds the package documentation's section on actions:
// their fields, their status and release, and the landings they hold.

// # Actions
//
// An action runs one script of the hub's action config in the prime, once the entries it waits on have landed.
// It has no run and lands no code, and it stands outside every project.
// It carries a slug, title, brief, body, `script`, depends_on, `holds`, a park and a status.
// A write giving it another field is refused.
// No write changes an entry's kind to or from action, and only an action carries a script or `holds`.
// Config.ActionScripts reads the configured scripts.
// A write that sets the script to a name they lack is refused, listing the names they hold.
// An action whose script has left the config still takes every other write.
// Only the operator and an orch create, change or remove an action.
//
// Its status is one plain word, or empty once it is released: draft, running, failed or done.
// A write by hand releases a draft or failed action, or makes a released one a draft again;
// running, failed and done belong to the run of the script.
// StartNextAction, RecordActionSuccess and SettleAction are that run's writes, made by lym itself in every session.
// A recorded success leaves the status running, so the action still holds what waits on it and the next action.
// The listings and the pages show such an action as done, and `lym board get` prints the stored status.
// NextAction names the action to start: released, under no park, with every dependency met and no other action running.
// The one released first goes first, though an action has no place in the release queue.
// A start stamps the run's id and the machine on the action, and a settling applies only while that id still stands.
// A run that ended before its script started leaves the action released, with its release stamps as they were.
// The settling then writes how many runs in a row lost their runner before the script.
// A start keeps that count, and a release of a draft or failed action clears it.
// An ended run stamps the commit the script ran at, when it settled and, when a step failed, why.
// The next release clears those facts, and a payload naming one is refused.
// The release of a failed action is its retry.
// A running action takes no status, no removal, no rename and no change of its script, depends_on or `holds`.
// A done one takes no change of those three fields.
// The board's own strip of a removed slug and its rewrite of a renamed one pass both locks.
// So does the move a merge makes of a running action's hold.
// On a direct write, so does the move a raddle filing makes of a wait onto the filed parts.
//
// A script configured with `operator_release` leaves the release of its actions to the operator.
// Every other session's release of one is refused.
// The start makes such an action a draft again unless the operator's stamp names its script.
// The operator's release stamps the script's name on the action as `operator_release`,
// and a release by any other session clears the stamp.
// ReleaseDeploy is the operator's release of a deploy for one confirmed commit.
// It also stamps that commit as `operator_release_commit`, and the script runs at no other.
// Every other release clears that commit, and so does whatever clears the stamp.
// The operator's own change of the script moves the stamp to the new name.
// Another session's change of a stamped action's script, depends_on or `holds` clears the stamp and makes it a draft.
// The board's own strips and rewrites of depends_on and `holds` keep the stamp.
// A payload naming the stamp or its commit is refused as an unknown field.
//
// A write that adds a wait on an entry inside an open beam is refused, naming the outermost open beam to wait on instead.
// So is a merge that moves a wait there.
// In the cycle check, an action that is not done also waits for every front task of the prime not done or abandoned.
// The rules on scripts, writers, releases, added waits and added holds run only on a direct write;
// the locks of a running and a done action hold in the replay too.
//
// `holds` names tasks that must not land before the action is done, and HoldingActions reads which actions hold a task.
// The hold stands from the write that names the task until the action is done or removed, or the slug is taken off.
// So it stands while the action is a draft, parked, waiting, running or failed.
// A write that adds a slug is refused when the script lacks `holds_landings`.
// So is one that adds a front task or a slug that is no open task.
// A slug already listed is not judged again, but a new script must have `holds_landings` while any is listed.
// Every strip and rewrite of depends_on treats `holds` alike, bar the moves a raddle filing and a merge make.
// A merge names the upserted entry in place of each removed open task, once, a running action's hold included.
// It is refused when the hold of an action the merge leaves would end so:
// when the upserted entry is no open task, or is a front task.
// In the cycle check a held open task waits for the action, and nothing else reads that edge, so no task's start waits.
// A replay refuses the removal of an entry that an action on origin's board still holds.
package boardengine
