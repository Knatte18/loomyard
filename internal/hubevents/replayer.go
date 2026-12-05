// replayer.go holds the event record's Bolt replayer: the by-line-id merge of a local record commit onto origin's record,
// and the render of digest.md from the merged record.

package hubevents

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
)

// Replayer is the event record's Bolt replayer, named hubevents.
// It holds no state, claims the record file and digest.md, and is no run ledger.
type Replayer struct{}

var _ fabricengine.BoltReplayer = Replayer{}

// Name returns the replayer's registry name.
func (Replayer) Name() string { return "hubevents" }

// Claims reports whether path, a Bolt-root-relative slash path, is the event record or digest.md.
func (Replayer) Claims(path string) bool { return path == FileRel || path == DigestFileRel }

// Apply merges the request's record commit onto origin's record in req.Dir by line id.
// The merged record holds origin's lines, plus the lines the commit added, less the lines the commit pruned.
// The lines are ordered by time and then id;
// a line that does not decode stays as origin holds it.
// It then renders digest.md from the merged record; the commit's own digest.md is never applied.
// A digest that does not write is logged and fails nothing, and the next append or replay renders it again.
// It writes nothing, and reports empty, when origin already holds what the commit changed.
// It loses and refuses nothing, and takes no lock, since its caller holds the Bolt's write and push locks.
func (Replayer) Apply(req fabriclayout.ReplayRequest) (fabriclayout.ReplayResult, error) {
	var parentBytes, commitBytes []byte
	for _, file := range req.Files {
		if file.Path == FileRel {
			parentBytes, commitBytes = file.Before, file.After
		}
	}
	parentIDs := lineIDs(parseLines(parentBytes))
	commitLines := parseLines(commitBytes)
	commitIDs := lineIDs(commitLines)

	path := FilePath(req.Dir)
	_, origin, err := readLines(path)
	if err != nil {
		return fabriclayout.ReplayResult{}, fmt.Errorf("read origin's %s: %w", FileRel, err)
	}
	originIDs := lineIDs(origin)

	changed := false
	var merged []line
	for _, l := range origin {
		if l.decoded && parentIDs[l.event.ID] && !commitIDs[l.event.ID] {
			changed = true
			continue
		}
		merged = append(merged, l)
	}
	for _, l := range commitLines {
		if l.decoded && !parentIDs[l.event.ID] && !originIDs[l.event.ID] {
			merged = append(merged, l)
			changed = true
		}
	}
	if !changed {
		return fabriclayout.ReplayResult{Empty: true}, nil
	}
	sortLines(merged)
	if err := fsx.AtomicWriteBytes(path, encodeLines(merged)); err != nil {
		return fabriclayout.ReplayResult{}, fmt.Errorf("write %s: %w", FileRel, err)
	}
	if err := writeDigestFile(req.Dir, merged); err != nil {
		logger.Warn("hubevents: digest.md was not rendered", "bolt", req.Dir, "error", err)
	}
	return fabriclayout.ReplayResult{}, nil
}

// lineIDs returns the set of ids the decoded lines carry.
func lineIDs(lines []line) map[string]bool {
	ids := map[string]bool{}
	for _, l := range lines {
		if l.decoded {
			ids[l.event.ID] = true
		}
	}
	return ids
}
