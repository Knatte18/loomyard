// codetipsettle.go fetches a pair's tips or a worktree's records and classes a failed fetch as local or origin's.
// It also returns a run to its previous transition when a code tip is given up.

package fabricengine

import (
	"context"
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
// A fetch that fails while origin answers, other than on its transport, is an error wrapping ErrFetchFailedLocally.
// Each fetch goes through the network gate ctx carries, ahead of the process's installed gate.
// The end of ctx also ends a remote git call that runs under it.
func FetchPairTips(ctx context.Context, pair *lymcwd.Location) error {
	reader := newSnapshotReader(pair.HubPath, nil)
	reader.network = ctx
	if err := fetchRecords(reader, pair); err != nil {
		return err
	}
	code := reader.repo(pair.WorktreePath())
	if err := code.Fetch(); err != nil {
		return fmt.Errorf("fetch the code branch of the pair at %s: %w", pair.WorktreePath(), fetchFailure(code, pair.WorktreePath(), err))
	}
	return nil
}

// FetchRecords fetches the records store of the worktree at l from origin, the prime's own when l is the prime.
// A fetch that fails while origin answers, other than on its transport, is an error wrapping ErrFetchFailedLocally.
// The fetch goes through the network gate ctx carries, ahead of the process's installed gate.
// The end of ctx also ends a remote git call that runs under it.
func FetchRecords(ctx context.Context, l *lymcwd.Location) error {
	reader := newSnapshotReader(l.HubPath, nil)
	reader.network = ctx
	return fetchRecords(reader, l)
}

// fetchRecords fetches the records store of the worktree at l from origin through reader.
// Never fetch that store without reading its origin layout first:
// on a store whose layout cannot be read, a raw fetch fetches nothing and succeeds.
func fetchRecords(reader *snapshotReader, l *lymcwd.Location) error {
	recordsDir := RecordsWorktree(l)
	records := reader.repo(recordsDir)
	if _, err := originNamespaceAt(records, recordsDir); err != nil {
		return err
	}
	if err := records.Fetch(); err != nil {
		return fmt.Errorf("fetch the records branch of the worktree at %s: %w", l.WorktreePath(), fetchFailure(records, recordsDir, err))
	}
	return nil
}

// fetchFailure returns the error of a fetch in dir that failed with fetchErr.
// A transport failure, and a fetch a cancel ended, are returned as they are.
// Any other fetch folds git's exit into its message and names no cause,
// so whether origin answers tells a local cause from an unreachable origin,
// and an unreachable one leaves fetchErr as it is.
// When origin answers, the error wraps ErrFetchFailedLocally.
// For refs naming an object the repository lacks, it gives their count, the first one and the repair that keeps them.
// Otherwise it names each local branch and remote-tracking ref whose tip commit does not read,
// as a hard crash can leave one with an empty object file.
func fetchFailure(repo *gitrepo.Repo, dir string, fetchErr error) error {
	// A cancel says nothing of origin or of the local repository, and a probe after it could blame either.
	if errors.Is(fetchErr, context.Canceled) || gitexec.IsTransportFailure(fetchErr) || errors.Is(fetchErr, gitrepo.ErrFetchTransport) {
		return fetchErr
	}
	if _, err := repo.ListRemote(originRemoteName, gitrepo.RemoteQuery{Patterns: []string{"HEAD"}}); err != nil {
		return fetchErr
	}
	// A missing object is repaired by bringing it back, so it is looked for before the advice that moves a ref.
	// A failed look leaves the cause to the reads below.
	if missing, err := repo.MissingRefTips(); err == nil && len(missing) > 0 {
		return fmt.Errorf("%w: %w; %d ref(s) name an object this repository lacks and the fetch could not restore, the first %s at %s; "+
			"keep these refs: in an empty bare repository, run `git -c fetch.unpackLimit=1 fetch <origin or clone> <ref>` for each, "+
			"under the name origin or that clone gives it, from another clone when origin lacks it, "+
			"and add the .pack file under its objects/pack here with `git -C %s index-pack --stdin < <pack file>`; "+
			"delete each empty object file index-pack names and run it again; "+
			"only when no clone holds a ref's object, move that ref with `git -C %s update-ref <ref> <commit>`",
			ErrFetchFailedLocally, fetchErr, len(missing), missing[0].Name, missing[0].Object, dir, dir)
	}
	unreadable, err := unreadableTips(repo)
	if err != nil {
		return fmt.Errorf("%w: %w; the local refs could not be read: %v; run `git -C %s fsck` to find the cause", ErrFetchFailedLocally, fetchErr, err, dir)
	}
	if len(unreadable) == 0 {
		return fmt.Errorf("%w: %w; run `git -C %s fsck` to find the cause", ErrFetchFailedLocally, fetchErr, dir)
	}
	return fmt.Errorf("%w: %w; %s; move each such ref to its last intact commit with `git -C %s update-ref <ref> <commit>`, and `git -C %s fsck` names every corrupt object",
		ErrFetchFailedLocally, fetchErr, strings.Join(unreadable, "; "), dir, dir)
}

// unreadableTips names each local branch and remote-tracking ref in repo whose tip commit does not read.
// Each name comes with git's error.
func unreadableTips(repo *gitrepo.Repo) ([]string, error) {
	refs, err := repo.RefTips("refs/heads", "refs/remotes")
	if err != nil {
		return nil, err
	}
	readErrs := map[string]error{}
	var unreadable []string
	for _, ref := range refs {
		readErr, read := readErrs[ref.Object]
		if !read {
			readErr = repo.ReadCommitObject(ref.Object)
			readErrs[ref.Object] = readErr
		}
		if readErr != nil {
			unreadable = append(unreadable, fmt.Sprintf("the tip of %s, %s, does not read: %v", ref.Name, ref.Object, readErr))
		}
	}
	return unreadable, nil
}

// ReturnToPreviousTransition gives up the code tip the last transition of slug names.
// It fetches the pair's records branch.
// In the pair's records worktree it commits the run's status as the previous transition of slug on origin left it.
// The commit's Warp-SHA is the previous transition's, never the pair's code HEAD.
// It reports false, committing nothing, when origin's records branch holds fewer than two transitions of slug.
// It pushes nothing.
func ReturnToPreviousTransition(pair *lymcwd.Location, slug string) (returned bool, err error) {
	read := &codeTipSettleRead{
		pair:       pair,
		recordsDir: RecordsWorktree(pair),
		facts:      fabriccore.CodeTipSettleFacts{Slug: slug},
	}
	reader := read.reader()
	// The return reports no mutation record, so its entries go unread.
	env := newRunEnv(nil, pair, NewMutations(pair.HubPath), reader)
	snapshot, err := runRule(fabriccore.CodeTipSettleRule, fabriccore.CodeTipSettleRule(fabriccore.Snapshot{}), reader, nil, env, nil)
	if err != nil {
		return false, err
	}
	if failed, ok := fabriccore.LastFailure(snapshot); ok {
		return false, failed.Err
	}
	returned, stop := fabriccore.CodeTipSettleVerdict(snapshot)
	if stop != "" {
		return false, errors.New(stop)
	}
	return returned, nil
}

// codeTipSettleRead reads what the flow that returns a run to its previous transition asks for.
type codeTipSettleRead struct {
	pair       *lymcwd.Location
	recordsDir string
	facts      fabriccore.CodeTipSettleFacts
}

// reader returns the reader of the flow's fields.
func (s *codeTipSettleRead) reader() *snapshotReader {
	reader := newSnapshotReader(s.pair.HubPath, nil)
	reader.field(fabriccore.FieldCodeTipTransitions, func(*fabriccore.Snapshot) error { return s.readTransitions(reader) })
	reader.field(fabriccore.FieldCodeTipStatus, func(*fabriccore.Snapshot) error { return s.readStatus(reader) })
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.CodeTipSettle = s.facts })
	return reader
}

// readTransitions fetches the records branch and reads the run's two newest transitions on its upstream.
func (s *codeTipSettleRead) readTransitions(reader *snapshotReader) error {
	slug := s.facts.Slug
	repo := reader.repo(s.recordsDir)
	if _, err := originNamespaceAt(repo, s.recordsDir); err != nil {
		return err
	}
	if err := repo.Fetch(); err != nil {
		return fmt.Errorf("fetch the records branch of %q: %w", slug, err)
	}
	upstream, hasUpstream, err := reader.upstream(s.recordsDir)
	if err != nil || !hasUpstream {
		return err
	}
	commits, err := repo.Log(upstream, gitrepo.LogQuery{FirstParent: true})
	if err != nil {
		return fmt.Errorf("read the records history of %q at %s: %w", slug, upstream, err)
	}
	s.facts.HasUpstream = true
	for _, commit := range commits {
		if run, _ := fabriccore.TrailerValue(commit.Message, fabriclayout.TransitionTrailerKey); run != slug {
			continue
		}
		warpSHA, _ := fabriccore.TrailerValue(commit.Message, fabriclayout.WarpSHATrailerKey)
		s.facts.Transitions = append(s.facts.Transitions, fabriccore.CodeTipTransition{SHA: commit.SHA, WarpSHA: warpSHA})
		if len(s.facts.Transitions) == 2 {
			break
		}
	}
	return nil
}

// readStatus reads the run's status record as the previous transition left it, and its path under the pair's anchor.
// The facts must already hold two transitions.
func (s *codeTipSettleRead) readStatus(reader *snapshotReader) error {
	slug, sha := s.facts.Slug, s.facts.Transitions[1].SHA
	names, err := RepoWiredNames(s.pair)
	if err != nil {
		return fmt.Errorf("load the fabric config: %w", err)
	}
	anchor, err := treeAnchor(reader.repo(s.recordsDir), s.recordsDir, sha, names, s.pair.AnchorRel)
	if err != nil {
		return err
	}
	paths := installedRunRecordPaths.Load()
	treeRel, err := paths.TreeStatusRel(slug)
	if err != nil {
		return err
	}
	data, err := showFile(reader.repo(s.recordsDir), sha, path.Join(filepath.ToSlash(anchor), treeRel))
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

// rewindStatus writes the action's Content back as the status record of the run Slug in the verb's pair.
func rewindStatus(env *runEnv, action fabriccore.Action) error {
	pair, slug := env.location, action.Slug
	parseErr, writeErr := installedStatusCodec.Load().Rewind(action.Content,
		installedRunRecordPaths.Load().StatusFile(pair, slug), installedRunLocks.Load().StatusLock(pair, slug))
	if parseErr != nil {
		return fmt.Errorf("parse the status of %q at %s: %w", slug, action.SHA, parseErr)
	}
	if writeErr != nil {
		return fmt.Errorf("write the status of %q as the previous transition left it: %w", slug, writeErr)
	}
	return nil
}
