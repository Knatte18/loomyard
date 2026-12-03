// hubpull.go holds PullHub, the hub-wide pull of Bolt, the prime pair and each local beam pair.
// Each side is reported on its own, and each pair is pulled under its code branch's parent lock.

package fabricengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// PairLock takes the parent lock of the code branch checked out in pair and returns its release.
type PairLock func(pair *lymcwd.Location) (release func(), err error)

// PullHub brings the hub of prime up to date from origin:
// Bolt first, then the prime pair, then every local beam pair in worktree list order.
// It lets one call refresh everything this machine reads the hub through, while the hub's writers keep writing.
// Bolt is pulled under the board write lock.
// Each pair, both its code and records sides, is pulled while lockPair holds the parent lock of its code branch.
// A landing into that branch takes the same lock, and the lock is held for that one pair only.
// A local beam is a pair present here whose origin record carries the beam mark, whatever machine owns it.
// A beam whose code branch has no upstream is up to date.
// A pull honoring SkipGit leaves every side up to date.
// A side that stops, including a beam whose origin record cannot be read, never keeps the next side from running.
// The error is only a failure to list the hub's worktrees, and the sides already pulled are kept in the result.
func PullHub(prime *lymcwd.Location, opts SyncOptions, lockPair PairLock) (res fabriclayout.HubPullResult, err error) {
	rec := NewMutations(prime.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()

	_, res.Sides, err = runPullHub(rec, prime, opts, lockPair)
	return res, err
}

// runPullHub runs the hub pull flow, recording its effects on rec.
// It returns the snapshot the flow ended on beside the sides.
func runPullHub(rec *Mutations, prime *lymcwd.Location, opts SyncOptions, lockPair PairLock) (fabriccore.Snapshot, []fabriclayout.HubPullSide, error) {
	run := &hubPullSteps{
		rec: rec, prime: prime, opts: opts, lockPair: lockPair,
		pairs: map[string]*lymcwd.Location{prime.WorktreePath(): prime},
		facts: fabriccore.HubPullFacts{
			SkipGit:   opts.SkipGit,
			BoardPath: fabriclayout.BoltDir(prime.HubPath),
			PrimeName: prime.WorktreeName,
			PrimePath: prime.WorktreePath(),
			Upstreams: map[string]fabriccore.HubBeamUpstream{},
			Pulls:     map[string]fabriccore.HubSidePull{},
		},
	}
	start := fabriccore.HubPullRule(fabriccore.Snapshot{HubPull: run.facts})
	snapshot, err := runRule(fabriccore.HubPullRule, start, run.reader(), nil, runnerMap(run.runners()), nil)
	if err != nil {
		return snapshot, nil, err
	}
	return snapshot, fabriccore.HubPullVerdict(snapshot), snapshot.HubPull.BeamsErr
}

// hubPullSteps is one run of the hub pull flow.
type hubPullSteps struct {
	rec      *Mutations
	prime    *lymcwd.Location
	opts     SyncOptions
	lockPair PairLock
	facts    fabriccore.HubPullFacts
	// pairs maps the path of each pair the flow may pull to its location.
	pairs map[string]*lymcwd.Location
}

// reader returns the reader of the hub pull flow's fields, which copies the facts into the snapshot after every read.
// A failed read is kept in the facts, so it never ends the rule here.
// The beam upstream is a cursor, since each ask probes the next beam.
func (s *hubPullSteps) reader() *snapshotReader {
	reader := newSnapshotReader(s.prime.HubPath, nil)
	reader.field(fabriccore.FieldHubBeams, func(*fabriccore.Snapshot) error {
		s.readBeams()
		return nil
	})
	reader.cursorField(fabriccore.FieldHubBeamUpstream, func(*fabriccore.Snapshot) error {
		for _, beam := range s.facts.Beams {
			if _, read := s.facts.Upstreams[beam.Path]; read || beam.Err != nil {
				continue
			}
			_, hasUpstream, err := reader.upstream(beam.Path)
			s.facts.Upstreams[beam.Path] = fabriccore.HubBeamUpstream{HasUpstream: hasUpstream, Err: err}
			break
		}
		return nil
	})
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.HubPull = s.facts })
	return reader
}

// readBeams lists the local beam pairs.
func (s *hubPullSteps) readBeams() {
	s.facts.BeamsRead = true
	beams, err := localBeamCandidates(s.prime)
	s.facts.BeamsErr = err
	for _, beam := range beams {
		if beam.err != nil {
			s.facts.Beams = append(s.facts.Beams, fabriccore.HubBeam{Name: beam.slug, Err: beam.err})
			continue
		}
		path := beam.location.WorktreePath()
		s.pairs[path] = beam.location
		s.facts.Beams = append(s.facts.Beams, fabriccore.HubBeam{Name: beam.location.WorktreeName, Path: path})
	}
}

// runners returns the runners of the flow's actions, each keeping in the facts what its pull returned.
func (s *hubPullSteps) runners() map[fabriccore.ActionKind]actionRunner {
	return map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionBoardPull: func(action fabriccore.Action) error {
			pulled := pullBoardSide(action.Path, s.opts, s.rec)
			s.facts.Pulls[action.Path] = pulled
			return pulled.Err
		},
		fabriccore.ActionPairPull: func(action fabriccore.Action) error {
			pulled := pullPairSide(s.pairs[action.Path], s.opts, s.lockPair, s.rec)
			s.facts.Pulls[action.Path] = pulled
			return pulled.Err
		},
	}
}

// pullBoardSide pulls Bolt at boardDir, extending rec with what moved.
func pullBoardSide(boardDir string, opts SyncOptions, rec *Mutations) fabriccore.HubSidePull {
	before := rec.Len()
	skip, detail, err := NewBolt(boardDir).Pull(opts, rec)
	return fabriccore.HubSidePull{Skip: skip, SkipDetail: detail, Err: err, Grew: rec.Len() > before}
}

// pullPairSide pulls the pair under its parent lock, held for this pull alone, extending rec with what moved.
func pullPairSide(pair *lymcwd.Location, opts SyncOptions, lockPair PairLock, rec *Mutations) fabriccore.HubSidePull {
	fab, err := Open(pair)
	if err != nil {
		return fabriccore.HubSidePull{Err: err}
	}
	release, err := lockPair(pair)
	if err != nil {
		return fabriccore.HubSidePull{Err: err}
	}
	defer release()

	before := rec.Len()
	res, err := fab.Pull(opts)
	rec.Extend(res.Mutated())
	return fabriccore.HubSidePull{Err: err, WeftPulled: res.WeftPulled, Grew: rec.Len() > before, Warning: res.SeamWarning}
}

// beamCandidate is one local beam pair: its location, or the error that kept it from being resolved.
type beamCandidate struct {
	slug     string
	location *lymcwd.Location
	err      error
}

// localBeamCandidates lists the local pairs of prime's hub whose origin record carries the beam mark.
// They come in worktree list order.
// A pair whose origin record cannot be read or whose location cannot be resolved is listed with its error,
// so the others are still found.
// The pair's beam mark is unknown when the record is unreadable, so the pull reports it as a beam side.
// The error is only a failure to list the worktrees.
func localBeamCandidates(prime *lymcwd.Location) ([]beamCandidate, error) {
	entries, err := List(prime.AnchorPath())
	if err != nil {
		return nil, err
	}
	var beams []beamCandidate
	for _, entry := range entries {
		if entry.Main || entry.Prunable {
			continue
		}
		slug := filepath.Base(filepath.Clean(filepath.FromSlash(entry.Path)))
		origin, found, err := ReadOriginFor(prime, slug)
		if err != nil {
			beams = append(beams, beamCandidate{slug: slug, err: fmt.Errorf("fabricengine: read the origin record of %q: %w", slug, err)})
			continue
		}
		if !found || !origin.Beam {
			continue
		}
		beam, err := lymcwd.NamedWorktree(prime.HubPath, slug)
		if err != nil {
			beams = append(beams, beamCandidate{slug: slug, err: err})
			continue
		}
		beams = append(beams, beamCandidate{slug: slug, location: beam})
	}
	return beams, nil
}
