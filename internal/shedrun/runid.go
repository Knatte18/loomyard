// runid.go declares the run-id vocabulary shedrun owns: the default literal "self",
// single-segment validation for any run-id joined onto a path,
// and the reservation check that applies only where a run-id derives from a Board slug.

package shedrun

import (
	"fmt"
	"path/filepath"
	"strings"
)

// SelfRunID is the literal default run-id, meaning "this worktree's own primary run".
// It is an alias for the worktree's slug that ResolveRunID alone interprets: a run's directory
// is named by the slug.
// It is always a legal address, and is reserved only as a run-id derived from a Board slug.
const SelfRunID = "self"

// ValidateRunID reports whether runID is a legal single path segment to join onto a run-directory anchor.
// A legal run-id is a non-empty string with no forward or backward slash,
// is neither "." nor "..", and is returned unchanged by filepath.Base.
// SelfRunID is legal, so the default run-id stays addressable.
// Pass a run-id to this package's path constructors only after it has passed this check.
func ValidateRunID(runID string) error {
	if runID == "" {
		return fmt.Errorf("shedrun: run-id must not be empty")
	}
	if strings.ContainsAny(runID, "/\\") {
		return fmt.Errorf("shedrun: run-id %q must not contain a path separator", runID)
	}
	if runID == "." || runID == ".." {
		return fmt.Errorf("shedrun: run-id %q is not a valid single path segment", runID)
	}
	if filepath.Base(runID) != runID {
		return fmt.Errorf("shedrun: run-id %q is not a valid single path segment", runID)
	}
	return nil
}

// IsReserved reports whether runID collides with a meaning shedrun itself already assigns, rather
// than being a legal choice for a Board slug to seed a run under.
// Use it only where a run-id derives from a Board slug: a task slugged "self" would collide with
// SelfRunID's default meaning.
// Never use it on an addressing path, where SelfRunID is always legal: use ValidateRunID there instead.
func IsReserved(runID string) bool {
	return runID == SelfRunID
}
