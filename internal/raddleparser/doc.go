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
// The BoardContext also lists the work outside the proposal that changes packages, such as runs in flight.
// Check refuses a part that shares a package with such work, unless a depends_on path orders the two.
// A part's `edges_left_out` entry that says why the two need no order also lets the part pass.
// Check refuses a part's `pattern_clusters` mapping the filing could not write.
// An Open risks bullet the proposal lists under `settled_risks` needs no part to carry it.
// Check refuses such an entry while a task the bullet names in backticks is open on the board.
// RecheckBoard is the second look at the board at approval and at filing.
package raddleparser
