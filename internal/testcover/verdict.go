// verdict.go judges the per-test block sets of one run.
// It decides which tests are contained in the others and which may go together.

package testcover

import (
	"sort"
)

// Reasons a test is not judged.
const (
	ReasonSkipped      = "skipped"
	ReasonOutOfProcess = "out of process"
	ReasonUnresolved   = "unclassifiable call"
	ReasonNoBlocks     = "no blocks"
	ReasonFailed       = "failed"
)

// Run is one top-level test as Judge sees it.
type Run struct {
	Name string
	// Elapsed is the test's standalone seconds; the greedy pass removes slower tests first.
	Elapsed float64
	// Action is ActionPass, ActionFail or ActionSkip.
	Action string
	// Blocks are the blocks the test covered.
	Blocks BlockSet
	// Spawn is the static spawn scan's verdict on the test.
	Spawn SpawnVerdict
}

// Verdict is the judgement of one run.
type Verdict struct {
	Name string
	// Reason is non-empty for a test that is not judged, and names why.
	Reason string
	// Contained is set when other judged tests cover every block the test covers.
	Contained bool
	// Removable is set when the greedy pass drops the test, so it may be deleted together with every other removable test.
	Removable bool
	// Covering names, for a contained test, the tests that together cover its blocks, largest overlap first.
	// For a removable test they come from the tests the pass keeps.
	Covering []string
}

// Judge returns the verdict of every run, in the order given.
// A test is judged when it passed and covered a block.
// It must also be one the spawn scan neither saw run module code in another process nor failed to resolve a call.
// Only a judged test's blocks count as covered.
// The removable set is a greedy pass over the contained tests, slowest first, then by name.
// It re-checks each contained test against the tests still kept.
func Judge(runs []Run) []Verdict {
	counts := map[int32]int{}
	for _, r := range runs {
		if notJudgedReason(r) == "" {
			for _, b := range r.Blocks {
				counts[b]++
			}
		}
	}
	covered := func(r Run) bool {
		for _, b := range r.Blocks {
			if counts[b] < 2 {
				return false
			}
		}
		return true
	}

	out := make([]Verdict, len(runs))
	var contained []int
	for i, r := range runs {
		out[i].Name = r.Name
		out[i].Reason = notJudgedReason(r)
		if out[i].Reason == "" && covered(r) {
			out[i].Contained = true
			contained = append(contained, i)
		}
	}

	sort.SliceStable(contained, func(a, b int) bool {
		ra, rb := runs[contained[a]], runs[contained[b]]
		if ra.Elapsed != rb.Elapsed {
			return ra.Elapsed > rb.Elapsed
		}
		return ra.Name < rb.Name
	})
	for _, i := range contained {
		if !covered(runs[i]) {
			continue
		}
		out[i].Removable = true
		for _, b := range runs[i].Blocks {
			counts[b]--
		}
	}

	for _, i := range contained {
		inPool := func(j int) bool { return out[j].Reason == "" && !out[j].Removable }
		if !out[i].Removable {
			inPool = func(j int) bool { return out[j].Reason == "" }
		}
		out[i].Covering = coveringTests(i, runs, inPool)
	}
	return out
}

// notJudgedReason returns why a run is not judged, or "" for a run that is.
func notJudgedReason(r Run) string {
	switch {
	case r.Action == ActionSkip:
		return ReasonSkipped
	case r.Action != ActionPass:
		return ReasonFailed
	case r.Spawn.OutOfProcess:
		return ReasonOutOfProcess
	case r.Spawn.Unresolved:
		return ReasonUnresolved
	case len(r.Blocks) == 0:
		return ReasonNoBlocks
	}
	return ""
}

// coveringTests names the tests of the pool that together cover runs[self]'s blocks.
// It takes the largest overlap first and skips a test that adds no block still uncovered.
func coveringTests(self int, runs []Run, inPool func(int) bool) []string {
	type overlap struct {
		idx int
		n   int
	}
	var overlaps []overlap
	for j, r := range runs {
		if j == self || !inPool(j) {
			continue
		}
		n := 0
		for _, b := range runs[self].Blocks {
			if r.Blocks.Contains(b) {
				n++
			}
		}
		if n > 0 {
			overlaps = append(overlaps, overlap{j, n})
		}
	}
	sort.Slice(overlaps, func(a, b int) bool {
		if overlaps[a].n != overlaps[b].n {
			return overlaps[a].n > overlaps[b].n
		}
		return runs[overlaps[a].idx].Name < runs[overlaps[b].idx].Name
	})

	remaining := map[int32]struct{}{}
	for _, b := range runs[self].Blocks {
		remaining[b] = struct{}{}
	}
	var names []string
	for _, o := range overlaps {
		if len(remaining) == 0 {
			break
		}
		hit := false
		for b := range remaining {
			if runs[o.idx].Blocks.Contains(b) {
				delete(remaining, b)
				hit = true
			}
		}
		if hit {
			names = append(names, runs[o.idx].Name)
		}
	}
	return names
}
