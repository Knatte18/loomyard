// costs.go reads a hub's costs for the hub view from the cost report of its prime.
// It keeps each answer for a short while.

package viewcli

import (
	"fmt"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reportcli"
	"github.com/Knatte18/loomyard/internal/reportengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

const (
	// costKeep is how long the answer of a cost read stands before the next panel refresh reads again.
	// The report asks origin for archive tags, may fetch and walks the window's history.
	// A panel's own 5-second refresh would otherwise run it every time.
	costKeep = 2 * time.Minute
	// costErrorKeep is how long a failed read stands, short so that a lost network does not blank the panels past its end.
	costErrorKeep = 15 * time.Second
	// costMinRuns is the minimum run count the cost report is asked for; the panels read no cell.
	costMinRuns = 1
	// The reasons a session's cost is unknown: its engine prices no message, or its model is missing from the engine's table.
	reasonNoPricer      = "no pricer"
	reasonNotPriceTable = "not in the price table"
)

// costKey identifies one cached read: the hub and the instant its window opens at.
type costKey struct {
	hubPath string
	since   time.Time
}

// costEntry is one cached read.
// Its lock is held while the read runs, so a second request for the key waits for the first instead of reading again.
type costEntry struct {
	lock  sync.Mutex
	at    time.Time
	facts hubview.CostFacts
	err   error
}

// costCache keeps the answer of each cost read for costKeep, and a failure for costErrorKeep.
// It is safe for concurrent use.
type costCache struct {
	mu      sync.Mutex
	entries map[costKey]*costEntry
}

// newCostCache returns an empty cache.
func newCostCache() *costCache {
	return &costCache{entries: map[costKey]*costEntry{}}
}

// of returns the reader of the costs of the hub whose prime is prime, answering from the cache while its entry stands.
// A nil cache returns a nil reader, for a hub whose costs are not read.
func (c *costCache) of(prime *lymcwd.Location) func(since time.Time, live []string) (hubview.CostFacts, error) {
	if c == nil {
		return nil
	}
	return func(since time.Time, live []string) (hubview.CostFacts, error) {
		entry := c.entry(costKey{hubPath: prime.HubPath, since: since})
		entry.lock.Lock()
		defer entry.lock.Unlock()
		if !entry.at.IsZero() && time.Since(entry.at) < entryKeep(entry) {
			return entry.facts, entry.err
		}
		entry.facts, entry.err = computeCosts(prime, since, live)
		entry.at = time.Now()
		return entry.facts, entry.err
	}
}

// entryKeep returns how long the answer of entry stands.
func entryKeep(entry *costEntry) time.Duration {
	if entry.err != nil {
		return costErrorKeep
	}
	return costKeep
}

// entry returns the entry of key, creating it, and drops the entries whose answers have run out.
// An entry whose read runs is left alone.
func (c *costCache) entry(key costKey) *costEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	for other, entry := range c.entries {
		if other == key || !entry.lock.TryLock() {
			continue
		}
		if !entry.at.IsZero() && time.Since(entry.at) >= entryKeep(entry) {
			delete(c.entries, other)
		}
		entry.lock.Unlock()
	}
	entry := c.entries[key]
	if entry == nil {
		entry = &costEntry{}
		c.entries[key] = entry
	}
	return entry
}

// computeCosts reads the cost report of the hub whose prime is prime, from since on.
// The runs of live count by their sessions so far.
func computeCosts(prime *lymcwd.Location, since time.Time, live []string) (hubview.CostFacts, error) {
	geometry, err := reportcli.PrimeGeometry(prime)
	if err != nil {
		return hubview.CostFacts{}, err
	}
	sources, err := reportengine.Open(geometry)
	if err != nil {
		return hubview.CostFacts{}, fmt.Errorf("open the report's sources: %w", err)
	}
	report, err := reportengine.ComputeCost(sources, reportengine.CostOptions{Since: since, MinRuns: costMinRuns, Live: live})
	if err != nil {
		return hubview.CostFacts{}, fmt.Errorf("compute the cost report: %w", err)
	}
	priced := map[string]bool{}
	for engine, reads := range shuttleengines.RecordReaders(fabricengine.ConfigDirs(prime)) {
		priced[engine] = reads.Pricer != nil
	}
	return costFactsOf(report, priced), nil
}

// costFactsOf maps a cost report to the facts the cost panels draw.
// priced says, per engine name, whether the engine prices messages; it gives a session of unknown cost its reason.
func costFactsOf(report reportengine.CostReport, priced map[string]bool) hubview.CostFacts {
	facts := hubview.CostFacts{Undated: report.Undated}
	for _, day := range report.Days {
		models := make([]hubview.ModelCost, 0, len(day.Models))
		for _, model := range day.Models {
			models = append(models, hubview.ModelCost{Model: model.Model, USD: model.CostUSD})
		}
		facts.Days = append(facts.Days, hubview.CostDay{Date: day.Date, USD: day.CostUSD, Models: models, Unknown: day.UnpricedSessions})
	}
	for _, session := range report.Unpriced {
		reason := reasonNotPriceTable
		if !priced[session.Session.Engine] {
			reason = reasonNoPricer
		}
		facts.Unknown = append(facts.Unknown, hubview.UnknownCost{
			Run: session.Slug, Row: session.Session.Row, Role: session.Session.Role,
			Engine: session.Session.Engine, Model: session.Session.Model, Day: session.Day, Reason: reason,
		})
	}
	for _, run := range report.Live {
		facts.Live = append(facts.Live, hubview.LiveCost{Slug: run.Slug, USD: run.KnownUSD})
	}
	for _, run := range report.Runs {
		facts.Landed = append(facts.Landed, landedCostOf(run))
	}
	return facts
}

// landedCostOf maps the cost of one landed run to the facts the landed and run panels draw.
// The run's changed lines are known only when its landed-size record exists.
func landedCostOf(run reportengine.RunCost) hubview.LandedCost {
	landed := hubview.LandedCost{
		Slug: run.Slug, Tag: run.Tag, Recipe: run.Recipe, Profile: run.Profile, Landed: run.Landed,
		USD: run.CostUSD, KnownUSD: run.KnownUSD, Hours: run.Hours, Unknown: run.UnpricedSessions,
	}
	if run.Sized {
		lines := run.LinesAdded + run.LinesDeleted
		landed.Lines = &lines
	}
	for _, row := range run.Rows {
		cost := hubview.RowCost{
			Name: row.Row, KnownUSD: row.KnownUSD,
			Input: row.InputTokens, Output: row.OutputTokens, CacheWrite: row.CacheWriteTokens, CacheRead: row.CacheReadTokens,
		}
		for _, session := range row.Sessions {
			cost.Sessions = append(cost.Sessions, hubview.SessionCost{
				Role: session.Role, Model: session.Model,
				Input: session.InputTokens, Output: session.OutputTokens,
				CacheWrite: session.CacheWriteTokens, CacheRead: session.CacheReadTokens,
				USD: session.CostUSD, Started: stampOf(session.Started), Ended: stampOf(session.Ended),
			})
		}
		landed.Rows = append(landed.Rows, cost)
	}
	return landed
}

// stampOf returns the RFC 3339 time stamp in UTC, the zero time when it is absent or not a time.
func stampOf(stamp string) time.Time {
	parsed, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return time.Time{}
	}
	return parsed.UTC()
}
