// parentreview.go keeps a run's parent-review asks: the record of each ask to the parent orch,
// and the parent's report for each answered one.
// The live record and reports are never tracked; every write also mirrors them under the kept directory,
// and a missing live record is seeded from that mirror.
// Every state move is forward-only and runs under the record's one lock, so an answer and a timeout never both land.

package burlerengine

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
	"gopkg.in/yaml.v3"
)

// ParentAskState is where one parent-review ask stands.
type ParentAskState string

// The states of a parent-review ask.
// An ask moves only from pending-post to open, and from either of those to an end state.
const (
	// ParentAskPendingPost is an ask recorded before its mail was posted; the mail may have gone out before a crash.
	ParentAskPendingPost ParentAskState = "pending-post"
	// ParentAskOpen is an ask whose mail went out and that the parent has not answered.
	ParentAskOpen ParentAskState = "open"
	// ParentAskDone is an ask the parent answered; its report sits beside the record.
	ParentAskDone ParentAskState = "done"
	// ParentAskTimeout is an ask that reached its deadline, or whose round closed, with no answer.
	ParentAskTimeout ParentAskState = "timeout"
	// ParentAskNoParent is an ask that never went out because no parent orch resolved.
	ParentAskNoParent ParentAskState = "no-parent"
	// ParentAskUndelivered is an ask whose post to a resolved parent orch creel refused or failed; Reason carries the error.
	ParentAskUndelivered ParentAskState = "undelivered"
	// ParentAskNotSent is an ask that never went out because its deadline cap left no room; Reason says why.
	ParentAskNotSent ParentAskState = "not-sent"
)

// Ended reports whether s is an end state, from which an ask never moves.
// A state this binary does not know counts as ended, so it is never moved.
func (s ParentAskState) Ended() bool {
	return s != ParentAskPendingPost && s != ParentAskOpen
}

// ParentAsk is one ask to the parent orch, from a review round or from the drift judge.
type ParentAsk struct {
	// Number is the ask's number within the run, from 1 up in the order the asks were recorded.
	Number int `json:"number"`
	// Round is the round the ask belongs to: a review round, or the drift judge's ask counted from 1 within its seed.
	Round int `json:"round"`
	// Seed names what the ask belongs to, since round numbers restart at 1 under each seed.
	// A review generation's seed is the write time of its round-1 focus file, in RFC 3339 with nanoseconds.
	// The drift judge's seed is its fixed prefix followed by the judge spawn's id.
	Seed string `json:"seed,omitempty"`
	// Tag is the line tag of the seat that made the ask, which tells one seat's asks from another's in the run's one record.
	Tag string `json:"tag,omitempty"`
	// Digest names the content the ask put to the parent when that content can change under the ask, empty otherwise.
	// The drift judge records the digest of its rulings.
	Digest string         `json:"digest,omitempty"`
	State  ParentAskState `json:"state"`
	// Strand is the orch strand the ask went to, which may answer it whichever orch the run's parent resolves to later.
	Strand  string    `json:"strand,omitempty"`
	AskedAt time.Time `json:"asked_at"`
	// Deadline is when an ask still pending-post or open is set timeout; every ask that goes out carries one.
	Deadline time.Time `json:"deadline"`
	// Reason says why an ask never went out.
	Reason string `json:"reason,omitempty"`
	// Report is the parent report's path, set once the ask is done.
	Report     string    `json:"report,omitempty"`
	AnsweredAt time.Time `json:"answered_at,omitzero"`
	// Cleared marks an ended ask that answers nothing, so the seat that made it asks again.
	Cleared bool `json:"cleared,omitempty"`
}

// ParentAskRecord is a run's record of its parent-review asks, oldest first.
type ParentAskRecord struct {
	Asks []ParentAsk `json:"asks"`
}

// Latest returns the run's latest ask, and false when the run holds none.
func (r ParentAskRecord) Latest() (ParentAsk, bool) {
	if len(r.Asks) == 0 {
		return ParentAsk{}, false
	}
	return r.Asks[len(r.Asks)-1], true
}

// Ask returns the ask numbered number, and false when the run holds no such ask.
func (r ParentAskRecord) Ask(number int) (ParentAsk, bool) {
	for _, ask := range r.Asks {
		if ask.Number == number {
			return ask, true
		}
	}
	return ParentAsk{}, false
}

// RoundAsk returns the latest ask made for round of the review generation seed, and false when the run holds none.
func (r ParentAskRecord) RoundAsk(seed string, round int) (ParentAsk, bool) {
	for i := len(r.Asks) - 1; i >= 0; i-- {
		if r.Asks[i].Seed == seed && r.Asks[i].Round == round {
			return r.Asks[i], true
		}
	}
	return ParentAsk{}, false
}

// LatestTagged returns the run's latest ask made under tag, and false when the run holds none.
func (r ParentAskRecord) LatestTagged(tag string) (ParentAsk, bool) {
	for i := len(r.Asks) - 1; i >= 0; i-- {
		if r.Asks[i].Tag == tag {
			return r.Asks[i], true
		}
	}
	return ParentAsk{}, false
}

// LatestOfSeed returns the run's latest ask made under seed, whatever its round, and false when the run holds none.
func (r ParentAskRecord) LatestOfSeed(seed string) (ParentAsk, bool) {
	for i := len(r.Asks) - 1; i >= 0; i-- {
		if r.Asks[i].Seed == seed {
			return r.Asks[i], true
		}
	}
	return ParentAsk{}, false
}

// ParentReviewFiles locates a run's parent-review files: the ask record, its lock and the directory holding the reports.
// None of those live files is tracked.
// Kept is the directory of their tracked copies, `asks.json` and `ask-<n>.report.yaml`, the live files' own names;
// an empty Kept keeps no copy and seeds nothing.
type ParentReviewFiles struct {
	Dir    string
	Record string
	Lock   string
	Kept   string
}

// parentReviewLockName is the name of the ask record's lock in the checkout's lock directory.
const parentReviewLockName = "parent-review.lock"

// parentAskRecordName is the file name of the ask record, live and copied.
const parentAskRecordName = "asks.json"

// ParentReviewFilesOf returns the parent-review files of the run whose worktree is anchored at anchorPath.
func ParentReviewFilesOf(anchorPath string) ParentReviewFiles {
	dir := filepath.Join(anchorPath, lymdirs.DotLymDirName, lymdirs.ParentReviewDirName)
	return ParentReviewFiles{
		Dir:    dir,
		Record: filepath.Join(dir, parentAskRecordName),
		Lock:   lock.TrackedLockPath(anchorPath, parentReviewLockName),
		Kept:   filepath.Join(anchorPath, lymdirs.LymDirName, lymdirs.KeptDirName, lymdirs.KeptAsksDirName),
	}
}

// KeptRecordPath returns the path of the tracked copy of the ask record.
func (f ParentReviewFiles) KeptRecordPath() string {
	return filepath.Join(f.Kept, parentAskRecordName)
}

// KeptReportPath returns the path of the tracked copy of the report for the ask numbered number.
func (f ParentReviewFiles) KeptReportPath(number int) string {
	return filepath.Join(f.Kept, filepath.Base(f.ReportPath(number)))
}

// ReportPath returns the path of the parent's report for the ask numbered number, beside the ask record.
func (f ParentReviewFiles) ReportPath(number int) string {
	return filepath.Join(f.Dir, fmt.Sprintf("ask-%d.report.yaml", number))
}

// ParentCopyPath returns the path a round's done parent report is copied to once its review is accepted:
// `<review stem>.parent.yaml` beside the review file, so it is committed with the round.
func ParentCopyPath(reviewPath string) string {
	stem := strings.TrimSuffix(filepath.Base(reviewPath), filepath.Ext(reviewPath))
	return filepath.Join(filepath.Dir(reviewPath), stem+".parent.yaml")
}

// ParentFinding is one finding of the parent's report.
// Change names what to change and where; Severity and Class are optional and, when set, in the review format's words.
type ParentFinding struct {
	ID       string   `yaml:"id"`
	Severity Severity `yaml:"severity,omitempty"`
	Class    Class    `yaml:"class,omitempty"`
	Change   string   `yaml:"change"`
}

// ParentReport is the parent's answer to one ask, written as YAML beside the ask record.
// Satisfied is true for a report with no findings.
type ParentReport struct {
	Ask       int             `yaml:"ask"`
	Satisfied bool            `yaml:"satisfied"`
	Findings  []ParentFinding `yaml:"findings"`
}

// ReadParentReport reads the parent's report at path.
func ReadParentReport(path string) (ParentReport, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ParentReport{}, fmt.Errorf("burler: read the parent report: %w", err)
	}
	var report ParentReport
	if err := yaml.Unmarshal(data, &report); err != nil {
		return ParentReport{}, fmt.Errorf("burler: parse the parent report %s: %w", path, err)
	}
	return report, nil
}

// ReadParentAsks reads the run's ask record; found is false when the run never recorded an ask.
// A run with no live record but a tracked copy reads the copy, which it first restores as the live record.
func ReadParentAsks(files ParentReviewFiles) (ParentAskRecord, bool, error) {
	record, found, err := state.ReadJSON[ParentAskRecord](files.Record, files.Lock)
	if err != nil || found {
		return record, found, err
	}
	return seedParentAsks(files)
}

// updateParentAsks runs mutate as one locked read-modify-write of the live ask record and mirrors the result.
// A missing live record with a tracked copy is seeded from the copy before mutate sees it:
// each tracked report is written back to its live path and every report path of the record names the live one.
// An errParentAskUnchanged from mutate writes nothing, except that a seeded record is still written.
// Before the live record is written, every report copy and then the record copy are written.
// Both come from the value about to be written.
// So a copy of the record never names a done ask whose report copy is missing.
// Any failure leaves the live record as it stood.
func updateParentAsks(files ParentReviewFiles, mutate func(record ParentAskRecord, found bool) (ParentAskRecord, error)) error {
	return state.UpdateJSON(files.Record, files.Lock, func(record ParentAskRecord, found bool) (ParentAskRecord, error) {
		seeded := false
		if !found && files.Kept != "" {
			copied, copyFound, err := readKeptParentAsks(files)
			if err != nil {
				return record, err
			}
			if copyFound {
				if err := restoreParentReports(files, &copied); err != nil {
					return record, err
				}
				record, found, seeded = copied, true, true
			}
		}
		next, err := mutate(record, found)
		if seeded && errors.Is(err, errParentAskUnchanged) {
			next, err = record, nil
		}
		if err != nil {
			return next, err
		}
		if err := keepParentAsks(files, next); err != nil {
			return next, err
		}
		return next, nil
	})
}

// readKeptParentAsks reads the tracked copy of the ask record; found is false when no copy stands.
// A copy that does not decode is an error naming it and the way forward.
func readKeptParentAsks(files ParentReviewFiles) (ParentAskRecord, bool, error) {
	path := files.KeptRecordPath()
	record, found, err := ReadParentAskCopy(path)
	if err != nil {
		return ParentAskRecord{}, false, fmt.Errorf("read the parent-review ask copy %s: %w; way forward: restore it from the records branch with git, or remove it to start the asks afresh", path, err)
	}
	return record, found, nil
}

// ReadParentAskCopy reads a copy of a run's ask record at path, such as its tracked copy, under the file's lock.
// found is false when no file stands at path.
func ReadParentAskCopy(path string) (ParentAskRecord, bool, error) {
	return state.ReadJSON[ParentAskRecord](path, lock.TrackedFileLockPath(path, ".lock"))
}

// restoreParentReports writes each tracked report copy of record back to its live path.
// It points every report of record at its live path.
// A report with no copy still points at its live path.
func restoreParentReports(files ParentReviewFiles, record *ParentAskRecord) error {
	for i := range record.Asks {
		ask := &record.Asks[i]
		if ask.Report == "" {
			continue
		}
		live := files.ReportPath(ask.Number)
		content, err := os.ReadFile(files.KeptReportPath(ask.Number))
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return fmt.Errorf("read the parent report copy %s: %w", files.KeptReportPath(ask.Number), err)
		default:
			if err := fsx.AtomicWriteBytes(live, content); err != nil {
				return fmt.Errorf("restore the parent report %s from its copy: %w", live, err)
			}
		}
		ask.Report = live
	}
	return nil
}

// seedParentAsks restores the live ask record from its tracked copy and returns it; found is false when no copy stands.
// It serves a read that found no live record.
func seedParentAsks(files ParentReviewFiles) (ParentAskRecord, bool, error) {
	if files.Kept == "" {
		return ParentAskRecord{}, false, nil
	}
	if _, err := os.Stat(files.KeptRecordPath()); errors.Is(err, fs.ErrNotExist) {
		return ParentAskRecord{}, false, nil
	}
	var seeded ParentAskRecord
	err := updateParentAsks(files, func(record ParentAskRecord, _ bool) (ParentAskRecord, error) {
		seeded = record
		return record, errParentAskUnchanged
	})
	if err != nil && !errors.Is(err, errParentAskUnchanged) {
		return ParentAskRecord{}, false, fmt.Errorf("burler: seed the parent-review asks from their copy: %w", err)
	}
	return seeded, true, nil
}

// keepParentAsks writes the tracked copies of record: the report of every ask whose live report stands, then the record.
// A done ask whose live report is gone keeps the report copy that stands.
// A report copy whose bytes already stand is not rewritten.
// A live report that cannot be read and a failed copy write are errors naming the path and the way forward.
// The copies are written under their own locks, never under the record's lock, which the caller holds.
func keepParentAsks(files ParentReviewFiles, record ParentAskRecord) error {
	if files.Kept == "" {
		return nil
	}
	for _, ask := range record.Asks {
		if ask.Report == "" {
			continue
		}
		live, err := os.ReadFile(ask.Report)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("read the parent report %s to copy it: %w; way forward: clear what blocks that path, then run the step again", ask.Report, err)
		}
		target := files.KeptReportPath(ask.Number)
		if kept, err := os.ReadFile(target); err == nil && bytes.Equal(kept, live) {
			continue
		}
		if err := state.WriteFile(target, lock.TrackedFileLockPath(target, ".lock"), live); err != nil {
			return fmt.Errorf("copy the parent report to %s: %w; way forward: clear what blocks that path, then run the step again", target, err)
		}
	}
	target := files.KeptRecordPath()
	if err := state.WriteJSON(target, lock.TrackedFileLockPath(target, ".lock"), record); err != nil {
		return fmt.Errorf("copy the parent-review ask record to %s: %w; way forward: clear what blocks that path, then run the step again", target, err)
	}
	return nil
}

// RecordParentAsk appends ask as the run's next ask, numbered one past the latest, and returns it as recorded.
// Its state is the caller's.
// It is pending-post for an ask about to be posted, and no-parent or not-sent for one that never goes out.
func RecordParentAsk(files ParentReviewFiles, ask ParentAsk) (ParentAsk, error) {
	err := updateParentAsks(files, func(record ParentAskRecord, _ bool) (ParentAskRecord, error) {
		ask.Number = 1
		if latest, ok := record.Latest(); ok {
			ask.Number = latest.Number + 1
		}
		record.Asks = append(record.Asks, ask)
		return record, nil
	})
	if err != nil {
		return ParentAsk{}, fmt.Errorf("burler: record a parent-review ask: %w", err)
	}
	return ask, nil
}

// errParentAskUnchanged aborts a locked update that has nothing to write.
var errParentAskUnchanged = errors.New("burler: the parent-review ask is unchanged")

// MarkParentAskPosted moves the ask numbered number from pending-post to open once its mail went out.
// An ask past pending-post is left as it stands, and so is a number the run holds no ask for.
func MarkParentAskPosted(files ParentReviewFiles, number int) error {
	err := updateParentAsks(files, func(record ParentAskRecord, _ bool) (ParentAskRecord, error) {
		for i := range record.Asks {
			if record.Asks[i].Number == number && record.Asks[i].State == ParentAskPendingPost {
				record.Asks[i].State = ParentAskOpen
				return record, nil
			}
		}
		return record, errParentAskUnchanged
	})
	if err != nil && !errors.Is(err, errParentAskUnchanged) {
		return fmt.Errorf("burler: mark parent-review ask %d posted: %w", number, err)
	}
	return nil
}

// EndParentAsk moves the ask numbered number to the end state end, with reason, while it is still pending-post or open.
// An ask already ended is left as it stands.
// It returns the ask as it then stands; found is false when the run holds no such ask, and nothing is written then.
func EndParentAsk(files ParentReviewFiles, number int, end ParentAskState, reason string) (ask ParentAsk, found bool, err error) {
	err = updateParentAsks(files, func(record ParentAskRecord, _ bool) (ParentAskRecord, error) {
		for i := range record.Asks {
			if record.Asks[i].Number != number {
				continue
			}
			found = true
			if record.Asks[i].State.Ended() {
				ask = record.Asks[i]
				return record, errParentAskUnchanged
			}
			record.Asks[i].State, record.Asks[i].Reason = end, reason
			ask = record.Asks[i]
			return record, nil
		}
		return record, errParentAskUnchanged
	})
	if err != nil && !errors.Is(err, errParentAskUnchanged) {
		return ParentAsk{}, false, fmt.Errorf("burler: end parent-review ask %d: %w", number, err)
	}
	return ask, found, nil
}

// ClearParentAsk marks the ended ask numbered number cleared, under the record's lock.
// A cleared ask answers nothing, so the seat that made it asks again.
// An ask already cleared is no error.
// The caller passes an ask it found present and ended; a record that lacks the number is an error naming it.
func ClearParentAsk(files ParentReviewFiles, number int) error {
	err := updateParentAsks(files, func(record ParentAskRecord, _ bool) (ParentAskRecord, error) {
		for i := range record.Asks {
			if record.Asks[i].Number != number {
				continue
			}
			if record.Asks[i].Cleared {
				return record, errParentAskUnchanged
			}
			record.Asks[i].Cleared = true
			return record, nil
		}
		return record, fmt.Errorf("the record holds no ask numbered %d", number)
	})
	if err != nil && !errors.Is(err, errParentAskUnchanged) {
		return fmt.Errorf("burler: clear parent-review ask %d: %w", number, err)
	}
	return nil
}

// SettleParentAsk closes the ask numbered number once its round's review at reviewPath is accepted.
// It runs as one step under the record's lock.
// An ask still pending-post or open is set timeout, so a later answer is refused.
// A done ask's report is copied to ParentCopyPath beside the review, unless an earlier call copied it.
// It returns the copy's path, empty when this call copied nothing.
func SettleParentAsk(files ParentReviewFiles, number int, reviewPath string) (string, error) {
	var copied string
	err := updateParentAsks(files, func(record ParentAskRecord, _ bool) (ParentAskRecord, error) {
		for i := range record.Asks {
			ask := &record.Asks[i]
			if ask.Number != number {
				continue
			}
			if !ask.State.Ended() {
				ask.State = ParentAskTimeout
				return record, nil
			}
			if ask.State != ParentAskDone {
				return record, errParentAskUnchanged
			}
			to := ParentCopyPath(reviewPath)
			if _, err := os.Stat(to); err == nil {
				return record, errParentAskUnchanged
			}
			content, err := os.ReadFile(ask.Report)
			if err != nil {
				return record, fmt.Errorf("read the parent report: %w", err)
			}
			if err := fsx.AtomicWriteBytes(to, content); err != nil {
				return record, fmt.Errorf("copy the parent report beside the review: %w", err)
			}
			copied = to
			return record, errParentAskUnchanged
		}
		return record, errParentAskUnchanged
	})
	if err != nil && !errors.Is(err, errParentAskUnchanged) {
		return "", fmt.Errorf("burler: settle parent-review ask %d: %w", number, err)
	}
	return copied, nil
}

// ParentAnswerRefusalKind names why an answer was refused.
type ParentAnswerRefusalKind string

// The reasons an answer is refused.
const (
	// ParentAnswerNoAsk: the run holds no ask.
	ParentAnswerNoAsk ParentAnswerRefusalKind = "no-ask"
	// ParentAnswerNotLatest: the answer names an ask other than the run's latest.
	ParentAnswerNotLatest ParentAnswerRefusalKind = "not-latest"
	// ParentAnswerEnded: the ask is already in an end state.
	ParentAnswerEnded ParentAnswerRefusalKind = "ended"
	// ParentAnswerPastDeadline: the ask was at or past its deadline, and the answer set it timeout.
	ParentAnswerPastDeadline ParentAnswerRefusalKind = "past-deadline"
)

// ParentAnswerRefusal is the error AnswerParentAsk returns for an answer it did not record.
// Latest is the run's latest ask as it stands after the call, and the zero ask when the run holds none.
type ParentAnswerRefusal struct {
	Kind   ParentAnswerRefusalKind
	Latest ParentAsk
}

func (r *ParentAnswerRefusal) Error() string {
	return fmt.Sprintf("burler: parent-review answer refused (%s); the latest ask is %d, %s", r.Kind, r.Latest.Number, r.Latest.State)
}

// AnswerParentAsk records the parent's answer to the ask numbered number as one step under the record's lock.
// It writes the report and sets the ask done.
// findings become the report's items in their order, with ids P1, P2 and so on; no findings make a satisfied report.
// It answers only the run's latest ask, and only while that ask is pending-post or open and now is before its deadline.
// An ask still pending-post or open at or past its deadline is set timeout instead, and the answer refused.
// Every refusal is a *ParentAnswerRefusal and writes no report.
func AnswerParentAsk(files ParentReviewFiles, number int, now time.Time, findings []ParentFinding) (ParentAsk, error) {
	var refusal *ParentAnswerRefusal
	var answered ParentAsk
	err := updateParentAsks(files, func(record ParentAskRecord, _ bool) (ParentAskRecord, error) {
		latest, ok := record.Latest()
		switch {
		case !ok:
			refusal = &ParentAnswerRefusal{Kind: ParentAnswerNoAsk}
			return record, errParentAskUnchanged
		case latest.Number != number:
			refusal = &ParentAnswerRefusal{Kind: ParentAnswerNotLatest, Latest: latest}
			return record, errParentAskUnchanged
		case latest.State.Ended():
			refusal = &ParentAnswerRefusal{Kind: ParentAnswerEnded, Latest: latest}
			return record, errParentAskUnchanged
		}
		ask := &record.Asks[len(record.Asks)-1]
		if !now.Before(ask.Deadline) {
			ask.State = ParentAskTimeout
			refusal = &ParentAnswerRefusal{Kind: ParentAnswerPastDeadline, Latest: *ask}
			return record, nil
		}
		path := files.ReportPath(number)
		if err := writeParentReport(path, number, findings); err != nil {
			return record, err
		}
		ask.State, ask.Report, ask.AnsweredAt = ParentAskDone, path, now
		answered = *ask
		return record, nil
	})
	if err != nil && !errors.Is(err, errParentAskUnchanged) {
		return ParentAsk{}, fmt.Errorf("burler: answer parent-review ask %d: %w", number, err)
	}
	if refusal != nil {
		return ParentAsk{}, refusal
	}
	return answered, nil
}

// writeParentReport writes the report of findings for the ask numbered number to path, numbering the findings P1 up.
func writeParentReport(path string, number int, findings []ParentFinding) error {
	report := ParentReport{Ask: number, Satisfied: len(findings) == 0, Findings: make([]ParentFinding, len(findings))}
	for i, finding := range findings {
		finding.ID = fmt.Sprintf("P%d", i+1)
		report.Findings[i] = finding
	}
	data, err := yaml.Marshal(report)
	if err != nil {
		return fmt.Errorf("marshal the parent report: %w", err)
	}
	return fsx.AtomicWriteBytes(path, data)
}

// ExpireParentAsk moves the run's latest ask to timeout as one step under the record's lock.
// It does so only when the ask is pending-post or open and now is at or past its deadline.
// It returns the latest ask as it then stands.
// found is false when the run holds no ask, and nothing is written then.
func ExpireParentAsk(files ParentReviewFiles, now time.Time) (ask ParentAsk, found bool, err error) {
	err = updateParentAsks(files, func(record ParentAskRecord, _ bool) (ParentAskRecord, error) {
		latest, ok := record.Latest()
		if !ok {
			return record, errParentAskUnchanged
		}
		found = true
		ask = latest
		if latest.State.Ended() || now.Before(latest.Deadline) {
			return record, errParentAskUnchanged
		}
		record.Asks[len(record.Asks)-1].State = ParentAskTimeout
		ask.State = ParentAskTimeout
		return record, nil
	})
	if err != nil && !errors.Is(err, errParentAskUnchanged) {
		return ParentAsk{}, false, fmt.Errorf("burler: expire the parent-review ask: %w", err)
	}
	return ask, found, nil
}
