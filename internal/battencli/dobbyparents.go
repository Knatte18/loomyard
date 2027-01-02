// dobbyparents.go caches the worktree each batten run's pair was forked from,
// so the readers of a dobby's runs resolve a run's parent once and not on every pass.

package battencli

import (
	"fmt"
	"sync"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// DobbyParents caches the slug each pair was forked from, or "" for the prime.
// A parent its pair's origin record names is kept until ForgetChangedOrigins finds that record changed or gone:
// a pair removed has no record, and one made again under another worktree has another.
// A parent the local board decides, for a slug with no pair yet, is kept only until ForgetBoardAnswers:
// before its pair is made, the entry may move under a beam or a beam above it may open or end.
// A parent read while its origin record appears, changes or goes is kept only until ForgetBoardAnswers too.
// It is safe for concurrent use.
type DobbyParents struct {
	prime *lymcwd.Location
	mu    sync.Mutex
	// known holds the parents an origin record named, and boardDecided those the local board decided.
	known        map[string]string
	boardDecided map[string]string
	// origins holds the origin record each parent in known was read from.
	origins map[string]fabriclayout.Origin
}

// NewDobbyParents returns an empty cache over the hub of prime.
func NewDobbyParents(prime *lymcwd.Location) *DobbyParents {
	return &DobbyParents{prime: prime, known: map[string]string{}, boardDecided: map[string]string{}, origins: map[string]fabriclayout.Origin{}}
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
	before, recordedBefore, err := fabricengine.ReadOriginFor(c.prime, slug)
	if err != nil {
		return "", fmt.Errorf("read the origin record of %q: %w", slug, err)
	}
	parent, err := hubgeom.ParentOf(c.prime, slug)
	if err != nil {
		return "", err
	}
	after, recordedAfter, err := fabricengine.ReadOriginFor(c.prime, slug)
	if err != nil {
		return "", fmt.Errorf("read the origin record of %q: %w", slug, err)
	}
	if recordedBefore && recordedAfter && before == after {
		c.known[slug], c.origins[slug] = parent, after
	} else {
		c.boardDecided[slug] = parent
	}
	return parent, nil
}

// DriverOf returns the worktree whose dobby drives the run or entry slug, "" for the prime.
// That is the nearest ancestor of slug that is not a beam in rootDriven, since such a beam runs no dobby.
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
// A long-lived cache needs this once per pass over the hub, so that a task moved under a beam leaves the prime's runs.
func (c *DobbyParents) ForgetBoardAnswers() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.boardDecided)
}

// ForgetChangedOrigins drops each parent whose pair's origin record has changed or gone since it was read.
// It keeps a parent whose record is unreadable.
// It reads one record per parent kept, so a long-lived cache needs it only where it reads the whole hub again.
func (c *DobbyParents) ForgetChangedOrigins() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for slug := range c.origins {
		c.forgetIfOriginChanged(slug)
	}
}

// ForgetChangedOriginsOf does what ForgetChangedOrigins does for the parents of slugs alone.
func (c *DobbyParents) ForgetChangedOriginsOf(slugs []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, slug := range slugs {
		c.forgetIfOriginChanged(slug)
	}
}

// forgetIfOriginChanged drops the parent of slug when an origin record named it and that record has changed or gone.
// The caller holds c.mu.
func (c *DobbyParents) forgetIfOriginChanged(slug string) {
	read, recorded := c.origins[slug]
	if !recorded {
		return
	}
	origin, found, err := fabricengine.ReadOriginFor(c.prime, slug)
	if err == nil && (!found || origin != read) {
		delete(c.known, slug)
		delete(c.origins, slug)
	}
}
