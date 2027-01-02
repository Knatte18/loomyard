// upsertpayload.go names the keys a task payload may carry and refuses a payload that carries one it may not.

package boardengine

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
)

// Retired entry keys, which a payload may no longer name.
const (
	legacyPullRequestKey  = "pull_request"
	legacyNotifyOnLandKey = "notify_on_land"
)

// UpsertPayloadKeys returns the keys a task payload carries on every upsert path:
// the required keys and the optional ones.
// "id", "handle" and "former_handles" are written by the board and never accepted; "phase" and "group" are retired.
// "owner_machine" is accepted only as the entry's effective owner, a no-op, and "beam" only as the entry's stored flag.
// "front", "on_land" and "discussed" are accepted only as the entry's stored values, as "beam" is.
// "beam_color" and "root_driven" are output only, for the owner setter: naming either is refused as an unknown field.
// "goal_need" is accepted on a note alone: whether the goal above it is reached without its work, "" clearing it.
// "record_body_sha256" is output only in the same way: a write that stores the entry's decision record stamps it.
// "released" is output only too: a write that releases a task stamps it, and `lym board queue` moves it.
// "ahead_of" is output only as well: only SetAheadOf writes it, and an upsert naming it is refused as an unknown field.
// "outsider_text" is output only too: a merge and a recurring filing carry it over from an entry that holds it.
// "filed_by" is output only as well: the write that adds a note from one of the hub's own run agents stamps it.
// "parked", "motif_reason", "budget" and "end_pull_request" are accepted, and which sessions may change each is limited.
// "triage_skip" is accepted from any session: a note's reason the triage with auto on leaves it out, "" clearing it.
// "recur" is accepted on a note alone: the period or interval it files a task or sends its mail by, "" clearing it.
// "recur_at" is accepted beside a period: the day and clock time it acts at, "" acting at the first check of a period.
// "recur_kind" and "recur_to" are accepted beside "recur": whether it files a task or sends mail, and whom it mails.
// The other "recur_" keys and "chore" are output only as well: the board stamps them.
// "script" and "holds" are accepted on an action alone:
// the name of the script it runs, and the tasks that land only once it is done.
// "operator_release" and "operator_release_commit" are output only as well:
// the operator's release of an action stamps them.
// So are the "action_" keys, the facts of an action's last run and its count of runner deaths,
// and the other "goal_" keys, those of an approved goal.
// "followup_off" is accepted on a task and a note: true has the task's release file no follow-up note.
// The other "followup" keys are output only as well: the board stamps them.
// "dossiers" is accepted on every entry but an action: the slugs of the dossiers it came from.
// "lean_quotes" is accepted beside a profile: the quotes from the body that a write onto the profile lean must give.
func UpsertPayloadKeys() (required, optional []string) {
	return []string{"slug"}, []string{"title", "brief", "body", "depends_on", TouchesKey, "isolated", "status", "kind", "labels", "recipe", "priority", "short_name", "issues", "created", "revised", "run_settings", "profile", LeanQuotesKey, "account", "owner_machine", "project", "order", "lane", "beam", "front", onLandKey, "discussed", parkedKey, TriageSkipKey, MotifReasonKey, recurKey, recurAtKey, recurKindKey, recurToKey, OriginBranchKey, ReviewPullRequestKey, scriptKey, holdsKey, budgetKey, endPullRequestKey, evaluationKey, goalNeedKey, followupOffKey, DossiersKey}
}

// upsertAllowedKeys is the set of field names every upsert path accepts.
var upsertAllowedKeys = func() map[string]bool {
	required, optional := UpsertPayloadKeys()
	allowed := map[string]bool{}
	for _, key := range append(required, optional...) {
		allowed[key] = true
	}
	return allowed
}()

// validateUpsertFields returns an error for a field name that no upsert path accepts.
// For a few retired or board-assigned field names, the error adds a hint.
func validateUpsertFields(fields map[string]any) error {
	for k := range fields {
		if !upsertAllowedKeys[k] {
			if k == "phase" {
				return fmt.Errorf("unknown field: %q (did you mean \"status\"?)", k)
			}
			if k == "deferred" {
				return fmt.Errorf("unknown field: %q (deferred is retired; use \"kind\": \"note\" for someday work)", k)
			}
			if k == "tier" {
				return fmt.Errorf("unknown field: %q (tier is retired; use \"kind\")", k)
			}
			if k == "type" {
				return fmt.Errorf("unknown field: %q (type is retired; use \"labels\")", k)
			}
			if k == "handle" {
				return fmt.Errorf("unknown field: %q (the board assigns an entry's handle; drop it from the payload)", k)
			}
			if k == legacyPullRequestKey {
				return fmt.Errorf("unknown field: %q (%s moved to run_settings: set \"run_settings\": {%q: {%q: \"<%s>\"}})",
					k, k, beamsetting.Module, beamsetting.PullRequestKey, strings.Join(beamsetting.PullRequestValues(), "|"))
			}
			if k == legacyNotifyOnLandKey {
				return fmt.Errorf("unknown field: %q (%s moved to run_settings: set \"run_settings\": {%q: {%q: %q}})",
					k, k, beamsetting.Module, beamsetting.LandNoticeKey, beamsetting.LandNoticeOn)
			}
			return fmt.Errorf("unknown field: %q", k)
		}
	}
	return nil
}

// checkNotePayload refuses fields that give a goal mark to an entry that is no note once written as incoming,
// or a chore's filing time, kind or receiver to one that has no recur.
func checkNotePayload(fields map[string]any, incoming Task) error {
	for _, key := range []string{recurAtKey, recurKindKey, recurToKey} {
		if value, _ := fields[key].(string); value != "" && incoming.Recur == "" {
			return fmt.Errorf("%s %q has %s and no %s, and only a note with %s is a chore; way forward: set %s to %s in the same write, or drop the %s field",
				incoming.Kind, incoming.Slug, key, recurKey, recurKey, recurKey, recurForms, key)
		}
	}
	if mark, _ := fields[goalNeedKey].(string); mark != "" && incoming.Kind != KindNote {
		return fmt.Errorf("%s %q has %s, and only a note carries it; way forward: drop the %s field",
			incoming.Kind, incoming.Slug, goalNeedKey, goalNeedKey)
	}
	return nil
}
