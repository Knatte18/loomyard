// validate.go implements (*Shed).validate, the check that precedes any touch of a lock, a file, or a producer.

package shedengine

import "fmt"

// validate returns nil when every field Step depends on is valid, and otherwise a "shedengine: "-prefixed error.
// It touches no lock, file or producer.
func (s *Shed) validate() error {
	if s.StatusPath == "" {
		return fmt.Errorf("shedengine: StatusPath must not be empty")
	}
	if s.LockPath == "" {
		return fmt.Errorf("shedengine: LockPath must not be empty")
	}
	if s.StatusLockPath == "" {
		return fmt.Errorf("shedengine: StatusLockPath must not be empty")
	}
	// The locks are taken in blocking mode,
	// so one file for both would hang the run on its first persist rather than fail.
	if s.LockPath == s.StatusLockPath {
		return fmt.Errorf("shedengine: LockPath and StatusLockPath must not name the same file")
	}
	if s.MaxBounces < 0 {
		return fmt.Errorf("shedengine: MaxBounces must not be negative")
	}
	if len(s.Producers) == 0 {
		return fmt.Errorf("shedengine: Producers must not be empty")
	}

	seen := make(map[string]bool, len(s.Producers))
	// Do not carry Segment in seen: an empty Segment is a legitimate value,
	// so it would collide with the presence check.
	segmentByName := make(map[string]string, len(s.Producers))
	for i, p := range s.Producers {
		// An empty OnStuck means "escalate to a human", so a producer named "" would make OnStuck ambiguous.
		// A malformed or partial seed can also leave current_producer empty,
		// and such a producer would then run silently from a corrupt status file.
		if p.Name == "" {
			return fmt.Errorf("shedengine: producer at index %d has an empty name", i)
		}
		// A nil Producer would panic at the call step,
		// and a panic inside a long unattended run is worse than an error here.
		if p.Producer == nil {
			return fmt.Errorf("shedengine: producer %q at index %d has a nil Producer", p.Name, i)
		}
		if seen[p.Name] {
			return fmt.Errorf("shedengine: producer %q at index %d is a duplicate of an earlier entry", p.Name, i)
		}
		if p.MaxBounces < 0 {
			return fmt.Errorf("shedengine: producer %q at index %d has a negative MaxBounces", p.Name, i)
		}
		seen[p.Name] = true
		segmentByName[p.Name] = p.Segment
	}

	// OnStuck and OnDone are checked after the whole name set is collected, so a forward
	// reference to a later producer is legal for both.
	for i, p := range s.Producers {
		if p.OnDone != "" && !seen[p.OnDone] {
			return fmt.Errorf("shedengine: producer %q at index %d has OnDone %q naming no producer in the list", p.Name, i, p.OnDone)
		}
		// Done routing consumes no bounce budget, so a self-referencing OnDone is a certain infinite loop.
		// A self-referencing OnStuck is budgeted, so it stays legal.
		if p.OnDone != "" && p.OnDone == p.Name {
			return fmt.Errorf("shedengine: producer %q at index %d has OnDone naming itself", p.Name, i)
		}
		if p.SkipTo != "" && !seen[p.SkipTo] {
			return fmt.Errorf("shedengine: producer %q at index %d has SkipTo %q naming no producer in the list", p.Name, i, p.SkipTo)
		}
		if p.OnReroute != "" && !seen[p.OnReroute] {
			return fmt.Errorf("shedengine: producer %q at index %d has OnReroute %q naming no producer in the list", p.Name, i, p.OnReroute)
		}
		if p.OnReroute != "" && p.OnReroute == p.Name {
			return fmt.Errorf("shedengine: producer %q at index %d has OnReroute naming itself", p.Name, i)
		}
		if p.OnStuck != "" && !seen[p.OnStuck] {
			return fmt.Errorf("shedengine: producer %q at index %d has OnStuck %q naming no producer in the list", p.Name, i, p.OnStuck)
		}
		if p.OnStuck != "" && segmentByName[p.OnStuck] != p.Segment {
			return fmt.Errorf("shedengine: producer %q at index %d has OnStuck %q naming a producer in a different Segment", p.Name, i, p.OnStuck)
		}
	}

	return nil
}
