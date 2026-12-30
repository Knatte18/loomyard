// Package hubmove moves a stopped hub's folder into another parent folder and mends what named the old place.
//
// Move checks the hub, renames its folder and runs the mending steps in order.
// A refusal leaves everything as it was and names its way forward.
// A call with the arguments of an earlier one moves nothing when the hub already stands in the new place:
// it runs the mending steps alone, so it finishes a call that was cut off and mends a hub moved by hand.
// Each step acts only on what still names the old place, so a further call changes nothing.
//
// Steps is the one list of mending steps.
// State that names the hub's path and is not yet mended gets a step of its own there.
//
// A hub keeps its folder name when it moves, since the name of its prime worktree is read from it.
//
// The locks and records of a worktree are read in its records sibling.
// The links to them from the code worktree dangle once a hub was moved by hand.
package hubmove
