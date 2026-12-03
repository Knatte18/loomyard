// upstreamrun.go reads a pair's run status and anchor from the tree of its weft's fetched upstream tip.
// A checked-out status goes stale when the weft stops taking its upstream in over a marker change.
// Reading the upstream tip does not.

package fabricengine

import (
	"fmt"
	"path"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// UpstreamAnchor returns the anchor the tree of the pair's weft's fetched upstream tip records.
// found is false when the weft has no upstream.
// A tip that records no marker answers with the anchor its content implies.
// When that tree holds none of names, the pair's own anchor stands in.
func UpstreamAnchor(pair *lymcwd.Location, names []string) (anchor string, found bool, err error) {
	weftPath := RecordsWorktreePath(pair, pair.WorktreeName)
	weft := newSnapshotReader(pair.HubPath, nil).repo(weftPath)
	upstream, hasUpstream, err := upstreamSHAAt(weft, weftPath)
	if err != nil || !hasUpstream {
		return "", false, err
	}
	anchor, err = treeAnchor(weft, weftPath, upstream, names, pair.AnchorRel)
	if err != nil {
		return "", false, err
	}
	return anchor, true, nil
}

// UpstreamRunUnfinished reports whether the pair's own run status names an unfinished run.
// The status is read from the tree of the weft's fetched upstream tip.
// A run is unfinished when its status holds a state other than done; a tree with no status reads as finished.
// The status sits under the anchor the tip's own marker names; a tip that records none uses the pair's anchor.
// It is read from the pair's slug directory.
// A weft with no fetched upstream is read at HEAD.
// names are the wired names the tip's anchor is derived from.
func UpstreamRunUnfinished(pair *lymcwd.Location, names []string) (unfinished bool, err error) {
	if err := refuseUnsuppliedSeams(fabriccore.SeamRunRecordPaths, fabriccore.SeamStatusCodec); err != nil {
		return false, err
	}
	weftPath := RecordsWorktreePath(pair, pair.WorktreeName)
	weft := newSnapshotReader(pair.HubPath, nil).repo(weftPath)
	tip := "HEAD"
	if upstream, hasUpstream, err := upstreamSHAAt(weft, weftPath); err != nil {
		return false, err
	} else if hasUpstream {
		tip = upstream
	}
	anchor, err := treeAnchor(weft, weftPath, tip, names, pair.AnchorRel)
	if err != nil {
		return false, err
	}

	statusRel, err := installedRunRecordPaths.Load().TreeStatusRel(pair.WorktreeName)
	if err != nil {
		return false, err
	}
	statusPath := path.Join(filepath.ToSlash(anchor), statusRel)
	data, err := showFile(weft, tip, statusPath)
	if err != nil {
		return false, fmt.Errorf("read %s at %s in %s: %w", statusPath, tip, weftPath, err)
	}
	if data == nil {
		return false, nil
	}
	unfinished, err = installedStatusCodec.Load().Unfinished(data)
	if err != nil {
		return false, fmt.Errorf("parse %s at %s in %s: %w", statusPath, tip, weftPath, err)
	}
	return unfinished, nil
}
