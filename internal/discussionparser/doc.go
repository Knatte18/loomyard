// Package discussionparser is the sole reader and sole writer of the on-disk format of `_lym/discussion/`:
// the decision record's required H2 sections, the support log's existence and the relevant list's format.
// It also holds the write paths into the record.
// Each replaces the file in one step, so a stopped write leaves the earlier record whole.
//
// CheckRecordSections runs Validate's record checks on a record's bytes alone, with no support log.
// CheckRelevant checks a present relevant list of the code that a discussion read.
//
// AppendDecisions adds post-Discussion design calls to the record's `## Decisions` section in one write and one check.
// A multi-line decision or rationale starts on the line after its label, so a block on its first line stays a block.
// A decision must not leave a code fence open or hold a heading line, since either would split the record's sections.
// When the call carries a PATTERN change, it also writes that change to the `## PATTERN changes` section:
// the change replaces the bullet for the same entry ID when there is one, and is appended otherwise.
// A `background` change replaces one place in the entry's background, which it names by its old text;
// it stands beside the entry's other bullets and replaces only the edit of the same place.
// A call can instead withdraw an entry's declared changes:
// it strikes the entry's bullets and closes its added entry with a `Withdraws:` line.
// CheckAddedDecisionsKept reads that line as a strike rather than a drop.
// A call can also drop plan Create targets:
// the entry then carries one `Drops Create: <target>` line per target after its Rationale paragraph.
// DroppedCreates returns each dropped target with the title of the entry that drops it.
//
// CheckDecisionIDs checks the record's decision headings and their acceptance coverage.
// Each H3 under `## Decisions` reads `### D<n> — <title>` with a unique id,
// and each id appears as a whole word in an `## Acceptance criteria` bullet.
// It stays out of Validate and AppendDecisions, so a record with older decision headings can still be appended to.
//
// Citations returns every inline code span of the record, with its line and any following ` (new)` or ` (removed)` mark.
// It judges none of them.
// It skips fenced blocks and carry-over blocks.
// It also skips `### Added after Discussion` entries,
// and the appended and `background` bullets of `## PATTERN changes`.
//
// WriteCarryOver keeps one review segment's carry-over entry in the `## Open risks` section.
// The entry holds the findings still open when the segment closed.
// WriteRuling keeps one ruling's block in the `## Rulings` section, which it adds last in the record when absent.
// A ruling is a call made on the run once its task's scope closed, so it sets no scope.
// RulingLines reads every block's lines back,
// and RecordedRulings reads one text per block.
// RulingText renders the text of one ruling.
// IdentityText returns the record without what the write paths add:
// carry-over blocks, ruling blocks and added-decision entries.
//
// CheckAddedDecisionsKept reports the added-decision entries and appended PATTERN change bullets a record dropped.
// It compares against any earlier version of the record, read from told bytes.
// CheckCarryOversKept reports the carry-over blocks a replacement record drops, changes or adds.
// CheckRulingsKept reports the ruling blocks a replacement record drops or changes.
// CheckAddedEntriesSubset reports the added entries it inserts or rewrites.
// A replacement record may drop added entries and appended PATTERN bullets.
// The replacement must keep every carry-over block and every ruling block,
// and insert or rewrite no added entry.
//
// The record may carry an optional `## PATTERN changes` section.
// It lists the PATTERN entries the task adds, changes or removes, and the edits of their backgrounds.
// Validate checks its bullets.
// It refuses an `adds` or `changes` bullet whose rule text would run past the PATTERN format's rule-text cap.
// DeclaredPatternChanges refuses a malformed section.
// DraftPatternChanges reads one as declaring nothing, for a session that writes or mends the record.
//
// The package takes told absolute paths and declares no on-disk location of its own.
// It must import only the standard library, `internal/codefence` and `internal/fsx`,
// so any consumer can reuse it for section parsing.
package discussionparser
