// reviewseat.go holds a review's files, the reviewer's gate over its report and the lead's gate entry over the review.
// It also holds the reset a fresh spawn runs.

package reviewseat

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// The suffixes of a review's files after its stem:
// the reviewer's report and end marker, and the records of its release and of the delivery of its findings.
const (
	reportSuffix = ".md"
	markerSuffix = ".end"
	readySuffix  = ".ready"
	sentSuffix   = ".sent"
)

// gateAttempts is the re-prompt budget of the lead's review entry.
// The entry fails once at most.
// The budget is two because a failure that spends the whole budget re-prompts nothing.
const gateAttempts = 2

// ReportGateAttempts is how many times a report with no verdict line re-prompts the reviewer.
const ReportGateAttempts = 2

// checkGap is the longest time between two checks of a pending review that still counts as one wait.
// A longer gap is a pause, a machine sleep or a turn of the lead, and the review's time starts over after it.
const checkGap = 2 * time.Minute

// Files are the paths of one review inside its review directory.
type Files struct {
	// Report is the reviewer's report, and Marker the end marker its run leaves.
	Report string
	Marker string
	// Ready exists once the lead's product has passed the lead's earlier gates; the reviewer waits for it.
	Ready string
	// Sent exists once the findings reached the lead.
	Sent string
}

// FilesIn returns the paths of the review called stem inside reviewDir:
// stem.md, stem.end, stem.ready and stem.sent.
func FilesIn(reviewDir, stem string) Files {
	base := filepath.Join(reviewDir, stem)
	return Files{
		Report: base + reportSuffix,
		Marker: base + markerSuffix,
		Ready:  base + readySuffix,
		Sent:   base + sentSuffix,
	}
}

// ResetTable removes what an earlier session of table recorded about the review of its seat called seatName.
// The review's files are named stem inside the directory of the seat's end marker.
// A table started fresh then releases its reviewer again and may send findings again.
// A table with no such seat, and a record already absent, are no error.
func ResetTable(table seatengine.Table, seatName, stem string) error {
	for _, seat := range table.Seats {
		if seat.Name != seatName {
			continue
		}
		files := FilesIn(filepath.Dir(seat.EndMarker), stem)
		for _, path := range []string{files.Ready, files.Sent} {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("reviewseat: remove the earlier review record %s: %w", path, err)
			}
		}
	}
	return nil
}

// Verdicts are the two lines a reviewer's report may open with.
type Verdicts struct {
	// Approved opens a report with no finding, and Findings one followed by one item per finding.
	Approved string
	Findings string
}

// ReportGate returns the reviewer's own gate over report:
// it passes a report whose first non-blank line is one of verdicts, and fails any other.
// A report that cannot be read is an error.
func ReportGate(report string, verdicts Verdicts) shuttleengine.Gate {
	return func() (shuttleengine.GateResult, error) {
		content, err := os.ReadFile(report)
		if err != nil {
			return shuttleengine.GateResult{}, fmt.Errorf("reviewseat: read the review %s: %w", report, err)
		}
		if verdict := firstLine(content); verdict == verdicts.Approved || verdict == verdicts.Findings {
			return shuttleengine.GateResult{Passed: true}, nil
		}
		return shuttleengine.GateResult{Findings: fmt.Sprintf("the report %s does not open with %q or %q; way forward: make its first line one of them, the findings line followed by one item per finding", report, verdicts.Approved, verdicts.Findings)}, nil
	}
}

// firstLine returns the first non-blank line of content, trimmed.
func firstLine(content []byte) string {
	for _, line := range bytes.Split(content, []byte("\n")) {
		if trimmed := strings.TrimSpace(string(line)); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// Review describes the lead's gate entry over one reviewer.
type Review struct {
	// Name labels the gate entry.
	Name  string
	Files Files
	// Approved is the verdict line of a report that passes the lead.
	Approved string
	// Preamble opens the findings the lead is handed, ahead of the report's text:
	// what the reviewer read the product against and what the lead does with each finding.
	Preamble string
	// Timeout is the longest unbroken wait on the reviewer.
	// TimeoutKey is the full name of the setting it came from, which the log line of a wait that ran out names.
	Timeout    time.Duration
	TimeoutKey string
	// Now reads the time.
	Now func() time.Time
}

// review is the state of one GateEntry.
// It is safe for concurrent use.
type review struct {
	Review
	mu sync.Mutex
	// waitingSince is when the current wait on the end marker began, and checkedAt when it was last checked.
	waitingSince time.Time
	checkedAt    time.Time
}

// GateEntry returns the lead's gate entry over the reviewer described by spec.
// The entry's first call writes the ready record, which the reviewer waits for before it reads the product.
// Placed behind the product's own checks, it therefore releases the reviewer only on a product that passed.
// The entry pends while the end marker is missing, so the lead's turn end waits for the review.
// Past spec.Timeout of unbroken waiting, as spec.Now reads the time, the step goes on unreviewed;
// a re-attached run, and a check long after the one before it, start that time over.
// A marker that reads other than done passes: the step goes on without a review that did not finish.
// A done review that approves, or that left no report, passes.
// One with findings fails for the lead alone until they reach the lead.
// Its findings are spec.Preamble followed by the report's text.
// It passes from then on, also when the entry is built again over the same files.
// At the run's final verdict the entry passes, so a review still running never fails the step.
func GateEntry(spec Review) shuttleengine.GateEntry {
	state := &review{Review: spec}
	return shuttleengine.GateEntry{
		Name:      spec.Name,
		Gate:      state.check,
		Final:     func() (shuttleengine.GateResult, error) { return shuttleengine.GateResult{Passed: true}, nil },
		Attempts:  gateAttempts,
		PassOnCap: true,
	}
}

// check runs the entry once; GateEntry states its verdicts.
func (r *review) check() (shuttleengine.GateResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.releaseReviewer(); err != nil {
		return shuttleengine.GateResult{}, err
	}
	ending, found, err := seatengine.ReadEnding(r.Files.Marker)
	if err != nil {
		return shuttleengine.GateResult{}, err
	}
	if !found {
		now := r.Now()
		if r.waitingSince.IsZero() || now.Sub(r.checkedAt) > checkGap {
			r.waitingSince = now
		}
		r.checkedAt = now
		if now.Sub(r.waitingSince) < r.Timeout {
			return shuttleengine.GateResult{Pending: true}, nil
		}
		logger.Warn("reviewseat: the review's time ran out, so the step goes on unreviewed", "entry", r.Name, "marker", r.Files.Marker, "key", r.TimeoutKey, "limit", r.Timeout)
		return shuttleengine.GateResult{Passed: true}, nil
	}
	if ending != seatengine.EndingDone {
		logger.Info("reviewseat: the review did not finish, so the step goes on unreviewed", "entry", r.Name, "marker", r.Files.Marker, "ending", ending)
		return shuttleengine.GateResult{Passed: true}, nil
	}

	if _, err := os.Stat(r.Files.Sent); err == nil {
		return shuttleengine.GateResult{Passed: true}, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return shuttleengine.GateResult{}, fmt.Errorf("reviewseat: stat the review's sent record %s: %w", r.Files.Sent, err)
	}
	content, err := os.ReadFile(r.Files.Report)
	if errors.Is(err, fs.ErrNotExist) {
		return shuttleengine.GateResult{Passed: true}, nil
	}
	if err != nil {
		return shuttleengine.GateResult{}, fmt.Errorf("reviewseat: read the review %s: %w", r.Files.Report, err)
	}
	if firstLine(content) == r.Approved {
		return shuttleengine.GateResult{Passed: true}, nil
	}
	return shuttleengine.GateResult{Findings: r.Preamble + "\n\n" + string(content), WriterOnly: true, Reprompted: r}, nil
}

// RecordReprompt implements shuttleengine.RepromptRecorder.
// It writes the sent record once the findings reached the lead.
// A failed write is logged, and the findings may then reach the lead a second time.
func (r *review) RecordReprompt() {
	if err := fsx.AtomicWriteBytes(r.Files.Sent, []byte("sent\n")); err != nil {
		logger.Warn("reviewseat: the review's sent record could not be written", "entry", r.Name, "path", r.Files.Sent, "error", err)
	}
}

// releaseReviewer writes the ready record the reviewer waits for, unless it exists.
func (r *review) releaseReviewer() error {
	_, err := os.Stat(r.Files.Ready)
	if errors.Is(err, fs.ErrNotExist) {
		if err := fsx.AtomicWriteBytes(r.Files.Ready, []byte("ready\n")); err != nil {
			return fmt.Errorf("reviewseat: write the review's ready record %s: %w", r.Files.Ready, err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("reviewseat: stat the review's ready record %s: %w", r.Files.Ready, err)
	}
	return nil
}
