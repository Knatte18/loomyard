// actionentry.go holds what an action entry is: the fields it carries, its statuses and the front tasks it waits for.

package boardengine

import (
	"fmt"
	"strings"
)

// The board.json keys of the script and the operator release of an entry.
const (
	scriptKey                = "script"
	operatorReleaseKey       = "operator_release"
	operatorReleaseCommitKey = "operator_release_commit"
)

// The statuses of an action beside draft, done and the empty status of a released one.
const (
	// StatusRunning is the status of an action from the start of its script until its run is settled.
	StatusRunning = "running"
	// StatusFailed is the status of an action whose script ended without success,
	// or whose script the hub's config no longer names.
	StatusFailed = "failed"
)

// ActionStatusText returns the plain word for the status of an action: the status itself, or `released` for an empty one.
func ActionStatusText(status *string) string {
	if IsEmptyStatus(status) {
		return "released"
	}
	return *status
}

// isRunningAction reports whether t is an action whose script has started and whose run is not settled.
func isRunningAction(t Task) bool {
	return t.Kind == KindAction && statusText(t.Status) == StatusRunning
}

// checkActionFields returns nil when t fits its kind, and an error otherwise.
// Only an action names a script or holds landings, and it must name one.
func checkActionFields(t Task) error {
	if t.Kind != KindAction {
		if len(t.Holds) > 0 {
			return fmt.Errorf("%s %q has %s, and only an action holds landings: drop the %s field, or set it on the action the tasks must land after",
				t.Kind, t.Slug, holdsKey, holdsKey)
		}
		if t.Script != "" {
			return fmt.Errorf("%s %q has %s %q, and only an action names a script: drop the %s field, or file the script's run as an entry of its own with \"kind\":\"action\"",
				t.Kind, t.Slug, scriptKey, t.Script, scriptKey)
		}
		return nil
	}
	carried := []struct {
		field   string
		present bool
	}{
		{"project", t.Project != ""},
		{"labels", len(t.Labels) > 0},
		{"recipe", t.Recipe != ""},
		{"profile", t.Profile != ""},
		{LeanQuotesKey, len(t.LeanQuotes) > 0},
		{"account", t.Account != ""},
		{"run_settings", len(t.RunSettings) > 0},
		{TouchesKey, len(t.Touches) > 0},
		{"isolated", t.Isolated},
		{"priority", t.Priority != "" && t.Priority != PriorityNormal},
		{"order", len(t.Order) > 0},
		{"beam", t.Beam},
		{"lane", t.Lane != ""},
		{budgetKey, t.Budget != nil},
		{endPullRequestKey, t.EndPullRequest},
		{evaluationKey, t.Evaluation},
		{followupOffKey, t.FollowupOff},
		{OriginBranchKey, t.OriginBranch != ""},
		{ReviewPullRequestKey, t.ReviewPullRequest != 0},
		{TriageSkipKey, t.TriageSkip != ""},
		{goalNeedKey, t.GoalNeed != ""},
		{MotifReasonKey, t.MotifReason != ""},
		{recurKey, t.Recur != ""},
		{"issues", len(t.Issues) > 0},
		{"short_name", t.ShortName != ""},
		{DossiersKey, len(t.Dossiers) > 0},
	}
	for _, c := range carried {
		if !c.present {
			continue
		}
		wayForward := "drop the " + c.field + " field"
		if c.field == "issues" {
			// A merge fills the issues from the entries it removes, so the payload may hold none to drop.
			wayForward += ", or, in a merge, fold the entry that records the issues into a task or a note instead"
		}
		return fmt.Errorf("action %q has %s, and an action carries only a slug, title, brief, body, %s, depends_on, %s, parked and status: %s",
			t.Slug, c.field, scriptKey, holdsKey, wayForward)
	}
	if strings.TrimSpace(t.Script) == "" {
		return fmt.Errorf("action %q has no %s, and an action runs one script: set %s to a name the hub's action config holds", t.Slug, scriptKey, scriptKey)
	}
	return nil
}

// checkActionKind returns nil when entry slug keeps its kind,
// or neither kind before nor kind now is action, and an error otherwise.
func checkActionKind(slug, before, now string) error {
	if before == now || (before != KindAction && now != KindAction) {
		return nil
	}
	return fmt.Errorf("entry %q is a %s and cannot become a %s, since no entry changes kind to or from action: way forward: file a new entry with \"kind\":%q under a slug of its own",
		slug, before, now, now)
}

// refusePromotion returns nil when entry may be made a task, and an error otherwise.
func refusePromotion(entry Task) error {
	switch entry.Kind {
	case KindProject:
		return fmt.Errorf("entry %q is a project, and a project is never made a task: make it a beam with `lym beam create %s`", entry.Slug, entry.Slug)
	case KindAction:
		return checkActionKind(entry.Slug, KindAction, KindTask)
	}
	return nil
}

// frontWaits returns the open front tasks of the prime, the slugs every action that is not done counts as waiting for.
// A draft front task counts,
// and a done or abandoned one does not.
// It returns none when entries holds no such action.
func frontWaits(entries []Task) []string {
	hasOpenAction := false
	for _, entry := range entries {
		hasOpenAction = hasOpenAction || (entry.Kind == KindAction && !isDone(entry))
	}
	if !hasOpenAction {
		return nil
	}
	var fronts []string
	for _, entry := range entries {
		if entry.Front && !isDone(entry) && statusText(entry.Status) != StatusAbandoned && ParentBeam(entries, entry.Slug) == "" {
			fronts = append(fronts, entry.Slug)
		}
	}
	return fronts
}

// outermostOpenBeam returns the slug of the highest open beam above the entry slug, empty when none stands above it.
// The entry itself is never the answer,
// and a loop among projects cannot make the search run forever.
func outermostOpenBeam(bySlug map[string]Task, slug string) string {
	outermost := ""
	visited := map[string]bool{slug: true}
	current := bySlug[slug]
	for current.Project != "" && !visited[current.Project] {
		project, found := bySlug[current.Project]
		if !found {
			break
		}
		visited[project.Slug] = true
		if project.Beam && !isDone(project) {
			outermost = project.Slug
		}
		current = project
	}
	return outermost
}
