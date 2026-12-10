// dobbyparents.go caches the worktree each batten run's pair was forked from,
// so the readers of a dobby's runs resolve a run's parent once and not on every pass.

package battencli

import (
	"fmt"
	"sync"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// DobbyParents caches the slug each pair was forked from, or "" for the prime.
// A parent its pair's origin record names never changes, and its answer reads the worktree list;
// it is read once per slug.
// A parent the local board decides, for a slug with no pair yet, is kept only until ForgetBoardAnswers:
// before its pair is made, the entry may move under a beam or a beam above it may open or end.
// Whether the origin record exists is read before and after the parent,
// so a record that appears or goes between those reads leaves the answer kept only until ForgetBoardAnswers.
// It is safe for concurrent use.
type DobbyParents struct {
	prime *lymcwd.Location
	mu    sync.Mutex
	// known holds the parents an origin record named, and boardDecided those the local board decided.
	known        map[string]string
	boardDecided map[string]string
}

// NewDobbyParents returns an empty cache over the hub of prime.
func NewDobbyParents(prime *lymcwd.Location) *DobbyParents {
	return &DobbyParents{prime: prime, known: map[string]string{}, boardDecided: map[string]string{}}
}

// Of returns the slug that slug was forked from, or "" for the prime.
func (c *DobbyParents) Of(slug string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if parent, ok := c.known[slug]; ok {
		return parent, nil
	}
	if parent, ok := c.boardDecided[slug]; ok {
		return parent, nil
	}
	_, recordedBefore, err := fabricengine.ReadOriginFor(c.prime, slug)
	if err != nil {
		return "", fmt.Errorf("read the origin record of %q: %w", slug, err)
	}
	parent, err := hubgeom.ParentOf(c.prime, slug)
	if err != nil {
		return "", err
	}
	_, recordedAfter, err := fabricengine.ReadOriginFor(c.prime, slug)
	if err != nil {
		return "", fmt.Errorf("read the origin record of %q: %w", slug, err)
	}
	if recordedBefore && recordedAfter {
		c.known[slug] = parent
	} else {
		c.boardDecided[slug] = parent
	}
	return parent, nil
}

// DriverOf returns the worktree whose dobby drives the run or entry slug, "" for the prime.
// It is the parent Of answers, walked up past each beam rootDriven holds, since such a beam runs no dobby.
func (c *DobbyParents) DriverOf(slug string, rootDriven map[string]bool) (string, error) {
	driver, err := c.Of(slug)
	visited := map[string]bool{slug: true}
	for err == nil && driver != "" && rootDriven[driver] && !visited[driver] {
		visited[driver] = true
		driver, err = c.Of(driver)
	}
	return driver, err
}

// ForgetBoardAnswers drops every parent the local board decided, so the next Of of such a slug reads it again.
// A long-lived reader calls it once per pass over the hub, so a task moved under a beam leaves the prime's runs.
func (c *DobbyParents) ForgetBoardAnswers() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.boardDecided)
}
