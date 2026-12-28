// takeover.go reads, from a records branch's fetched upstream, whether another machine took a run over.
// It also holds this machine's hand-over marks of the runs it gave up.

package fabricengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/state"
)

// ErrHandedOver is wrapped by the error of a push that was not run because this machine already handed the run over.
var ErrHandedOver = errors.New("fabricengine: the run was handed over to another machine, so nothing more is pushed for it")

// TakeoverError is the error of a rejected records push whose run origin records as taken over by another machine.
// Nothing was replayed, pushed or recorded as a failed push.
type TakeoverError struct {
	// Slug is the run the takeover entry names.
	Slug string
	// Entry is the takeover entry origin holds for the run.
	Entry fabriclayout.TakeoverEntry
	// RecordsWorktree is the records worktree whose push met the entry.
	RecordsWorktree string
}

// Error names the run and the machine that took it over, and the way forward.
func (e *TakeoverError) Error() string {
	return fmt.Sprintf("fabricengine: the run %q was taken over by machine %q (adopt subject %q, at %s), so the records at %s are not pushed from here; way forward: this machine hands the run over, and `lym adopt` takes it back",
		e.Slug, e.Entry.Machine, e.Entry.Subject, e.Entry.At, e.RecordsWorktree)
}

// TakeoversError is the error of a rejected push of the prime's records that met takeover entries of runs.
// Nothing was replayed, pushed or recorded as a failed push.
type TakeoversError struct {
	// Takeovers holds one *TakeoverError per taken-over run, in the order the runs' unpushed commits were made.
	Takeovers []*TakeoverError
}

// Error joins the error of each taken-over run.
func (e *TakeoversError) Error() string {
	messages := make([]string, 0, len(e.Takeovers))
	for _, takeover := range e.Takeovers {
		messages = append(messages, takeover.Error())
	}
	return strings.Join(messages, "; ")
}

// ErrTakeoverPassOwed is wrapped by the error of a push of the prime's records whose takeover read failed.
// Nothing was replayed or pushed,
// and the push is owed: the next attempt reads every takeover again.
var ErrTakeoverPassOwed = errors.New("fabricengine: the takeover read of the prime's records push failed, so the push is owed")

// isTakeoverStop reports whether err stopped a push because of a takeover, a hand-over or a failed takeover read.
func isTakeoverStop(err error) bool {
	var takeover *TakeoverError
	var takeovers *TakeoversError
	return errors.As(err, &takeover) || errors.As(err, &takeovers) ||
		errors.Is(err, ErrHandedOver) || errors.Is(err, ErrTakeoverPassOwed)
}

// ReadHandOverMark reads this machine's hand-over mark of slug, accepting keys the mark does not declare.
// An absent mark reads not found.
func ReadHandOverMark(hubPath, slug string) (mark fabriclayout.HandOverMark, found bool, err error) {
	path := fabriclayout.HandOverMarkPath(hubPath, slug)
	mark, found, err = state.ReadJSON[fabriclayout.HandOverMark](path, path+".lock")
	if err != nil {
		return fabriclayout.HandOverMark{}, false, fmt.Errorf("fabricengine: read the hand-over mark of %q: %w", slug, err)
	}
	return mark, found, nil
}

// HandOverMarkStands reports whether this machine's hand-over mark of the run slug still holds.
// pair is the run's pair, whose worktrees may be gone.
// here names this machine and is asked only when there is a mark to judge.
// A mark from before this machine took the run back, by the takeover entry of the pair's fetched records, is stale:
// it is removed and does not stand, while a mark a hand-over writes during the call stands.
// With the pair's records worktree gone, the mark stands unjudged.
// It reports true beside the error when a mark could not be judged, or a stale mark could not be removed.
// It reports false beside the error when the mark does not read.
func HandOverMarkStands(pair *lymcwd.Location, slug string, here func() (fabriclayout.MachineNames, error)) (bool, error) {
	stands, stale, err := JudgeHandOverMark(pair, slug, here)
	if stale == nil {
		return stands, err
	}
	unchanged := func() (bool, error) { return handOverMarkUnchanged(pair.HubPath, slug, *stale) }
	if err := dropHandOverMarkIf(pair.HubPath, slug, unchanged); err != nil {
		return true, fmt.Errorf("fabricengine: remove the stale hand-over mark of %q: %w", slug, err)
	}
	_, found, err := ReadHandOverMark(pair.HubPath, slug)
	return found, err
}

// JudgeHandOverMark reports whether this machine's hand-over mark of the run slug still holds, and removes nothing.
// pair is the run's pair, whose worktrees may be gone.
// here names this machine and is asked only when there is a mark to judge.
// A mark from before this machine took the run back, by the takeover entry of the pair's fetched records, is stale:
// it does not stand and is returned in stale, which is nil otherwise.
// With the pair's records worktree gone, the mark stands unjudged.
// It reports true beside the error when a mark could not be judged.
// It reports false beside the error when the mark does not read.
func JudgeHandOverMark(pair *lymcwd.Location, slug string, here func() (fabriclayout.MachineNames, error)) (stands bool, stale *fabriclayout.HandOverMark, err error) {
	mark, found, err := ReadHandOverMark(pair.HubPath, slug)
	if err != nil || !found {
		return false, nil, err
	}
	records := RecordsWorktree(pair)
	if !pathPresent(records) {
		return true, nil, nil
	}
	entry, found, err := ReadUpstreamTakeover(pair, records, slug)
	if err != nil {
		return true, nil, fmt.Errorf("fabricengine: judge the hand-over mark of %q: %w", slug, err)
	}
	if !found {
		return true, nil, nil
	}
	names, err := here()
	if err != nil {
		return true, nil, fmt.Errorf("fabricengine: judge the hand-over mark of %q: %w", slug, err)
	}
	if !fabriccore.HandOverMarkStale(mark, entry, names) {
		return true, nil, nil
	}
	return false, &mark, nil
}

// ReadUpstreamTakeover reads the takeover entry of the run slug at a fetched upstream tip.
// The tip is that of the records worktree at weftPath.
// The entry comes from the run's status file under the anchor that tip records.
// It reports found false when the worktree has no upstream, or the tip holds no record or no takeover entry.
// l is any location of the hub.
func ReadUpstreamTakeover(l *lymcwd.Location, weftPath, slug string) (entry fabriclayout.TakeoverEntry, found bool, err error) {
	if err := refuseUnsuppliedSeams(fabriccore.SeamRunRecordPaths, fabriccore.SeamStatusCodec); err != nil {
		return fabriclayout.TakeoverEntry{}, false, err
	}
	weft := newSnapshotReader(l.HubPath, nil).repo(weftPath)
	upstream, hasUpstream, err := upstreamSHAAt(weft, weftPath)
	if err != nil || !hasUpstream {
		return fabriclayout.TakeoverEntry{}, false, err
	}
	status, statusPath, found, err := originStatusBytesAtTip(weft, l, weftPath, upstream, slug)
	if err != nil || !found {
		return fabriclayout.TakeoverEntry{}, false, err
	}
	entry, found, err = installedStatusCodec.Load().Takeover(status)
	if err != nil {
		return fabriclayout.TakeoverEntry{}, false, fmt.Errorf("parse %s at %s in %s: %w", statusPath, upstream, weftPath, err)
	}
	return entry, found, nil
}

// takeoverStop judges, from the fetched tip of the records branch, whether another machine took over the run slug.
// It returns nil for a zero here or an empty slug.
// A takeover returns a *TakeoverError, which wraps ErrHandedOver when this machine's hand-over mark names that machine.
func takeoverStop(l *lymcwd.Location, weftPath, slug string, here fabriclayout.MachineNames) error {
	if here.IsZero() || slug == "" {
		return nil
	}
	facts, verdict, err := judgeUpstreamTakeover(l, weftPath, slug, here)
	if err != nil {
		return err
	}
	switch verdict {
	case fabriccore.TakeoverHandedOver:
		return fmt.Errorf("%w: machine %q holds the run %q", ErrHandedOver, facts.Entry.Machine, slug)
	case fabriccore.TakeoverPending:
		return &TakeoverError{Slug: slug, Entry: facts.Entry, RecordsWorktree: weftPath}
	}
	return nil
}

// judgeUpstreamTakeover returns the takeover verdict on the run slug for the machine here, and the facts behind it.
// It judges from the fetched upstream tip of the records worktree at weftPath.
func judgeUpstreamTakeover(l *lymcwd.Location, weftPath, slug string, here fabriclayout.MachineNames) (fabriccore.TakeoverFacts, fabriccore.TakeoverVerdict, error) {
	facts := fabriccore.TakeoverFacts{Slug: slug, Here: here}
	for {
		switch verdict := fabriccore.JudgeTakeover(facts); verdict {
		case fabriccore.TakeoverReadEntry:
			entry, found, err := ReadUpstreamTakeover(l, weftPath, slug)
			if err != nil {
				return facts, "", err
			}
			facts.EntryRead, facts.EntryFound, facts.Entry = true, found, entry
		case fabriccore.TakeoverReadMark:
			mark, found, err := ReadHandOverMark(l.HubPath, slug)
			if err != nil {
				return facts, "", err
			}
			facts.MarkRead, facts.MarkFound, facts.Mark = true, found, mark
		default:
			return facts, verdict, nil
		}
	}
}

// primeTakeovers reads the takeover entry of each run in ahead from the fetched upstream tip of the prime's records.
// A taken-over run whose hand-over mark names the entry's machine is listed in handedOver;
// any other taken-over run is returned in pending.
func primeTakeovers(l *lymcwd.Location, weftPath string, ahead []string, here fabriclayout.MachineNames) (pending []*TakeoverError, handedOver []string, err error) {
	for _, slug := range ahead {
		facts, verdict, err := judgeUpstreamTakeover(l, weftPath, slug, here)
		if err != nil {
			return nil, nil, err
		}
		switch verdict {
		case fabriccore.TakeoverHandedOver:
			handedOver = append(handedOver, slug)
		case fabriccore.TakeoverPending:
			pending = append(pending, &TakeoverError{Slug: slug, Entry: facts.Entry, RecordsWorktree: weftPath})
		}
	}
	return pending, handedOver, nil
}

// primePushTakeovers reads the takeovers a push of the prime's records branch at weftPath meets, after its fetch.
// It returns the runs already handed over.
// A pending takeover returns a *TakeoversError holding every pending one.
// A failed read returns an error wrapping ErrTakeoverPassOwed.
func primePushTakeovers(weft *gitrepo.Repo, l *lymcwd.Location, weftPath, runSlug string, here fabriclayout.MachineNames) (handedOver []string, err error) {
	trailers, err := unpushedTransitionSlugs(weft, weftPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTakeoverPassOwed, err)
	}
	pending, handedOver, err := primeTakeovers(l, weftPath, fabriccore.TakeoverSlugs(trailers, runSlug), here)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTakeoverPassOwed, err)
	}
	if len(pending) > 0 {
		return nil, &TakeoversError{Takeovers: pending}
	}
	return handedOver, nil
}

// unpushedTransitionSlugs returns the slug each Run-Transition trailer names.
// It covers the commits at weftPath that its upstream lacks, oldest first.
// A commit with no trailer gives an empty value,
// and a branch with no upstream names none.
func unpushedTransitionSlugs(repo *gitrepo.Repo, weftPath string) ([]string, error) {
	upstream, hasUpstream, err := upstreamSHAAt(repo, weftPath)
	if err != nil || !hasUpstream {
		return nil, err
	}
	head, err := repo.CurrentSHA()
	if err != nil {
		return nil, err
	}
	commits, err := repo.CommitsNotIn(head, upstream)
	if err != nil {
		return nil, err
	}
	slices.Reverse(commits)
	var slugs []string
	for _, sha := range commits {
		detail, err := repo.CommitDetail(sha)
		if err != nil {
			return nil, err
		}
		slug, _ := fabriccore.TrailerValue(detail.Message, fabriclayout.TransitionTrailerKey)
		slugs = append(slugs, slug)
	}
	return slugs, nil
}

// warpLocationOfRecords returns the location of the code worktree paired with the records worktree at weftPath.
// weftPath must name a weft sibling worktree.
func warpLocationOfRecords(weftPath string) (*lymcwd.Location, error) {
	warpSlug, ok := fabriclayout.WeftWarpSlug(filepath.Base(weftPath))
	if !ok {
		return nil, fmt.Errorf("fabricengine: %s is no weft sibling worktree", weftPath)
	}
	return lymcwd.ResolveWorktree(filepath.Join(filepath.Dir(weftPath), warpSlug))
}
