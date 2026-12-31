// Package actionengine runs the script of a board action in the prime and settles the action by how that run ended.
//
// A run has two sides.
//
// The Runner is the side of the detached process that lives as long as the run.
// It runs the script in a prime level with origin, under the land lock and the parent lock of the prime's branch,
// and records the outcome.
// It holds both locks until the outcome is recorded, so no landing moves the prime while the script runs.
// A script must call no lym verb that waits for the land lock or for the parent lock of the prime's branch:
// its own runner holds both, so the call waits until the script's time limit ends it.
// A release that holds for one commit fails the run, with no script started, when the pulled prime stands at another.
// The run record is the only state it writes: it writes no board and sends no mail.
//
// The Keeper is the side of the one process that starts and settles the hub's actions.
// It starts the action released first among the ready ones, and never two at once.
// It starts none while a front task is open in the prime or an adopt hold stands.
// It settles the running action from the run record:
//
//   - A recorded outcome settles the action, whether or not the runner still lives.
//   - A runner that is gone before it recorded the commit its script runs at never started the script.
//     The Keeper records that outcome for it, and the action is released again.
//     The third such run in a row settles it as failed instead.
//     A run that gave way to a pause or a hold neither counts nor ends the row, and a release by hand starts it anew.
//   - A runner that is gone after that, or that never claimed its run, settles it as failed.
//     What is left of the script is ended first.
//   - A stopped run settles as failed, naming who stopped it, unless its script had already succeeded or failed.
//     One whose runner still lives waits for the runner's end.
//   - A run started on another machine settles as failed, since its record is not here.
//   - The success of a script that replaces lym waits until this process runs the installed binary.
//     The board shows the action as done meanwhile, and what waits on the action stays held.
//     It waits no longer than half an hour, and not at all where this process cannot move to that binary by itself.
//     A move that failed or did not come in that time settles the action as done with that failure on it.
//
// Nothing here starts a failed run again.
// An action goes back among the released ones only when its script never started.
//
// Stop ends the runner of an action's run with its script.
// The runner records nothing but the stop once the run is stopped.
// Reports gathers what the orch and the operator are told: the actions that ended and the drafts nobody has released.
// It also gathers the released actions that wait on a project removed before it landed, which never start.
package actionengine
