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
// Check refuses an Acceptance criteria or Open risks bullet that the record parser reads only in part.
// Check also refuses a part whose cost line does not state its size, the sum of its packages' sizes,
// and a darn part past 2,000 changed lines.
// Outside filing, Check also refuses a depends_on on a task that has landed,
// and a part that overlaps open work without depending on it or listing it in `edges_left_out`.
// Open work is an open task whose BoardEntry Packages share a package with the part,
// or a run in InFlight that changed a file directly in one.
// RecheckBoard is the second look at the board at approval and at filing.
package raddleparser
