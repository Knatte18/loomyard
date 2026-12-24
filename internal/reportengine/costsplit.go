// costsplit.go splits a cost report's window spend by role, by model and by the two together.
// Each landed run's session records are cut into parts, each under one role and one model.
// A session's listed forks give parts under their own roles.

package reportengine

import (
	"fmt"
	"sort"

	"github.com/Knatte18/loomyard/internal/shedrun"
)

// CostShare is the spend of one role, one model or one role and model pair over a cost report's landed runs.
// Runs counts the runs holding a session of the group, whether or not its cost is known.
// CostUSD totals the known costs of the group's parts,
// and MeanUSD is CostUSD over Runs.
// Share is CostUSD over the window's known spend, nil when the window holds no known spend.
// UnpricedSessions counts the sessions whose part in the group has unknown cost;
// such a part adds nothing to CostUSD.
type CostShare struct {
	Role             string   `json:"role,omitempty"`
	Model            string   `json:"model,omitempty"`
	Runs             int      `json:"runs"`
	CostUSD          float64  `json:"cost_usd"`
	Share            *float64 `json:"share"`
	MeanUSD          float64  `json:"mean_usd"`
	UnpricedSessions int      `json:"unpriced_sessions"`
}

// costShareKey names a group of a split;
// the field a split does not group by stays empty.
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

// sessionPart is the share of one session that one role spent on one model.
// costUSD is nil when that share's cost is unknown.
type sessionPart struct {
	role    string
	model   string
	costUSD *float64
}

// forkTake is what a session's forks spent on one model: their tokens and their cost.
// unpriced is true once any of them has an unknown cost on the model.
type forkTake struct {
	tokens   int64
	costUSD  float64
	unpriced bool
}

// sessionParts returns the parts of session, each under one role and one model.
// Each fork gives one part per model it ran on, under the fork's role.
// The session's own role gets, per model, what the forks did not use;
// a model only its forks ran on gives the session's role no part.
// That part's cost is unknown when the model's cost, or any fork's cost on that model, is unknown.
// A session without forks gives one part per model it ran on, under its own role.
func sessionParts(session shedrun.SessionUsageRecord) []sessionPart {
	var parts []sessionPart
	taken := map[string]*forkTake{}
	for _, fork := range session.Forks {
		for _, model := range forkModels(fork) {
			parts = append(parts, sessionPart{role: fork.Role, model: model.Model, costUSD: model.CostUSD})
			take := taken[model.Model]
			if take == nil {
				take = &forkTake{}
				taken[model.Model] = take
			}
			take.tokens += tokensOf(model)
			if model.CostUSD == nil {
				take.unpriced = true
			} else {
				take.costUSD += *model.CostUSD
			}
		}
	}
	for _, model := range sessionModels(session) {
		part := sessionPart{role: session.Role, model: model.Model, costUSD: model.CostUSD}
		if take := taken[model.Model]; take != nil {
			if take.tokens == tokensOf(model) {
				continue
			}
			part.costUSD = nil
			if model.CostUSD != nil && !take.unpriced {
				left := *model.CostUSD - take.costUSD
				part.costUSD = &left
			}
		}
		parts = append(parts, part)
	}
	return parts
}

// sessionModels returns the per-model usage of session, forks included:
// its models list, or else one entry of its own model, counts and cost.
// A token count the record leaves unknown reads as zero.
func sessionModels(session shedrun.SessionUsageRecord) []shedrun.ModelUsage {
	if len(session.Models) > 0 {
		return session.Models
	}
	count := func(n *int64) int64 {
		if n == nil {
			return 0
		}
		return *n
	}
	return []shedrun.ModelUsage{{
		Model:            session.Model,
		InputTokens:      count(session.InputTokens),
		CacheWriteTokens: count(session.CacheWriteTokens),
		CacheReadTokens:  count(session.CacheReadTokens),
		OutputTokens:     count(session.OutputTokens),
		CostUSD:          session.CostUSD,
	}}
}

// forkModels returns the per-model usage of fork:
// its models list, or else one entry of its own model, counts and cost.
func forkModels(fork shedrun.ForkUsage) []shedrun.ModelUsage {
	if len(fork.Models) > 0 {
		return fork.Models
	}
	return []shedrun.ModelUsage{{
		Model:            fork.Model,
		InputTokens:      fork.InputTokens,
		CacheWriteTokens: fork.CacheWriteTokens,
		CacheReadTokens:  fork.CacheReadTokens,
		OutputTokens:     fork.OutputTokens,
		CostUSD:          fork.CostUSD,
	}}
}

// tokensOf returns the sum of usage's four token counts.
func tokensOf(usage shedrun.ModelUsage) int64 {
	return usage.InputTokens + usage.CacheWriteTokens + usage.CacheReadTokens + usage.OutputTokens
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
				tallyOf(s.byRole, costShareKey{role: part.role}),
				tallyOf(s.byModel, costShareKey{model: part.model}),
				tallyOf(s.byRoleModel, costShareKey{role: part.role, model: part.model}),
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

// unpricedModelWarnings returns one line per share of byModel that holds sessions of unknown cost, in byModel's order.
// Each line names the model and its number of such sessions.
// It returns an empty list, never nil, when every session is priced.
func unpricedModelWarnings(byModel []CostShare) []string {
	warnings := []string{}
	for _, share := range byModel {
		if share.UnpricedSessions == 0 {
			continue
		}
		model := share.Model
		if model == "" {
			model = "(none recorded)"
		}
		warnings = append(warnings, fmt.Sprintf("model %s: sessions of unknown cost, left out of the dollar figures: %d; the price table lacks the model, its engine prices no message or a transcript was not read", model, share.UnpricedSessions))
	}
	return warnings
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
