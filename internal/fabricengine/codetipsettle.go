// codetipsettle.go holds the owner's side of a code tip origin lacks.
// It fetches a pair's tips or a worktree's records.
// It classes a failed fetch as local or as origin's.
// It also returns a run to its previous transition when the tip is given up.

package fabricengine

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// ErrFetchFailedLocally marks a fetch that failed while origin answered, so its cause lies in the local repository.
var ErrFetchFailedLocally = errors.New("origin answers, so the fetch failed in the local repository")

// FetchPairTips fetches the code branch and the records branch of the pair at pair from origin.
// A reader of origin's fetched refs, such as OriginCodeTip, then sees what origin holds now.
// A records store whose origin layout cannot be read is an error naming the refspecs to restore, with nothing fetched.
// A fetch that fails while origin answers, other than on its transport, is an error wrapping ErrFetchFailedLocally.
// That error names each local ref whose tip does not read.
func FetchPairTips(pair *lymcwd.Location) error {
	if err := FetchRecords(pair); err != nil {
		return err
	}
	if err := gitrepo.New(pair.WorktreePath()).Fetch(); err != nil {
		return fmt.Errorf("fetch the code branch of the pair at %s: %w", pair.WorktreePath(), fetchFailure(pair.WorktreePath(), err))
	}
	return nil
}

// FetchRecords fetches the records store of the worktree at l from origin, the prime's own when l is the prime.
// A records store whose origin layout cannot be read is an error naming the refspecs to restore, with nothing fetched;
// a raw fetch there would fetch nothing and succeed.
// A fetch that fails while origin answers, other than on its transport, is an error wrapping ErrFetchFailedLocally.
// That error names each local ref whose tip does not read.
func FetchRecords(l *lymcwd.Location) error {
	recordsDir := RecordsWorktree(l)
	if _, err := originNamespaceAt(recordsDir); err != nil {
		return err
	}
	if err := gitrepo.New(recordsDir).Fetch(); err != nil {
		return fmt.Errorf("fetch the records branch of the worktree at %s: %w", l.WorktreePath(), fetchFailure(recordsDir, err))
	}
	return nil
}

// fetchFailure returns the error of a fetch in dir that failed with fetchErr.
// A fetch that failed on its transport, as one that timed out, stalled or lost its connection, is returned as it is.
// Any other fetch folds git's exit into its message and names no cause.
// Origin is therefore asked once more, to tell a local cause from an unreachable origin.
// When origin answers, the error wraps ErrFetchFailedLocally and names each local ref whose tip commit does not read.
// A hard crash can leave such a ref, its object file empty.
// An origin that does not answer leaves fetchErr as it is.
func fetchFailure(dir string, fetchErr error) error {
	if gitexec.IsTransportFailure(fetchErr) || errors.Is(fetchErr, gitrepo.ErrFetchTransport) {
		return fetchErr
	}
	if _, err := gitexec.Run([]string{"ls-remote", originRemoteName, "HEAD"}, dir); err != nil {
		return fetchErr
	}
	unreadable, err := unreadableTips(dir)
	if err != nil {
		return fmt.Errorf("%w: %w; the local refs could not be read: %v; run `git -C %s fsck` to find the cause", ErrFetchFailedLocally, fetchErr, err, dir)
	}
	if len(unreadable) == 0 {
		return fmt.Errorf("%w: %w; run `git -C %s fsck` to find the cause", ErrFetchFailedLocally, fetchErr, dir)
	}
	return fmt.Errorf("%w: %w; %s; move each such ref to its last intact commit with `git -C %s update-ref <ref> <commit>`, and `git -C %s fsck` names every corrupt object",
		ErrFetchFailedLocally, fetchErr, strings.Join(unreadable, "; "), dir, dir)
}

// unreadableTips names each local branch and remote-tracking ref in dir whose tip commit does not read, with git's error.
func unreadableTips(dir string) ([]string, error) {
	out, err := gitexec.Run([]string{"for-each-ref", "--format=%(objectname) %(refname)", "refs/heads", "refs/remotes"}, dir)
	if err != nil {
		return nil, err
	}
	readErrs := map[string]error{}
	var unreadable []string
	for line := range strings.Lines(out) {
		sha, ref, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		readErr, read := readErrs[sha]
		if !read {
			_, readErr = gitexec.Run([]string{"cat-file", "commit", sha}, dir)
			readErrs[sha] = readErr
		}
		if readErr != nil {
			unreadable = append(unreadable, fmt.Sprintf("the tip of %s, %s, does not read: %v", ref, sha, readErr))
		}
	}
	return unreadable, nil
}

// ReturnToPreviousTransition gives up the code tip the last transition of slug names.
// It fetches the pair's records branch.
// On origin's ref it finds the newest commit whose Run-Transition names slug, and the previous such commit.
// It skips the records commits that mark no transition.
// It commits, in the pair's records worktree, the run's status as that previous transition left it.
// The commit's Warp-SHA is the previous transition's, never the pair's code HEAD.
// The commit carries a Run-Transition trailer.
// It reports false, committing nothing, when origin's records branch holds fewer than two transitions of slug:
// the first transition names the tip the pair was made at, so nothing earlier can stand in.
// It pushes nothing.
// A records store whose origin layout cannot be read is an error naming the refspecs to restore, with nothing fetched.
func ReturnToPreviousTransition(pair *lymcwd.Location, slug string) (returned bool, err error) {
	run := &codeTipSettleSteps{
		pair:       pair,
		recordsDir: RecordsWorktree(pair),
		facts:      fabriccore.CodeTipSettleFacts{Slug: slug},
	}
	snapshot, err := runRule(fabriccore.CodeTipSettleRule, fabriccore.CodeTipSettleRule(fabriccore.Snapshot{}), run.read, nil,
		keepingLastError(&run.last, run.runners()), nil)
	if err != nil {
		return false, err
	}
	if n := len(snapshot.Outcomes); n > 0 && snapshot.Outcomes[n-1].Class != fabriccore.OutcomeDone {
		return false, run.last
	}
	returned, stop := fabriccore.CodeTipSettleVerdict(snapshot)
	if stop != "" {
		return false, errors.New(stop)
	}
	return returned, nil
}

// codeTipSettleSteps is one run of the flow that returns a run to its previous transition.
type codeTipSettleSteps struct {
	pair       *lymcwd.Location
	recordsDir string
	facts      fabriccore.CodeTipSettleFacts
	last       error
}

// read fills the snapshot.
func (s *codeTipSettleSteps) read(_ fabriccore.Phase, fields []fabriccore.Field, snapshot *fabriccore.Snapshot) error {
	for _, field := range fields {
		switch field {
		case fabriccore.FieldSeams:
			snapshot.Seams = suppliedSeams()
		case fabriccore.FieldCodeTipTransitions:
			if err := s.readTransitions(); err != nil {
				return err
			}
		case fabriccore.FieldCodeTipStatus:
			if err := s.readStatus(); err != nil {
				return err
			}
		}
	}
	snapshot.CodeTipSettle = s.facts
	return nil
}

// readTransitions fetches the records branch and reads the run's two newest transitions on its upstream.
func (s *codeTipSettleSteps) readTransitions() error {
	slug := s.facts.Slug
	if _, err := originNamespaceAt(s.recordsDir); err != nil {
		return err
	}
	repo := gitrepo.New(s.recordsDir)
	if err := repo.Fetch(); err != nil {
		return fmt.Errorf("fetch the records branch of %q: %w", slug, err)
	}
	upstream, hasUpstream, err := upstreamSHAAt(s.recordsDir)
	if err != nil || !hasUpstream {
		return err
	}
	commits, err := repo.Log(upstream, gitrepo.LogQuery{FirstParent: true})
	if err != nil {
		return fmt.Errorf("read the records history of %q at %s: %w", slug, upstream, err)
	}
	s.facts.HasUpstream = true
	for _, commit := range commits {
		if trailerValue(commit.Message, fabriclayout.TransitionTrailerKey) != slug {
			continue
		}
		s.facts.Transitions = append(s.facts.Transitions, fabriccore.CodeTipTransition{
			SHA:     commit.SHA,
			WarpSHA: trailerValue(commit.Message, fabriclayout.WarpSHATrailerKey),
		})
		if len(s.facts.Transitions) == 2 {
			break
		}
	}
	return nil
}

// readStatus reads the run's status record at the previous transition, and where the pair keeps it.
func (s *codeTipSettleSteps) readStatus() error {
	slug, sha := s.facts.Slug, s.facts.Transitions[1].SHA
	names, err := RepoWiredNames(s.pair)
	if err != nil {
		return fmt.Errorf("load the fabric config: %w", err)
	}
	anchor, err := treeAnchor(s.recordsDir, sha, names, s.pair.AnchorRel)
	if err != nil {
		return err
	}
	paths := installedRunRecordPaths.Load()
	treeRel, err := paths.TreeStatusRel(slug)
	if err != nil {
		return err
	}
	data, err := showFile(s.recordsDir, sha, path.Join(filepath.ToSlash(anchor), treeRel))
	if err != nil {
		return fmt.Errorf("read the status of %q at %s: %w", slug, sha, err)
	}
	statusRel, err := filepath.Rel(s.pair.AnchorPath(), paths.StatusFile(s.pair, slug))
	if err != nil {
		return fmt.Errorf("place the status path of %q under its anchor: %w", slug, err)
	}
	s.facts.StatusRead, s.facts.StatusFound = true, data != nil
	s.facts.Status, s.facts.StatusRel = data, statusRel
	return nil
}

// runners returns the runners of the flow's actions.
func (s *codeTipSettleSteps) runners() map[fabriccore.ActionKind]actionRunner {
	slug := s.facts.Slug
	return map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionSeamCall: func(fabriccore.Action) error {
			parseErr, writeErr := installedStatusCodec.Load().Rewind(s.facts.Status,
				installedRunRecordPaths.Load().StatusFile(s.pair, slug), installedRunLocks.Load().StatusLock(s.pair, slug))
			if parseErr != nil {
				return fmt.Errorf("parse the status of %q at %s: %w", slug, s.facts.Transitions[1].SHA, parseErr)
			}
			if writeErr != nil {
				return fmt.Errorf("write the status of %q as the previous transition left it: %w", slug, writeErr)
			}
			return nil
		},
		fabriccore.ActionCommit: func(action fabriccore.Action) error {
			message := fabriccore.AppendTrailerLine(fabriccore.AppendWarpSHATrailer(slug+": return to the previous transition", action.SHA), fabriclayout.TransitionTrailerKey, slug)
			_, committed, err := CommitAnchoredPaths(NewMutations(s.pair.HubPath), s.pair, action.Paths, message, SyncOptions{})
			if err != nil {
				return fmt.Errorf("commit the return of %q to its previous transition: %w", slug, err)
			}
			if !committed {
				return fmt.Errorf("the status of %q already equals the previous transition's, so the return committed nothing", slug)
			}
			return nil
		},
	}
}
