// batchpause.go holds the up-front refusal that begin-batch, recover-batch, fix-verify and fix-plan make under a pause.
// It also holds the lookup of Master's own strand, which that refusal claims into the pause.

package webstercli

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/webstercore"
)

// masterStrandLookup returns a lookup of the calling strand's name and guid:
// the name is the strand name passed in, and the guid is resolved from it through resolve.
// An empty name is an error naming the strand-name environment variable, and a resolve error is returned as is.
func masterStrandLookup(name string, resolve func(name string) (string, error)) func() (string, string, error) {
	return func() (string, string, error) {
		if name == "" {
			return "", "", fmt.Errorf("%s is not set", agentname.StrandNameEnv)
		}
		guid, err := resolve(name)
		if err != nil {
			return name, "", err
		}
		return name, guid, nil
	}
}

// refuseCoveredBatch returns the refusal message for `<verb> <batch>` when a pause holds the pair.
// It returns the empty string when the call goes on.
// The message says that the verb starts no new batch while a running batch finishes.
func (c *websterCLI) refuseCoveredBatch(verb, batch string) string {
	return c.refuseCovered(verb+" "+batch, verb+" starts no new batch", "a running batch finishes, and ")
}

// refuseCovered returns the refusal message for `lym webster <call>` when a pause holds the pair.
// It returns the empty string when the call goes on.
// held says what the refused call does not start.
// running says what keeps running meanwhile; it is empty or ends in a space.
// Under a covering entry it claims Master into the pause, so `lym tender resume` gives Master its resume line;
// a Master that cannot be claimed is refused with a way forward that needs no resume line.
// A pair with no pause geometry, an unreadable record and an entry lifted before the claim all go on.
func (c *websterCLI) refuseCovered(call, held, running string) string {
	facts := webstercore.PauseFacts{
		GeometrySet: c.pause != (pauserecord.Geometry{}),
		Call:        call,
		Held:        held,
		Running:     running,
	}
	now := time.Now()
	if facts.GeometrySet {
		coverage, err := pauserecord.ReadCoverage(c.pause.RecordPath, c.pause.Slug, now)
		if err != nil {
			logger.Warn("webstercli: the pause record could not be read, so the verb goes on", "call", call, "record", c.pause.RecordPath, "err", err)
		} else {
			facts.RecordRead = true
			facts.Covered = coverage.Covered
			facts.Scope = coverage.Entry.Scope
			facts.HubWide = coverage.Entry.Scope == pauserecord.ScopeHub
		}
	}
	// Master is claimed only under a covering pause.
	if !facts.Covered {
		return webstercore.BatchPauseRefusal(facts)
	}
	name, guid, err := c.masterStrand()
	if err == nil {
		_, facts.StillCovered, err = pauserecord.ClaimSession(c.pause.RecordPath, c.pause.Slug, pauserecord.Session{Strand: name, GUID: guid, Slug: c.pause.Slug}, now)
	}
	facts.Claimed = err == nil
	if err != nil {
		logger.Warn("webstercli: Master could not be claimed into the pause", "strand", name, "err", err)
	}
	return webstercore.BatchPauseRefusal(facts)
}
