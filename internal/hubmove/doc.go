// Package hubmove moves a stopped hub's folder into another parent folder and mends what named the old place.
//
// Move checks the hub, renames its folder and runs the mending steps in order.
// A refusal leaves everything as it was and names its way forward.
// A call with the arguments of an earlier one moves nothing when the hub already stands in the new place:
// it runs the mending steps alone, so it finishes a call that was cut off and mends a hub moved by hand.
// Each step acts only on what still names the old place, so a further call changes nothing.
//
// The last step mends the git link of the Bolt checkout, and it runs only when nothing before it failed.
// A thing a step could only name as left, such as a build folder, does not hold the last step back.
// A link of git or lym that was left does hold it back.
//
// Before the first step, Move records the folders the hub stood in, unless it finds the hub whole where it stands.
// It deletes the record once the last step ran.
// The hub is not mended while the Bolt link names the old place or the record stands.
// Until then lym refuses to bring up the hub's worktrees.
// While the link names the old place, lym also refuses a move on to a third place.
// A later call mends what names any recorded folder, so it mends a hub that was moved by hand after a cut-off move.
//
// Steps is the one list of mending steps.
// State that names the hub's path, and that lym reads again after a start, is mended by one of them.
// The package that owns a record rewrites it, and a step only calls that package.
// History keeps the old path: logs, gate records, transcripts, prompts, reports and the records of finished steps.
// A cache that is only missed under the new path is left too, such as an account reservation of the last hours.
// The settings files of Claude Code are the operator's, so they are named and never written.
// So is a tent camp that a hub moved by hand left at the old path, since only the operator stops a camp.
// So is a build folder that works only in the old place, since it may hold what no lock file makes again.
// The language table describes those folders; a build folder it does not describe is not looked for.
//
// A hub keeps its folder name when it moves, since the name of its prime worktree is read from it.
//
// The locks and records of a worktree are read in its records sibling.
// The links to them from the code worktree dangle once a hub was moved by hand.
package hubmove
