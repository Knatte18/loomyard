// importance.go decides which events are important: the ones the operator's digest keeps.
// It also words the report flush's event, which names the ids of the batched events the flush reported.

package hubevents

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
)

// importantKinds are the kinds whose every event is important:
// a knock-off posted to the operator, a landing, a run's start on its release, a refused release,
// and the start and the settling of a board action's script.
// A refused release is among them since it explains a farm that takes no run of the hub.
var importantKinds = []string{KindKnockOff, KindLanding, KindRunStart, KindReleaseRefused, KindActionStart, KindActionSettle}

// routineKinds are the kinds whose events are never important, whoever made them:
// chases, run notices, report mails, Slack posts, config changes, replay losses and the intake agent's start and end.
var routineKinds = []string{
	KindChase, KindRunNotice, KindReportFlush, KindSlackPost, KindConfigChange, KindReplayLost, KindIntakeStart, KindIntakeConclusion,
}

// decidingCallers are the caller labels of the actors whose calls are important:
// the operator, the orch, and the arbiter, tackler, piecer and triage agent that take calls on their own.
var decidingCallers = []string{
	agentname.CallerOperator, agentname.RoleOrch, agentname.RoleArbiter, agentname.RoleTackler, agentname.RolePiecer,
	agentname.RoleTriage,
}

// Important reports whether event belongs in the operator's digest of what happened and who decided it.
// A stop or action lym or a cold agent settled alone is important, whatever its kind.
// So is every knock-off, landing, run's start on its release, refused release,
// and start or settling of a board action's script.
// Otherwise a chase, run notice, report mail, Slack post, config change, replay loss
// or intake agent's start or end is never important.
// An event of any other kind is important when its actor is a deciding caller:
// the operator, the orch, an arbiter, a tackler, a piecer or a triage agent.
// Such kinds include a settled stop, a triage, a board write, an intake import or close, and a refused replay.
// A board squash attempt and an archive tag expiry attempt are also such kinds.
// The event of such a kind that a lym program or a run's own agent made is routine.
// A mechanical restep by lym's rules and a triage mail are examples.
func Important(event Event) bool {
	switch {
	case event.Class == ClassLymSettle:
		return true
	case slices.Contains(importantKinds, event.Kind):
		return true
	case slices.Contains(routineKinds, event.Kind):
		return false
	}
	return slices.Contains(decidingCallers, callerOf(event.Actor))
}

// callerOf returns the caller label of actor: its role, a numbered role's base, or `operator` for none.
// A bare role such as `arbiter` reads as itself.
func callerOf(actor string) string {
	label := agentname.CallerLabel(actor)
	for _, base := range decidingCallers {
		if agentname.MatchesRole(label, base) {
			return base
		}
	}
	return label
}

// reportFlushIDsLead opens the part of a report flush's what that names the reported ids.
const reportFlushIDsLead = ": "

// reportFlushIDsJoin separates two ids in that part.
const reportFlushIDsJoin = ", "

// ReportFlushWhat words the what of a report flush's event: the count of batched events it reported, then their ids.
func ReportFlushWhat(ids []string) string {
	return fmt.Sprintf("reported %d batched events to the orch%s%s", len(ids), reportFlushIDsLead, strings.Join(ids, reportFlushIDsJoin))
}

// ReportFlushIDs returns the ids of the batched events the report flush event reported, in the order it names them.
// It returns none for an event of any other kind, and for a flush event an older binary wrote, which named no ids.
func ReportFlushIDs(event Event) []string {
	if event.Kind != KindReportFlush {
		return nil
	}
	_, named, found := strings.Cut(event.What, reportFlushIDsLead)
	if !found {
		return nil
	}
	var ids []string
	for _, id := range strings.Split(named, reportFlushIDsJoin) {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}
