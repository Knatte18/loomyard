// doc.go carries the package godoc for raddleparser.

// Package raddleparser is the sole parser of the raddle proposal, `_lym/raddle/proposal.yaml`.
// The format is the one `contracts/specs/raddle-proposal-spec.md` pins;
// the package is also the sole home of the checks that judge the proposal.
// It imports the standard library and internal/discussionparser only;
// the Sketch's decision record is read through internal/discussionparser alone.
//
// Parse refuses an unknown key.
// Hash is the approval hash, the hex SHA-256 of the file's bytes.
//
// Check is pure.
// It judges a Proposal against the decision record's bytes and a BoardContext the caller builds.
// It returns one Finding per broken rule of the spec.
// The board's slug rules reach it as a function in the BoardContext,
// so a slug the board would refuse fails before approval.
// Check refuses a part's `pattern_clusters` mapping the filing could not write.
// An Open risks bullet the proposal lists under `settled_risks` needs no part to carry it.
// Check refuses such an entry while a task the bullet names in backticks is open on the board.
// The BoardContext names the paths each board entry's work changes.
// Check refuses a part that shares a package with an open task it has no depends_on path to.
// A depends_on on another hub's entry is judged by a function in the BoardContext.
// Check also refuses a part whose cost line misstates the sum of its package sizes, and a darn part past the darn cut.
// Every part takes the BoardContext's Sketch profile;
// an arras part may take its boundary profile instead when its cost line names the boundary its change crosses.
// An arras part's cost line states why it cannot be cut into at most four chained darn parts.
// It refuses a proposal cost line that misstates the run count, one run per part,
// and a split past the parts bound that states no reason.
// RecheckBoard is the second look at the board at approval and at filing.
package raddleparser
