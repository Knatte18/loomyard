// Package tentdoor decides which lym commands an agent in a tent may have run outside it, and on what arguments.
//
// A tent confines an agent to its own worktree, and some lym commands must reach further:
// they write the hub's board or lym's records of a run, start a gate's tents, read tmux or origin, or call GitHub.
// Rows is the one list of them, each with the roles that may use it and the flags and arguments it takes.
// A command, a flag or a role that is not on it is refused, and each refusal names its way forward.
//
// # The two sides
//
// Inside the tent, Leaving tells whether a command is on the list, and returns the words and the input it goes out with.
// Every other command runs in the tent, so an agent writes the same command as outside one.
// Outside, Judge decides over the words that arrive, whoever sent them, and returns the ones to run.
// What runs is written out anew from what was judged, so no word is read in two ways.
//
// # What is judged
//
// The caller is a Caller the outside has made out, never anything the call says.
//   - A path must lie in the caller's own code or records worktree once its links are followed.
//     An orch works over the runs of its hub, so its paths may lie anywhere in the hub's folder.
//   - The slug of a worktree must be the caller's own, unless the caller is an orch.
//     Which runs an orch may steer is for the command itself to check, as it does outside a tent.
//   - An agent writes the board's notes and the entry of its own task, and no other task's or project's.
//     An orch and the helpers that keep the board write any entry.
//     The board's own guards hold beside that.
//   - A flag may be an orch's alone, or no caller's.
//   - A command never gets the name of a file to read: inside the tent the file becomes the call's input.
//     A command that takes no input gets an empty one.
//   - A command that builds or runs what an agent wrote is refused while the hub's gates run outside tents,
//     since the door would then lead that code out.
//
// # Kept in the tent on purpose
//
//   - Board reads, `lym quarry`, `lym creel` and the lints and checks of a run's records work inside.
//   - The hooks of a session that write in its own run folder alone work inside.
//   - `lym claude statusline` writes the account usage of the whole machine.
//     The account and the stamp file it names come from the session's start,
//     and nothing outside can tell whether a call names its own.
//   - `lym shuttle run`, `lym config` and every push by hand are no agent's in a tent, an orch's included.
//     A config write can name a command that lym then runs outside every tent,
//     and the arguments of a push can name a program for git to run.
//     The operator does both for an orch in a tent.
//   - `lym board approve-goal` is the operator's word, and every lym session is refused it.
//   - The verbs of runs, beams and hubs that the list does not hold are refused as every unlisted command is.
//
// # Bounds
//
// The runs that an orch starts are confined by the hub's own switches and not by the orch's tent:
// an agent whose kind `tent.agents` does not name starts outside one.
// A link that changes between the judging of a path and its use is not noticed.
// A command on the list runs with all the rights of the user, so a new row needs the care of a new door.
package tentdoor
