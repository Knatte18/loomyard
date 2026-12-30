// doc.go carries the package godoc for raddleparser.

// Package raddleparser is the sole parser of the raddle proposal, `_lym/raddle/agent/proposal.yaml`,
// and the sole home of the checks that judge it.
// The format is the one `contracts/specs/raddle-proposal-spec.md` pins.
// The package decodes a proposal, computes its approval hash,
// checks it against the Sketch's decision record and the board,
// and takes a second look at the board at approval and at filing.
// The checks are pure, and the caller builds what they read of the board.
// It imports only the standard library and the parser of decision records,
// and reads the Sketch's decision record through that parser alone.
package raddleparser
