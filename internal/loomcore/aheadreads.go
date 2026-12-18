// aheadreads.go decides what the plan-ahead wiring makes of the board, status and snapshot reads it takes.

package loomcore

import (
	"encoding/json"
	"slices"
	"strings"
)

// HistoryEntryFact is one entry of a run's status history, as the stuck count reads it.
type HistoryEntryFact struct {
	// Producer is the row that made the entry.
	Producer string
	// Stuck reports whether the entry's outcome is stuck.
	Stuck bool
	// Repeats is how many further identical entries the history folded into this one.
	Repeats int
}

// StuckCount returns how many times row ended stuck in history.
// An entry folded from repeats counts each fold, and an entry of another row or another outcome counts nothing.
func StuckCount(history []HistoryEntryFact, row string) int {
	stucks := 0
	for _, entry := range history {
		if entry.Producer == row && entry.Stuck {
			stucks += 1 + entry.Repeats
		}
	}
	return stucks
}

// LandingsOf returns the landing commits of exactly the dependencies in slugs, keyed by slug.
// A slug the landings lack maps to no commits, so every wanted slug has a key.
func LandingsOf(landings map[string][]string, slugs []string) map[string][]string {
	wanted := make(map[string][]string, len(slugs))
	for _, slug := range slugs {
		wanted[slug] = landings[slug]
	}
	return wanted
}

// TopLevelPlanFiles returns the files directly under the plan directory planRel, keyed by name.
// A file in a nested directory and a file outside the plan directory are left out.
// files is keyed by slash-separated path.
func TopLevelPlanFiles(files map[string][]byte, planRel string) map[string][]byte {
	plan := map[string][]byte{}
	for rel, data := range files {
		if name, inPlan := strings.CutPrefix(rel, planRel+"/"); inPlan && !strings.Contains(name, "/") {
			plan[name] = data
		}
	}
	return plan
}

// DependencyStanding is a dependency of a run, with whether it has landed.
type DependencyStanding struct {
	// Slug names the dependency.
	Slug string
	// Landed reports whether the board no longer counts the dependency as pending.
	Landed bool
}

// StandDependencies returns each of dependsOn with whether it has landed, in the entry's order.
// A dependency the board does not list among pending has landed.
func StandDependencies(dependsOn, pending []string) []DependencyStanding {
	standings := make([]DependencyStanding, 0, len(dependsOn))
	for _, slug := range dependsOn {
		standings = append(standings, DependencyStanding{Slug: slug, Landed: !slices.Contains(pending, slug)})
	}
	return standings
}

// PlannedCandidate reports whether a pending dependency may count as planned, before its recipe's rows are consulted.
// It must be a task, carry no plan-ahead mark of its own, and show a producer in its run status.
func PlannedCandidate(isTask, hasAheadOf, hasRunProducer bool) bool {
	return isTask && !hasAheadOf && hasRunProducer
}

// VerbRefusalText returns the refusal text a verb printed as output.
// A verb prints its refusal as a JSON object with an "error" field.
// Output that does not decode, or that carries no such text, is returned trimmed as it stands.
func VerbRefusalText(output string) string {
	var refusal struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(output), &refusal); err != nil || refusal.Error == "" {
		return strings.TrimSpace(output)
	}
	return refusal.Error
}
