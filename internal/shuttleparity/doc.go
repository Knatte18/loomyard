// Package shuttleparity compares what each engine gives a launched session, seat by seat.
// It reports every compared item the Codex launch manifest lacks of Claude's.
//
// A manifest-only launch runs no hook and no Codex,
// so the manifest lists the configured sandbox mode and each plugin context as unrun.
// A spec an engine cannot start is compared like any other.
//
// The seat catalog lists every production seat table builder with the functions that hold its table and seat literals.
// A run's own inputs are stand-ins, written under a directory the caller removes.
// The catalog covers the tables built from code.
// A recipe row whose seats an operator writes in config holds none in code.
package shuttleparity
