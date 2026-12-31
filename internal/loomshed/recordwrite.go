// recordwrite.go implements the Record-Write producer:
// a Go row that writes a loom run's decision record and support log from the run's board entry, with no agent.

package loomshed

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/markdownquote"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// BoardEntry is the text of a run's board entry.
// Any of its title, brief and body may be empty.
type BoardEntry struct {
	Title string
	Brief string
	Body  string
}

// goal returns what the entry asks for.
// That is its body verbatim, or its title and brief joined by a blank line when the body is blank.
// A blank title or brief is left out, so the result is empty when all three are blank.
func (e BoardEntry) goal() string {
	if strings.TrimSpace(e.Body) != "" {
		return e.Body
	}
	var parts []string
	for _, part := range []string{e.Title, e.Brief} {
		if strings.TrimSpace(part) != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "\n\n")
}

// RecordWriteDeps are the injected seams and absolute paths of the Record-Write producer.
type RecordWriteDeps struct {
	// RecordPath is the absolute path of the decision record.
	RecordPath string
	// SupportLogPath is the absolute path of the support log.
	SupportLogPath string
	// DiscussionDir is the absolute path of the directory holding both files.
	DiscussionDir string
	// ReadEntry returns the run's board entry, with found false when the board holds none for the run.
	ReadEntry func() (entry BoardEntry, found bool, err error)
	// ReadStored returns the stored record;
	// found is true only when the entry is flagged discussed and its file exists.
	ReadStored func() (record []byte, found bool, err error)
	// LockRecord takes the lock every writer of the record holds, waiting while another has it, and returns its release.
	LockRecord func() (release func() error, err error)
	// Commit commits the discussion directory.
	// It is a no-op on a directory with no uncommitted change.
	Commit func() error
}

// recordWrite is the Record-Write producer, and the Record-Seed producer in its stored-only mode.
type recordWrite struct {
	name string
	deps RecordWriteDeps
	// noStoredReason is set in the stored-only mode.
	// It renders the Stuck reason of a missing record whose board entry holds no stored record.
	// This mode never renders that record from the entry's own text.
	noStoredReason func() (string, error)
}

var _ shedengine.ShedProducer = (*recordWrite)(nil)

// NewRecordWrite returns the producer of the Record-Write row, identified as name.
func NewRecordWrite(name string, deps RecordWriteDeps) shedengine.ShedProducer {
	return &recordWrite{name: name, deps: deps}
}

// entryTextWayForward ends the Stuck reason of a board entry that lacks usable text.
// A beam project's run holds nothing at this row, so its body takes an edit in place.
// Any other run holds the entry, so its body is corrected only once the run is ended and removed.
const entryTextWayForward = "way forward for a beam project: write the entry's own text with \"lym board upsert --body-file <path>\", " +
	"then \"lym loom resume\"; " +
	"for any other run: end it with \"lym batten cancel <slug> --remove\" from the hub's prime worktree, " +
	"write the entry's own text with \"lym board upsert --body-file <path>\", " +
	"release the slug with \"lym board set-status '{\"slug\":\"<slug>\",\"status\":null}'\", then \"lym batten run <slug>\""

// errorEnvelopeBodyReason is the Stuck reason of a board entry body holding a CLI error envelope.
// Its verb is the envelope line.
// Such a body is a failed verb's output captured where the entry's text belongs,
// so a record written from it would carry no scope.
const errorEnvelopeBodyReason = "the board entry's body holds a CLI error envelope where its text belongs: %s; " +
	entryTextWayForward

// noEntryTextReason is the Stuck reason of a board entry whose title, brief and body are all blank.
const noEntryTextReason = "the board entry holds no title, brief or body; " + entryTextWayForward

// recordSections are the headings of the decision record after its Goal, each written empty.
var recordSections = []string{
	"## Scope",
	"## Decisions",
	"## Constraints",
	"## Auto-mode assumptions",
	"## Open risks",
	"## Acceptance criteria",
}

// BoardRecord renders the decision record of a run whose task is goal, which is not empty.
// The Goal section holds goal verbatim in one fenced markdown block,
// and the other required sections follow empty.
// No line of goal, a heading or a fence of its own included, opens or closes a section of the record.
func BoardRecord(goal string) []byte {
	fence := markdownquote.Fence(goal)

	var record strings.Builder
	record.WriteString("## Goal\n\n")
	record.WriteString(fence + "markdown\n")
	record.WriteString(goal)
	if !strings.HasSuffix(goal, "\n") {
		record.WriteString("\n")
	}
	record.WriteString(fence + "\n")
	for _, heading := range recordSections {
		record.WriteString("\n" + heading + "\n")
	}

	return []byte(record.String())
}

// supportLogWithInterview renders a support log with no review rounds, whose Interview section holds the line interview.
func supportLogWithInterview(interview string) []byte {
	return []byte("## Interview\n\n" +
		interview + "\n\n" +
		"## Rejected alternatives\n\n" +
		"## Review rounds\n\n" +
		"_No rounds yet._\n\n" +
		"## Question ledger\n")
}

// boardSupportLog renders the support log of a run whose record was written from the board entry.
func boardSupportLog() []byte {
	return supportLogWithInterview("The decision record was written from the board entry, with no interview.")
}

// keptRecordSupportLog renders the support log of a run whose record was kept as it stood, of unstated source.
func keptRecordSupportLog() []byte {
	return supportLogWithInterview("The support log was missing beside an existing record; the record was kept as it stood.")
}

// StoredRecordSupportLog renders the support log of a run whose decision record is the board entry's stored record.
// The stored record was approved in an earlier run.
func StoredRecordSupportLog() []byte {
	return supportLogWithInterview("The decision record is the board entry's stored record, approved in an earlier run, so this run held no Discussion.")
}

// Call implements shedengine.ShedProducer.
// It writes whichever of the record and the support log is missing, commits the pair,
// and reports Done with the record as its pointer.
// It also removes the torn temp files a crash left in the discussion directory.
// A missing record is the board entry's stored decision record, verbatim, when the entry has one,
// and otherwise is rendered from the entry's body, or from its title and brief when the body is blank.
// A missing support log is the stored-record log when the entry has a stored record,
// and otherwise the board-rendered log, whether or not the record was missing too.
// In the stored-only mode that other log makes no claim about the record's source, and the entry's text is never read.
// A file that exists is never overwritten, so a resume keeps every entry added to the record after it was written.
// A resume also commits a pair a crash left written but uncommitted.
// With the record missing and no stored record, it can be Stuck with nothing written.
// It is so when the board holds no entry for the run.
// It is so too when the entry's body holds a CLI error envelope or its title, brief and body are all blank.
// In the stored-only mode it is always so, with that mode's reason.
// It holds the record's lock from its first look at the files through the commit.
func (p *recordWrite) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	release, err := p.deps.LockRecord()
	if err != nil {
		return "", shedengine.OutputPointer{}, p.fail(ctx, "lock the decision record", err)
	}
	defer func() { _ = release() }()

	if err := p.removeTornFiles(); err != nil {
		return "", shedengine.OutputPointer{}, p.fail(ctx, "clear the torn temp files", err)
	}

	recordMissing, err := missingFile(p.deps.RecordPath)
	if err != nil {
		return "", shedengine.OutputPointer{}, p.fail(ctx, "stat the decision record", err)
	}
	logMissing, err := missingFile(p.deps.SupportLogPath)
	if err != nil {
		return "", shedengine.OutputPointer{}, p.fail(ctx, "stat the support log", err)
	}

	var stored []byte
	storedFound := false
	if recordMissing || logMissing {
		stored, storedFound, err = p.deps.ReadStored()
		if err != nil {
			return "", shedengine.OutputPointer{}, p.fail(ctx, "read the stored decision record", err)
		}
	}
	if recordMissing {
		switch {
		case storedFound:
			if err := fsx.AtomicWriteBytes(p.deps.RecordPath, stored); err != nil {
				return "", shedengine.OutputPointer{}, p.fail(ctx, "write the decision record", err)
			}
		case p.noStoredReason != nil:
			reason, err := p.noStoredReason()
			if err != nil {
				return "", shedengine.OutputPointer{}, p.fail(ctx, "read the run's seed", err)
			}
			if err := cancelErr(ctx, p.name); err != nil {
				return "", shedengine.OutputPointer{}, err
			}
			return shedengine.Stuck, shedengine.OutputPointer{Reason: reason}, nil
		default:
			entry, found, err := p.deps.ReadEntry()
			if err != nil {
				return "", shedengine.OutputPointer{}, p.fail(ctx, "read the board entry", err)
			}
			if !found {
				if err := cancelErr(ctx, p.name); err != nil {
					return "", shedengine.OutputPointer{}, err
				}
				return shedengine.Stuck, shedengine.OutputPointer{Reason: "the board holds no entry for this run; way forward: restore the entry with \"lym board upsert\", then \"lym loom resume\""}, nil
			}
			if envelope, isEnvelope := output.ErrorEnvelopeLine(entry.Body); isEnvelope {
				if err := cancelErr(ctx, p.name); err != nil {
					return "", shedengine.OutputPointer{}, err
				}
				return shedengine.Stuck, shedengine.OutputPointer{Reason: fmt.Sprintf(errorEnvelopeBodyReason, envelope)}, nil
			}
			goal := entry.goal()
			if goal == "" {
				if err := cancelErr(ctx, p.name); err != nil {
					return "", shedengine.OutputPointer{}, err
				}
				return shedengine.Stuck, shedengine.OutputPointer{Reason: noEntryTextReason}, nil
			}
			if err := fsx.AtomicWriteBytes(p.deps.RecordPath, BoardRecord(goal)); err != nil {
				return "", shedengine.OutputPointer{}, p.fail(ctx, "write the decision record", err)
			}
		}
	}
	if logMissing {
		var supportLog []byte
		switch {
		case storedFound:
			supportLog = StoredRecordSupportLog()
		case p.noStoredReason != nil:
			supportLog = keptRecordSupportLog()
		default:
			supportLog = boardSupportLog()
		}
		if err := fsx.AtomicWriteBytes(p.deps.SupportLogPath, supportLog); err != nil {
			return "", shedengine.OutputPointer{}, p.fail(ctx, "write the support log", err)
		}
	}

	if err := p.deps.Commit(); err != nil {
		return "", shedengine.OutputPointer{}, p.fail(ctx, "commit the discussion artifacts", err)
	}
	if err := cancelErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}

	return shedengine.Done, shedengine.OutputPointer{Path: p.deps.RecordPath}, nil
}

// fail returns the error of a failed step, or the cancellation error when ctx was cancelled meanwhile.
func (p *recordWrite) fail(ctx context.Context, step string, err error) error {
	if cancelled := cancelErr(ctx, p.name); cancelled != nil {
		return cancelled
	}

	return fmt.Errorf("loomshed: %s: %s: %w; way forward: the fault is transient, re-step the %s row", p.name, step, err, p.name)
}

// removeTornFiles removes every temp file directly in the discussion directory that an interrupted atomic write left.
// A file left there would be committed with the directory.
func (p *recordWrite) removeTornFiles() error {
	entries, err := os.ReadDir(p.deps.DiscussionDir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), fsx.TempPrefix) {
			continue
		}
		if err := os.Remove(filepath.Join(p.deps.DiscussionDir, entry.Name())); err != nil {
			return err
		}
	}

	return nil
}

// missingFile reports whether path does not exist.
func missingFile(path string) (bool, error) {
	_, err := os.Stat(path)
	if os.IsNotExist(err) {
		return true, nil
	}

	return false, err
}
