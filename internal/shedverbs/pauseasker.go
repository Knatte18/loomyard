// pauseasker.go tells whether a trial or an orch asked for a pause, and whether a given orch already knows of it.
// It reads the pause's caller label, or the pause reason that carries it.

package shedverbs

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
)

// trialAsker is the caller label of a pause a trial run asked for.
const trialAsker = "trial"

// AsksForOwnPause reports whether label names a trial or an orch, by its bare role or its full strand name.
// Such a caller waits for the pause it asked for.
func AsksForOwnPause(label string) bool {
	return label == trialAsker || label == agentname.RoleOrch || namesOrchStrand(label)
}

// PauseWithheldFrom reports whether the pause with the caller label label goes untold to the orch receiver.
// It does when a trial asked for it, or when that orch itself did.
// The argument receiver is the orch's full strand name.
// An empty receiver is an orch that is not known, which only a trial's pause is withheld from.
func PauseWithheldFrom(label, receiver string) bool {
	return label == trialAsker || label == receiver && namesOrchStrand(label)
}

// PausedAsAsked reports whether reason, a paused run's pause reason, names a pause withheld from the orch receiver.
// PauseWithheldFrom judges the caller label the reason carries.
// A reason with no caller label names no one.
func PausedAsAsked(reason, receiver string) bool {
	if label, found := strings.CutPrefix(reason, "pause requested by "); found {
		return PauseWithheldFrom(label, receiver)
	}
	if !IsConditionReason(reason) {
		return false
	}
	_, label, found := strings.Cut(reason, ", as requested by ")
	return found && PauseWithheldFrom(label, receiver)
}

// namesOrchStrand reports whether label is the full strand name of an orch.
func namesOrchStrand(label string) bool {
	name, err := agentname.Parse(label)
	return err == nil && agentname.MatchesRole(name.Role, agentname.RoleOrch)
}
