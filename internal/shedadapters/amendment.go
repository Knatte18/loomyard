// amendment.go implements the Bouncer's new review generation over a changed subject,
// with the archive and generation record that start it, the allowance that bounds an amendment's rounds
// and the note that scopes an amendment's review to the change.

package shedadapters

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// startNextGeneration starts the generation that follows settled.
// It archives the run directory with the records travelling along,
// and writes the generation record with the next number.
// A generation is full when cfg.FullGeneration selects it;
// it then carries no Amendment mark and no base.
// Any other generation is an amendment and carries the Amendment mark and base.
// An amendment with an allowance of 0 is approved without review, and every other generation is seeded.
func (b *Bouncer) startNextGeneration(ctx context.Context, settled settleRecord, base string) (shedengine.Outcome, shedengine.OutputPointer, error) {
	amendment := !b.cfg.FullGeneration

	next := settled.Generation + 1
	logger.Warn("shedadapters: bouncer starting a new review generation", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "generation", next, "amendment", amendment, "runDir", b.cfg.RunDir)
	if err := b.archiveSegment(); err != nil {
		return b.degrade(ctx, fmt.Sprintf("shedadapters: bouncer failed to archive the run directory for a new generation: %v", err), "producer", b.cfg.Name, "engine", bouncerEngineLabel, "generation", next, "cause", err)
	}

	record := generationRecord{Number: next}
	if amendment {
		record.Amendment = true
		record.Base = base
	}
	if err := writeGenerationRecord(b.cfg.RunDir, record); err != nil {
		return "", shedengine.OutputPointer{}, b.recordFailure("generation record", err)
	}

	if amendment && b.cfg.AmendAllowance == 0 {
		return b.approveWithoutReview()
	}
	return b.seedCall(ctx)
}

// amendment returns the run directory's generation record and true when it marks an amendment.
// An unreadable record is only logged and reports false.
func (b *Bouncer) amendment() (generationRecord, bool) {
	generation, found, err := readGenerationRecord(b.cfg.RunDir)
	if err != nil {
		logger.Warn("shedadapters: bouncer generation record unreadable; treating the generation as no amendment", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "cause", err)
		return generationRecord{}, false
	}
	return generation, found && generation.Amendment
}

// IsAmendment reports whether the generation record in runDir marks an amendment.
// An unreadable record is only logged and reports false.
func IsAmendment(runDir string) bool {
	generation, found, err := readGenerationRecord(runDir)
	if err != nil {
		logger.Warn("shedadapters: generation record unreadable; treating the generation as no amendment", "runDir", runDir, "cause", err)
		return false
	}
	return found && generation.Amendment
}

// AmendmentHardCap returns the hard cap of an amendment: one round past allowance, and never past hardCap.
// hardCap is the segment's own hard cap, 0 for none.
func AmendmentHardCap(hardCap, allowance int) int {
	if hardCap > 0 {
		return min(hardCap, allowance+1)
	}
	return allowance + 1
}

// AmendmentNote renders the note that scopes an amendment's review to its change,
// from the generation record in runDir.
// The note is `none` outside an amendment.
// For a document the note limits the review to the artifacts' change since the commit the record's base names.
// For a code segment it names the stored settle-record.patch as the settled side
// and the working-tree diff against the current merge base as the current side,
// untracked files outside the exclusion set included.
// It says that a change already uncommitted at the settle is not new,
// and that parent changes a merge brought are left out.
func AmendmentNote(runDir string) string {
	generation, found, err := readGenerationRecord(runDir)
	if err != nil {
		logger.Warn("shedadapters: generation record unreadable; rendering no amendment note", "runDir", runDir, "cause", err)
		return noNote
	}
	if !found || !generation.Amendment {
		return noNote
	}

	var note strings.Builder
	if settled, settledFound, _ := readSettleRecord(runDir); settledFound && settled.Subject.Kind == SubjectCode {
		fmt.Fprintf(&note, "This generation is an amendment: the task's change was reviewed and settled before, so review only what changed since.\n")
		fmt.Fprintf(&note, "The settled side is the diff stored at %s, taken at merge base %s.\n", filepath.Join(runDir, settlePatchFile), generation.Base)
		note.WriteString("The current side is the working-tree diff against the current merge base, untracked files outside the exclusion set included.\n")
		note.WriteString("A change already uncommitted at the settle is not new, and parent changes a merge brought are left out.")
	} else {
		fmt.Fprintf(&note, "This generation is an amendment: the artifacts were reviewed and settled before, so review only the artifacts' change since commit %s.", generation.Base)
	}
	return note.String()
}
