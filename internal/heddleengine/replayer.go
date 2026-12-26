// replayer.go holds heddle's Bolt replayer: the by-entry merge of a local heddle.json commit onto origin's store.
// It then renders every file heddle shows at the Bolt checkout's root afresh.

package heddleengine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/entrymerge"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// Replayer is heddle's Bolt replayer, named heddle.
// It claims the store file and every file heddle renders at the Bolt root, and is no run ledger.
// The zero value renders those files afresh on every replay.
type Replayer struct {
	// KeepsPages reports whether the rendered files of the Bolt checkout at boltDir stay as they stand; nil keeps none.
	KeepsPages func(boltDir string) bool
}

var _ fabricengine.BoltReplayer = Replayer{}

// Name returns the replayer's registry name.
func (Replayer) Name() string { return "heddle" }

// Claims reports whether path, a Bolt-root-relative slash path, is the store file or a file heddle renders there.
// The lym override file is left unclaimed, since its entries carry no order or targets for the by-entry merge.
func (Replayer) Claims(path string) bool {
	return path == FileName || slices.ContainsFunc(BoltFiles(), func(file BoltFile) bool { return file.Name == path })
}

// entryFields is the merge's table over Entry, keyed by slug.
// Unknown keys are not fields: they stay as origin holds them.
var entryFields = entrymerge.Table[Entry]{
	Key: func(e Entry) string { return e.Slug },
	Fields: []entrymerge.Field[Entry]{
		{Name: "text", Get: func(e Entry) any { return e.Text }, Set: func(dst *Entry, src Entry) { dst.Text = src.Text }},
		{Name: "order", Get: func(e Entry) any { return e.Order }, Set: func(dst *Entry, src Entry) { dst.Order = src.Order }},
		{Name: "targets", Get: func(e Entry) any {
			if e.Targets == nil {
				return []string{}
			}
			return e.Targets
		}, Set: func(dst *Entry, src Entry) { dst.Targets = slices.Clone(src.Targets) }},
		{Name: "when", Get: func(e Entry) any { return conditionText(e.When) }, Set: func(dst *Entry, src Entry) { dst.When = src.When }},
	},
}

// replayRun is the state of one Apply.
// It holds origin's store, the merge base, the findings so far, and whether a change has applied.
type replayRun struct {
	store   Store
	base    Store
	result  fabriclayout.ReplayResult
	applied bool
}

// Apply re-applies the request's heddle.json commit onto origin's store in req.Dir by entry.
// It reports the changes it loses and the entries it refuses.
// A changed entry merges field by field, and origin wins a field both sides changed.
// An added entry is appended unless origin added the slug too.
// A removed entry is dropped only while origin still holds it as the commit's parent did.
// A change to an entry origin no longer holds is reported lost.
// An invalid entry is reported refused and the rest of the commit still lands.
// Every unknown key stays as origin holds it, and no store is written when no change survived.
// It then renders every file heddle shows at the Bolt root from what origin now holds, unless KeepsPages keeps them.
// So the commit's own copies never land, and a replay that changed neither the store nor any of those files is empty.
// The caller must hold the Bolt write and push locks, since Apply takes no lock.
func (r Replayer) Apply(req fabriclayout.ReplayRequest) (fabriclayout.ReplayResult, error) {
	var baseBytes, parentBytes, commitBytes []byte
	for _, file := range req.Files {
		if file.Path == FileName {
			baseBytes, parentBytes, commitBytes = file.Base, file.Before, file.After
		}
	}
	base, err := Decode(baseBytes)
	if err != nil {
		return fabriclayout.ReplayResult{}, fmt.Errorf("merge base %s: %w", FileName, err)
	}
	parent, err := Decode(parentBytes)
	if err != nil {
		return fabriclayout.ReplayResult{}, fmt.Errorf("parent %s: %w", FileName, err)
	}
	commit, err := Decode(commitBytes)
	if err != nil {
		return fabriclayout.ReplayResult{}, fmt.Errorf("commit %s: %w", FileName, err)
	}
	origin, err := Load(req.Dir)
	if err != nil {
		return fabriclayout.ReplayResult{}, err
	}

	run := &replayRun{store: origin, base: base}
	run.store.Entries = slices.Clone(origin.Entries)
	for _, entry := range commit.Entries {
		if before, existed := parent.Get(entry.Slug); existed {
			run.changeEntry(before, entry)
		} else {
			run.addEntry(entry)
		}
	}
	for _, before := range parent.Entries {
		if _, kept := commit.Get(before.Slug); !kept {
			run.removeEntry(before)
		}
	}

	if run.applied {
		if err := Save(req.Dir, run.store); err != nil {
			return fabriclayout.ReplayResult{}, fmt.Errorf("save %s: %w", FileName, err)
		}
	}
	rendered := false
	if r.KeepsPages == nil || !r.KeepsPages(req.Dir) {
		if rendered, err = renderReplayedPages(req.Dir); err != nil {
			return fabriclayout.ReplayResult{}, err
		}
	}
	run.result.Empty = !run.applied && !rendered
	return run.result, nil
}

// renderReplayedPages renders every file heddle shows at the root of boltDir and reports whether any of them changed.
func renderReplayedPages(boltDir string) (bool, error) {
	rendered := false
	for _, file := range BoltFiles() {
		changed, err := file.Render(boltDir)
		if err != nil {
			return false, fmt.Errorf("render %s: %w", file.Name, err)
		}
		rendered = rendered || changed
	}
	return rendered, nil
}

// lost adds a lost finding for entry's field to the result, with its reason and local value.
func (r *replayRun) lost(entry, field, reason, local string) {
	r.result.Lost = append(r.result.Lost, fabriclayout.ReplayFinding{Entry: entry, Field: field, Reason: reason, Local: local})
}

// refuse adds a refused finding for entry's field to the result, with err's text as its reason.
func (r *replayRun) refuse(entry, field string, err error) {
	r.result.Refused = append(r.result.Refused, fabriclayout.ReplayFinding{Entry: entry, Field: field, Reason: err.Error()})
}

// originIndex returns the index of the entry origin holds under slug, or -1.
func (r *replayRun) originIndex(slug string) int {
	return slices.IndexFunc(r.store.Entries, func(entry Entry) bool { return entry.Slug == slug })
}

// changeEntry applies the fields commit changed against before onto origin's entry.
// A field origin already holds is skipped.
// A field origin moved to a third value is reported lost.
// An entry origin no longer holds is reported lost.
func (r *replayRun) changeEntry(before, commit Entry) {
	if len(entryFields.Changed(before, commit)) == 0 {
		return
	}
	index := r.originIndex(commit.Slug)
	if index < 0 {
		r.lost(commit.Slug, "", "origin does not hold the entry", "")
		return
	}
	origin := r.store.Entries[index]
	origin.Targets = slices.Clone(origin.Targets)
	base, _ := r.base.Get(commit.Slug)
	merged, applied, losses := entryFields.Change(base, before, origin, commit)
	for _, loss := range losses {
		r.lost(loss.Entry, loss.Field, loss.Reason, loss.Local)
	}
	if len(applied) == 0 {
		return
	}
	if err := ValidateEntry(merged); err != nil {
		r.refuse(commit.Slug, strings.Join(applied, ", "), err)
		return
	}
	r.store.Entries[index] = merged
	r.applied = true
}

// addEntry appends commit's entry when origin holds none under its slug.
// Where origin holds one, each field the commit's entry carries differently is reported lost.
func (r *replayRun) addEntry(commit Entry) {
	if index := r.originIndex(commit.Slug); index >= 0 {
		for _, clash := range entryFields.AddClash(r.store.Entries[index], commit) {
			r.lost(clash.Entry, clash.Field, clash.Reason, clash.Local)
		}
		return
	}
	if err := ValidateEntry(commit); err != nil {
		r.refuse(commit.Slug, "", err)
		return
	}
	r.store.Entries = append(r.store.Entries, commit)
	r.applied = true
}

// removeEntry drops before's entry from origin's store while origin still holds it as the commit's parent did.
// An entry origin changed is kept and reported lost, and one origin already dropped needs nothing.
func (r *replayRun) removeEntry(before Entry) {
	index := r.originIndex(before.Slug)
	if index < 0 {
		return
	}
	if !entryFields.Same(r.store.Entries[index], before) {
		r.lost(before.Slug, "", "origin changed the entry this commit removes", "")
		return
	}
	r.store.Entries = slices.Delete(r.store.Entries, index, index+1)
	r.applied = true
}
