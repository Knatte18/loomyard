// dobbycutoff.go finds and ends the cut-off starts in every worktree a dobby starts cold agents in:
// its own and that of each root-driven beam it drives.

package beamcli

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// dobbyCutOffStarts is the cut-off starts of a dobby's own worktree and of each beam driven lists.
// It is not safe for concurrent use.
type dobbyCutOffStarts struct {
	prime  *lymcwd.Location
	own    *runnerAgentShuttle
	driven func() ([]string, error)
	// beams holds the shuttle over each beam's worktree asked so far, by the beam's slug.
	beams map[string]*runnerAgentShuttle
	// listed holds the shuttle that listed each strand GUID of the last listing.
	listed map[string]*runnerAgentShuttle
}

var _ dobbyengine.CutOffStartShuttle = (*dobbyCutOffStarts)(nil)

// CutOffStarts lists the open sessions of roles whose start was cut off.
// A worktree that cannot be read adds to the error and hides no other.
func (c *dobbyCutOffStarts) CutOffStarts(roles []string) ([]shuttleengine.CutOffStart, error) {
	var cut []shuttleengine.CutOffStart
	var failures []error
	c.listed = map[string]*runnerAgentShuttle{}
	list := func(shuttle *runnerAgentShuttle) error {
		starts, err := shuttle.CutOffStarts(roles)
		for _, start := range starts {
			c.listed[start.StrandGUID] = shuttle
		}
		cut = append(cut, starts...)
		return err
	}
	if err := list(c.own); err != nil {
		failures = append(failures, err)
	}
	beams, err := c.driven()
	if err != nil {
		failures = append(failures, err)
	}
	for _, slug := range beams {
		shuttle, err := c.beamShuttle(slug)
		if err == nil {
			err = list(shuttle)
			// A shuttle that could not be built keeps its error, so the next listing needs another.
			if shuttle.err != nil {
				delete(c.beams, slug)
			}
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("list the cut-off starts of the beam %s: %w", slug, err))
		}
	}
	return cut, errors.Join(failures...)
}

// StopStrand ends the strand guid names, one of the last listing.
func (c *dobbyCutOffStarts) StopStrand(guid string) error {
	return c.listed[guid].StopStrand(guid)
}

// beamShuttle returns the shuttle over the worktree of the beam slug.
func (c *dobbyCutOffStarts) beamShuttle(slug string) (*runnerAgentShuttle, error) {
	if shuttle, ok := c.beams[slug]; ok {
		return shuttle, nil
	}
	worktree, err := lymcwd.NamedWorktreeForWrite(c.prime.HubPath, slug)
	if err != nil {
		return nil, err
	}
	if c.beams == nil {
		c.beams = map[string]*runnerAgentShuttle{}
	}
	c.beams[slug] = &runnerAgentShuttle{worktree: worktree}
	return c.beams[slug], nil
}
