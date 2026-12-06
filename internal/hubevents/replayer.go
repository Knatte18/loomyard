// replayer.go holds the Bolt replayer of the event record and the web log.
// It merges a local commit of either file onto origin's by line id, and renders digest.md from the merged record.

package hubevents

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
)

// Replayer is the Bolt replayer of the event record and the web log, named hubevents.
// It holds no state, claims the two files and digest.md, and is no run ledger.
type Replayer struct{}

var _ fabricengine.BoltReplayer = Replayer{}

// Name returns the replayer's registry name.
func (Replayer) Name() string { return "hubevents" }

// Claims reports whether path, a Bolt-root-relative slash path, is the event record, the web log or digest.md.
func (Replayer) Claims(path string) bool {
	return path == FileRel || path == WebLogFileRel || path == DigestFileRel
}

// Apply merges the request's commit of the event record and of the web log onto origin's copies in req.Dir.
// It merges each file by line id:
// a merged file holds origin's lines, plus the lines the commit added, less the lines the commit pruned.
// The lines are ordered by time and then id;
// a line that does not decode stays as origin holds it.
// When the event record changed, it then renders digest.md from the merged record.
// The commit's own digest.md is never applied.
// A digest that does not write is logged and fails nothing, and the next append or replay renders it again.
// It writes nothing, and reports empty, when origin already holds what the commit changed.
// It loses and refuses nothing, and takes no lock, since its caller holds the Bolt's write and push locks.
func (Replayer) Apply(req fabriclayout.ReplayRequest) (fabriclayout.ReplayResult, error) {
	empty := true
	for _, file := range []recordFile{eventRecordFile, webLogFile} {
		var parentBytes, commitBytes []byte
		for _, replayed := range req.Files {
			if replayed.Path == file.rel {
				parentBytes, commitBytes = replayed.Before, replayed.After
			}
		}
		path := filepath.Join(req.Dir, filepath.FromSlash(file.rel))
		merged, changed, err := mergeByLineID(path, parentBytes, commitBytes)
		if err != nil {
			return fabriclayout.ReplayResult{}, fmt.Errorf("replay %s: %w", file.rel, err)
		}
		if !changed {
			continue
		}
		empty = false
		if err := fsx.AtomicWriteBytes(path, encodeLines(merged)); err != nil {
			return fabriclayout.ReplayResult{}, fmt.Errorf("write %s: %w", file.rel, err)
		}
		if file.digest {
			if err := writeDigestFile(req.Dir, merged); err != nil {
				logger.Warn("hubevents: digest.md was not rendered", "bolt", req.Dir, "error", err)
			}
		}
	}
	return fabriclayout.ReplayResult{Empty: empty}, nil
}

// mergeByLineID merges a commit of the record file at path onto origin's copy standing there, by line id.
// parentBytes and commitBytes are the file before and after the commit.
// It returns the merged lines in time and then id order, and reports whether they differ from origin's.
func mergeByLineID(path string, parentBytes, commitBytes []byte) ([]line, bool, error) {
	parentIDs := lineIDs(parseLines(parentBytes))
	commitLines := parseLines(commitBytes)
	commitIDs := lineIDs(commitLines)

	_, origin, err := readLines(path)
	if err != nil {
		return nil, false, fmt.Errorf("read origin's copy: %w", err)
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
	if changed {
		sortLines(merged)
	}
	return merged, changed, nil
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
