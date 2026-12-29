// landnotice.go implements the landing notice for a run seen ahead of its Land row that lands or ends without landing:
// one line to the nearest live orch, or for a landing line under the batched report a batched event in its place.
// It goes when beam.land_notice read on for the run.
// It goes whatever that reads for a landed motif run, a run that ended as a dossier and an empty landing.

package dobbyengine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/logger"
)

// landingCommitWidth is how many leading characters of the landing commit the notice names.
const landingCommitWidth = 12

// LandNoticeState is dobby's memory of one run for its landing notice, kept until the notice is settled.
// Dobby first sees the run ahead of its Land row.
type LandNoticeState struct {
	// Requested reports whether beam.land_notice read on for the run at the last tick that read it.
	Requested bool `json:"requested,omitempty"`
	// Read reports whether beam.land_notice was read for the run at least once.
	// A run past Land that was never read is read again at each tick, and its notice stays undecided until a read succeeds.
	Read bool `json:"read,omitempty"`
	// Line is the notice decided and not yet posted, posted again at each tick until a post succeeds.
	Line string `json:"line,omitempty"`
	// Class is the event class of the decided line, landing or hand-back.
	// It is hand-back for a run that ended without landing, a Sketch line, a dossier line and an empty landing's line.
	// A memory an older binary wrote holds none: its line wakes the orch and its event records no class.
	Class string `json:"class,omitempty"`
	// ClearOwed is set only by a state record an older binary wrote, once it had posted the run's line.
	// This binary never sets it; a run past Land that holds it owes nothing and is forgotten.
	ClearOwed bool `json:"clear_owed,omitempty"`
}

// owed reports whether the memory holds a decided notice still to post.
func (s LandNoticeState) owed() bool {
	return s.Line != ""
}

// read reports whether beam.land_notice was read for the run.
// A memory an older binary wrote holds a reading once it holds a request.
func (s LandNoticeState) read() bool {
	return s.Read || s.Requested
}

// landNotices remembers each listed run ahead of its Land row with whether beam.land_notice reads on for it.
// It decides the notice of each remembered run now past its Land row, then posts every owed line.
// What fails to post is kept for the next tick.
// The reading of beam.land_notice comes from Deps.LandNotice.
// A failed read keeps the run's last reading and is logged once per episode.
// A run past Land that was never read is read again at each tick, and its notice waits for a read to succeed.
// The memory of a run set aside because its records do not read stays as it is.
func (d *daemon) landNotices(ctx context.Context, now time.Time, runs []RunView) {
	requests := d.readLandNoticeRequests(runs, d.unreadLandNoticeRuns(runs))
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		if s.LandNotices == nil {
			s.LandNotices = map[string]LandNoticeState{}
		}
		kept := map[string]LandNoticeState{}
		for _, run := range d.unreadRuns {
			if note, remembered := s.LandNotices[run.Slug]; remembered {
				kept[run.Slug] = note
			}
		}
		rememberRuns(s.LandNotices, runs, requests)
		maps.Copy(s.LandNotices, kept)
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: the landing-notice memory could not be recorded", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	d.settleLandNotices(ctx, now)
}

// readLandNoticeRequests reads beam.land_notice for each run listed ahead of its Land row.
// It reads it too for each run past that row which unread names.
// It returns the readings that succeeded, by slug.
// Without a reader for the setting, every such run reads as off.
func (d *daemon) readLandNoticeRequests(runs []RunView, unread map[string]bool) map[string]bool {
	requests := make(map[string]bool, len(runs))
	for _, run := range runs {
		if run.PastLand && !unread[run.Slug] {
			continue
		}
		if d.deps.LandNotice == nil {
			requests[run.Slug] = false
			continue
		}
		on, err := d.deps.LandNotice(run.Slug)
		if err != nil {
			d.landNoticeLookup.Fail(run.Slug, "dobbyengine: the run's "+keyName(LandNoticeKey)+" does not read; it keeps its last reading and is read again", "slug", run.Slug, "error", err)
			continue
		}
		d.landNoticeLookup.Recover(run.Slug, "dobbyengine: the run's "+keyName(LandNoticeKey)+" reads again", "slug", run.Slug)
		requests[run.Slug] = on
	}
	return requests
}

// unreadLandNoticeRuns returns the slugs of the listed runs past their Land row that dobby remembers.
// Each has never had its beam.land_notice read, owes no line, and no older binary had already posted one for it.
// An unreadable memory names none.
func (d *daemon) unreadLandNoticeRuns(runs []RunView) map[string]bool {
	record, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return nil
	}
	unread := map[string]bool{}
	for _, run := range runs {
		note, remembered := record.LandNotices[run.Slug]
		if run.PastLand && remembered && !note.read() && !note.ClearOwed && !note.owed() {
			unread[run.Slug] = true
		}
	}
	return unread
}

// rememberRuns refreshes memory from the runs listed this tick.
// A run is remembered with the beam.land_notice reading in requests, when it has one.
// A remembered motif run that landed owes the Sketch line, whatever its reading.
// A remembered run that left its entry a dossier owes the dossier line, whatever its reading.
// A remembered run whose landing changed nothing on its parent branch owes its landing line, whatever its reading.
// That line is a hand-back.
// Any other remembered run past its Land row that was read at least once gets its notice decided:
// a line when its remembered reading is on, and none when it is off.
// A remembered run past Land that was never read stays undecided until a read succeeds.
// A run that owes nothing after this is forgotten, and so is one whose line an older binary had already posted.
// A run first seen past its Land row is never remembered.
// The memory of a run not listed this tick is dropped unless it owes something.
func rememberRuns(memory map[string]LandNoticeState, runs []RunView, requests map[string]bool) {
	listed := make(map[string]bool, len(runs))
	for _, run := range runs {
		listed[run.Slug] = true
		note, remembered := memory[run.Slug]
		if requested, read := requests[run.Slug]; read {
			note.Requested, note.Read = requested, true
		}
		if !run.PastLand {
			memory[run.Slug] = note
			continue
		}
		if !remembered || note.owed() {
			continue
		}
		if note.ClearOwed {
			delete(memory, run.Slug)
			continue
		}
		memory[run.Slug] = note
		switch {
		case run.Motif && run.Landed:
			// A hand-back always wakes the orch, which has the Sketch to follow up.
			note.Line, note.Class = sketchNoticeLine(run), hubevents.ClassHandBack
		case run.Dossier && run.Landed:
			// A hand-back always wakes the orch, since a dossier waits for the operator's judgement.
			note.Line, note.Class = dossierNoticeLine(run), hubevents.ClassHandBack
		case run.Landed && run.EmptyLanding:
			// None of the run's work reached its parent, so the orch must look at what the run left.
			note.Line, note.Class = landNoticeLine(run), hubevents.ClassHandBack
		case !note.read():
			continue
		case note.Requested:
			note.Line, note.Class = landNoticeLine(run), landNoticeClass(run)
		}
		if !note.owed() {
			delete(memory, run.Slug)
			continue
		}
		memory[run.Slug] = note
	}
	for slug, note := range memory {
		if !listed[slug] && !note.owed() {
			delete(memory, slug)
		}
	}
}

// settleLandNotices settles each owed line and drops a memory once it owes nothing.
// A landing line whose delivery reads batched is recorded as a batched landing event in place of a post;
// an append that fails leaves it to the post.
// Any other line is posted and recorded as a wake.
// A failed post keeps the line for the next tick, with no cap on the tries, and is logged once per episode.
func (d *daemon) settleLandNotices(ctx context.Context, now time.Time) {
	record, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		logger.Warn("dobbyengine: the landing-notice memory is unreadable; no notice is settled", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	for _, slug := range slices.Sorted(maps.Keys(record.LandNotices)) {
		note := record.LandNotices[slug]
		if !note.owed() {
			continue
		}
		if d.batchEvent(hubevents.KindLanding, slug, eventText(note.Line), note.Class) {
			d.logLine(now, "land notice "+slug+" batched: "+note.Line)
			d.dropLandNotice(slug)
			continue
		}
		if err := d.deps.Notice(ctx, note.Line); err != nil {
			d.landNoticePosts.Fail(slug, "dobbyengine: the landing notice did not go out; it stays owed for the next tick", "slug", slug, "error", err)
			continue
		}
		d.landNoticePosts.Recover(slug, "dobbyengine: the owed landing notice went out", "slug", slug)
		d.logLine(now, "land notice "+slug+": "+note.Line)
		_ = d.recordRunEvent(hubevents.KindLanding, slug, eventText(note.Line), note.Class, hubevents.DeliveryWake)
		d.dropLandNotice(slug)
	}
}

// landNoticeClass returns the event class of a run's landing notice.
// It is landing for a run that landed, and hand-back for one that ended without landing, which the orch must look at.
func landNoticeClass(run RunView) string {
	if run.Landed {
		return hubevents.ClassLanding
	}
	return hubevents.ClassHandBack
}

// dropLandNotice drops slug's landing-notice memory.
func (d *daemon) dropLandNotice(slug string) {
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		delete(s.LandNotices, slug)
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: the landing-notice memory could not be recorded", "slug", slug, "error", err)
	}
}

// landNoticeLine returns the line a run's landing notice posts.
// It names the slug and the outcome, and for a landing the head of its landing commit.
// A landing that changed no code path on the parent branch says so in place of naming its commit as the landing.
// Its line also names where the run's records hold its change description when that path is known,
// and the verb that restores it.
func landNoticeLine(run RunView) string {
	if !run.Landed {
		return fmt.Sprintf("%s %s: %s; lym batten status %s shows the run", runNoticePrefix, run.Slug, landNoticeOutcome(run), run.Slug)
	}
	if run.LandingCommit == "" {
		return fmt.Sprintf("%s %s: landed, commit unknown", runNoticePrefix, run.Slug)
	}
	commit := run.LandingCommit[:min(len(run.LandingCommit), landingCommitWidth)]
	if run.EmptyLanding {
		line := fmt.Sprintf("%s %s: landed with an empty diff: no file of its parent branch changed, which stays at %s", runNoticePrefix, run.Slug, commit)
		if run.ChangeDescription != "" {
			line += fmt.Sprintf("; its change description is in the run's records as %s; lym report landed --slug %s --extract <dir> restores it once the run is archived", run.ChangeDescription, run.Slug)
		}
		return line
	}
	return fmt.Sprintf("%s %s: landed as %s", runNoticePrefix, run.Slug, commit)
}

// sketchNoticeLine returns the line a landed motif run's notice posts.
// It says the run's entry is now a Sketch, which runs only once it is promoted, so the orch follows it up.
func sketchNoticeLine(run RunView) string {
	return fmt.Sprintf("%s %s: the motif run landed and left its entry a Sketch, which runs only once promoted; lym board get %s shows it", runNoticePrefix, run.Slug, run.Slug)
}

// dossierNoticeLine returns the line the notice of a run that left its entry a dossier posts.
// It says the operator judges the dossier, and names the verb that shows it.
func dossierNoticeLine(run RunView) string {
	return fmt.Sprintf("%s %s: the run ended and left its entry a dossier, which the operator judges; lym board get %s shows it", runNoticePrefix, run.Slug, run.Slug)
}

// landNoticeOutcome names how a run past its Land row ended.
func landNoticeOutcome(run RunView) string {
	if run.Landed {
		return "landed"
	}
	return "ended without landing"
}
