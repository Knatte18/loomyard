// anchorstop.go defines the stop a weft raises when its anchor marker differs from its upstream's or is left empty.
// The weft pull, the fast-forward behind a landing and the replaying push stop rather than cross an anchor change.

package fabricengine

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// ErrAnchorChange is wrapped by every stop that keeps a weft from crossing an anchor change.
// It also covers a weft whose marker it cannot read.
var ErrAnchorChange = errors.New("fabricengine: weft anchor marker change")

// AnchorStopError is the stop of a weft operation that would have crossed an anchor change.
// Reason says what differs, and WayForward names the commands that settle it.
// It reports errors.Is(err, ErrAnchorChange),
// and its message is the reason alone: a caller adds the way forward where it prints one.
type AnchorStopError struct {
	Reason     string
	WayForward string
}

// Error returns the reason of the stop.
func (e *AnchorStopError) Error() string {
	return "fabricengine: " + e.Reason
}

// Unwrap returns ErrAnchorChange, so errors.Is sees every anchor stop as one.
func (e *AnchorStopError) Unwrap() error {
	return ErrAnchorChange
}

// weftStop returns the stop as a *WeftStopError for branch, whose Err wraps ErrAnchorChange.
func (e *AnchorStopError) weftStop(branch string) *WeftStopError {
	return &WeftStopError{
		Branch:     branch,
		Err:        fmt.Errorf("%w: %s", ErrAnchorChange, e.Reason),
		WayForward: e.WayForward,
	}
}

// weftAnchorStop compares the anchor of the weft at head with the anchor at upstream, each read by treeAnchor.
// It stops when upstream has commits head lacks and the two anchors differ:
// taking upstream in, by fast-forward or by replay, would leave a marker other than the checked-out one;
// or it would carry local commits across a marker change.
// A head that already contains upstream never stops, so a re-anchor not yet pushed goes through.
// wantAnchor is the anchor that settles the stop:
// upstream's when head's anchor equals the merge base's, since only upstream moved it, and head's otherwise.
// With reset, for a caller that replaces the checked-out tree with upstream's, ancestry is ignored:
// any difference between the two anchors stops, and wantAnchor is upstream's.
// repo is the handle on weftPath.
func weftAnchorStop(repo *gitrepo.Repo, weftPath, head, upstream string, names []string, fallback string, reset bool) (wantAnchor string, stop bool, err error) {
	headSHA, err := repo.ResolveSHA(head)
	if err != nil {
		return "", false, err
	}
	upstreamSHA, err := repo.ResolveSHA(upstream)
	if err != nil {
		return "", false, err
	}

	headAnchor, err := treeAnchor(repo, weftPath, headSHA, names, fallback)
	if err != nil {
		return "", false, err
	}
	upstreamAnchor, err := treeAnchor(repo, weftPath, upstreamSHA, names, fallback)
	if err != nil {
		return "", false, err
	}

	facts := fabriccore.AnchorStopFacts{HeadAnchor: headAnchor, UpstreamAnchor: upstreamAnchor, Reset: reset}
	for {
		want, stop, next := fabriccore.WeftAnchorStop(facts)
		switch next {
		case fabriccore.FieldAnchorTaken:
			taken, err := repo.CommitsNotIn(upstreamSHA, headSHA)
			if err != nil {
				return "", false, err
			}
			facts.TakenRead, facts.Taken = true, len(taken)
		case fabriccore.FieldAnchorBase:
			baseSHA, err := repo.MergeBase(headSHA, upstreamSHA)
			if err != nil {
				return "", false, err
			}
			if facts.BaseAnchor, err = treeAnchor(repo, weftPath, baseSHA, names, fallback); err != nil {
				return "", false, err
			}
			facts.BaseRead = true
		default:
			return want, stop, nil
		}
	}
}

// emptyMarkerStop returns the stop for a weft worktree whose marker file is present but blank, and nil when it is not.
// Its way forward is the refusal's own: restore the committed marker, or write the anchor and commit it.
// weft is the handle on weftPath.
func emptyMarkerStop(weft *gitrepo.Repo, weftPath string) *AnchorStopError {
	err := refuseEmptyOwnMarker(weft, weftPath)
	if err == nil {
		return nil
	}
	return &AnchorStopError{
		Reason:     fmt.Sprintf("the weft's %s is empty", lymcwd.AnchorFileName),
		WayForward: err.Error(),
	}
}

// refuseDropLocalAnchorChange refuses to move the weft at weftPath onto origin's tracking tip while the anchors differ.
// A local weft ahead of origin with a re-anchor not yet pushed differs as well, since the comparison ignores ancestry.
// An empty own marker is refused first.
// Both refusals wrap ErrAnchorChange.
// The second refusal names the anchor change and says to re-run the same adopt;
// the pair may be a moved run that no adopt names.
// The takeover of a run is its caller.
// weft is the handle on weftPath.
func refuseDropLocalAnchorChange(weft *gitrepo.Repo, l *lymcwd.Location, slug, weftPath, tracking string) error {
	if stop := emptyMarkerStop(weft, weftPath); stop != nil {
		return fmt.Errorf("%w: %s", stop, stop.WayForward)
	}
	pair, err := lymcwd.NamedWorktree(l.HubPath, slug)
	if err != nil {
		return err
	}
	names, err := RepoWiredNames(pair)
	if err != nil {
		return fmt.Errorf("load the wired names to compare anchor markers: %w", err)
	}
	want, stop, err := weftAnchorStop(weft, weftPath, "HEAD", tracking, names, pair.AnchorRel, true)
	if err != nil || !stop {
		return err
	}
	return fmt.Errorf("%w: %s", ErrAnchorChange, fabriccore.DropLocalAnchorChangeMessage(slug, want))
}

// upstreamAnchorStop compares the weft worktree at weftPath, as checked out, with the upstream tip upstream.
// The fallback anchor and the wired names come from the weft's pair.
// codeWorktree is the pair's code worktree root, whose anchored directory the way forward runs in.
// It returns nil when the weft may take upstream in.
// weft is the handle on weftPath.
func upstreamAnchorStop(weft *gitrepo.Repo, weftPath, codeWorktree, upstream string) (*AnchorStopError, error) {
	slug, ok := fabriclayout.WeftWarpSlug(filepath.Base(weftPath))
	if !ok {
		return nil, fmt.Errorf("fabricengine: %s is no weft sibling worktree", weftPath)
	}
	pair, err := lymcwd.NamedWorktree(filepath.Dir(weftPath), slug)
	if err != nil {
		return nil, err
	}
	names, err := RepoWiredNames(pair)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: load the wired names to compare anchor markers: %w", err)
	}
	want, stop, err := weftAnchorStop(weft, weftPath, "HEAD", upstream, names, pair.AnchorRel, false)
	if err != nil || !stop {
		return nil, err
	}
	reason, wayForward := fabriccore.UpstreamAnchorStopWords(slug, want, lymVerbDir(codeWorktree))
	return &AnchorStopError{Reason: reason, WayForward: wayForward}, nil
}
