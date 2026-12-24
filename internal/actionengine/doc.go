// Package actionengine runs the script of a board action in the prime and settles the action by how that run ended.
//
// A run has two sides, and they share only the run's directory in the hub's scratch tree.
//
// The Runner is the side of the detached process that lives as long as the run.
// It claims the run and takes the land lock and then the parent lock of the prime's branch.
// It brings the prime level with origin, runs the script and records the outcome.
// It holds both locks until the outcome is recorded, so no landing moves the prime while the script runs.
// The run record is the only state it writes: it writes no board and sends no mail.
//
// The Keeper is the side of the one process that starts and settles the hub's actions.
// It starts the action released first among the ready ones, and never two at once.
// It starts none while a front task is open in the prime or an adopt hold stands.
// It settles the running action from the run record:
//
//   - A recorded outcome settles the action, whether or not the runner still lives.
//   - A runner that is gone, or that never claimed its run, settles it as failed.
//     What is left of the script is ended first.
//   - A run started on another machine settles as failed, since its record is not here.
//
// Nothing here starts a failed run again.
// An action goes back among the released ones only when its script never started.
package actionengine
