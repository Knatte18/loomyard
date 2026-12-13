// costsplit.go splits a cost report's window spend by session role, by model and by the two together.
// Each landed run's session records are cut into priced parts, one per model a session ran on.

package reportengine

import (
	"sort"

	"github.com/Knatte18/loomyard/internal/shedrun"
)

// CostShare is the spend of one role, one model or one role and model pair over a cost report's landed runs.
// Runs counts the runs holding a session of the group, whether or not its cost is known.
// CostUSD sums the group's known session costs, and MeanUSD is that sum over Runs.
// Share is CostUSD over the window's known spend, nil when the window holds no known spend.
// UnpricedSessions counts the sessions whose part in the group has unknown cost; such a part adds nothing to CostUSD.
type CostShare struct {
	Role             string   `json:"role,omitempty"`
	Model            string   `json:"model,omitempty"`
	Runs             int      `json:"runs"`
	CostUSD          float64  `json:"cost_usd"`
	Share            *float64 `json:"share"`
	MeanUSD          float64  `json:"mean_usd"`
	UnpricedSessions int      `json:"unpriced_sessions"`
}

// costShareKey names a group of a split; the field a split does not group by stays empty.
type costShareKey struct {
	role  string
	model string
}

// costShareTally accumulates one group's runs, known cost and unpriced sessions.
type costShareTally struct {
	runs             int
	costUSD          float64
	unpricedSessions int
}

// costSplit accumulates the three splits of a cost report and the window's known spend.
type costSplit struct {
	byRole      map[costShareKey]*costShareTally
	byModel     map[costShareKey]*costShareTally
	byRoleModel map[costShareKey]*costShareTally
	totalUSD    float64
}

// newCostSplit returns an empty costSplit.
func newCostSplit() *costSplit {
	return &costSplit{
		byRole:      map[costShareKey]*costShareTally{},
		byModel:     map[costShareKey]*costShareTally{},
		byRoleModel: map[costShareKey]*costShareTally{},
	}
}

// sessionPart is the share of one session that ran on one model.
// costUSD is nil when that share's cost is unknown.
type sessionPart struct {
	model   string
	costUSD *float64
}

// sessionParts cuts session into one part per model it ran on.
// A session that ran on more than one model gives one part per entry of its models list, each with that model's cost;
// any other session is one part of its own model and cost.
func sessionParts(session shedrun.SessionUsageRecord) []sessionPart {
	if len(session.Models) == 0 {
		return []sessionPart{{model: session.Model, costUSD: session.CostUSD}}
	}
	parts := make([]sessionPart, len(session.Models))
	for i, model := range session.Models {
		parts[i] = sessionPart{model: model.Model, costUSD: model.CostUSD}
	}
	return parts
}

// addRun adds one landed run's sessions to every split.
// A group counts the run once however many of its sessions it holds.
// It counts a session as unpriced once however many of its parts are unpriced.
func (s *costSplit) addRun(sessions []shedrun.SessionUsageRecord) {
	runGroups := map[*costShareTally]bool{}
	for _, session := range sessions {
		unpricedGroups := map[*costShareTally]bool{}
		for _, part := range sessionParts(session) {
			groups := []*costShareTally{
				tallyOf(s.byRole, costShareKey{role: session.Role}),
				tallyOf(s.byModel, costShareKey{model: part.model}),
				tallyOf(s.byRoleModel, costShareKey{role: session.Role, model: part.model}),
			}
			for _, group := range groups {
				runGroups[group] = true
				if part.costUSD == nil {
					unpricedGroups[group] = true
					continue
				}
				group.costUSD += *part.costUSD
			}
			if part.costUSD != nil {
				s.totalUSD += *part.costUSD
			}
		}
		for group := range unpricedGroups {
			group.unpricedSessions++
		}
	}
	for group := range runGroups {
		group.runs++
	}
}

// tallyOf returns the tally of key in tallies, adding an empty one when absent.
func tallyOf(tallies map[costShareKey]*costShareTally, key costShareKey) *costShareTally {
	tally := tallies[key]
	if tally == nil {
		tally = &costShareTally{}
		tallies[key] = tally
	}
	return tally
}

// shares returns the groups of tallies as CostShares over the window's known spend.
// They come highest cost first and, among equal costs, by role and then model.
func (s *costSplit) shares(tallies map[costShareKey]*costShareTally) []CostShare {
	shares := make([]CostShare, 0, len(tallies))
	for key, tally := range tallies {
		share := CostShare{
			Role:             key.role,
			Model:            key.model,
			Runs:             tally.runs,
			CostUSD:          tally.costUSD,
			MeanUSD:          tally.costUSD / float64(tally.runs),
			UnpricedSessions: tally.unpricedSessions,
		}
		if s.totalUSD > 0 {
			fraction := tally.costUSD / s.totalUSD
			share.Share = &fraction
		}
		shares = append(shares, share)
	}
	sort.Slice(shares, func(i, j int) bool {
		a, b := shares[i], shares[j]
		if a.CostUSD != b.CostUSD {
			return a.CostUSD > b.CostUSD
		}
		if a.Role != b.Role {
			return a.Role < b.Role
		}
		return a.Model < b.Model
	})
	return shares
}
