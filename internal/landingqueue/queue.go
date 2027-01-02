// queue.go holds the landing queue's records and its store:
// the entries, their outcomes, the move mark, the gate mark and the backstop.

package landingqueue

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/state"
)

const (
	recordSuffix = ".json"
	lockSuffix   = ".lock"
	markName     = "move-mark" + recordSuffix
	// gateMarkName lacks the record suffix, so no version's entry listing, which reads every record, ever reads the mark.
	gateMarkName = "gate.mark"
)

// Outcome is what became of a queued run's landing;
// the empty Outcome means it is still undecided.
type Outcome string

// The outcomes a queued run can be given.
const (
	// OutcomeLanded means the run's work is on the parent branch.
	OutcomeLanded Outcome = "landed"
	// OutcomeConflict means the run's work does not merge cleanly.
	OutcomeConflict Outcome = "conflict"
	// OutcomeFailed means the run lands alone, with its own gate and fixer:
	// a batch's gate failed on its work, its own fixer or fix review took it,
	// or it waits for queued runs to land first.
	// Two runs have it until they join again:
	// one waiting for a held landing, and one that merges a moved parent after a failed gate.
	OutcomeFailed Outcome = "failed"
)

// Entry is one run waiting to land on a parent branch.
type Entry struct {
	Slug string `json:"slug"`
	// Pair is the path of the run's pair.
	Pair string `json:"pair"`
	// RunID names the run across its processes; a later run of the same slug has another.
	RunID     string `json:"run_id"`
	PID       int    `json:"pid"`
	StartTime string `json:"start_time"`
	TaskHead  string `json:"task_head"`
	// RecordsHead is the head of the run's records when it joined.
	RecordsHead string `json:"records_head"`
	// Message is the landing commit's message, its Lym-Landing trailer included.
	Message string `json:"message"`
	// TrueMerge keeps the task head as a second parent of the landing commit;
	// otherwise the landing squashes.
	TrueMerge bool `json:"true_merge"`
	// MergeTask marks a run whose work is the merge itself, so only the history holds it.
	MergeTask bool `json:"merge_task,omitempty"`
	// JoinedAt is the UTC time the run first joined, which orders the queue.
	JoinedAt time.Time `json:"joined_at"`
	Outcome  Outcome   `json:"outcome,omitempty"`
	// Commit is the landing commit of a landed run, or the commit a failed run is held at, and empty otherwise.
	// A run a batch's gate failed is held at the chain commit that failed.
	// A run its own fixer or fix review took, and one that waits for queued runs to land first, is held at its task head.
	Commit string `json:"commit,omitempty"`
	// UntilRejoin marks a failed outcome that the run's next join drops.
	UntilRejoin bool `json:"until_rejoin,omitempty"`
	// Held keeps the entry of a run whose landing gate judged no code, so the entry outlasts the run's process.
	// The run's next join clears it.
	Held bool `json:"held,omitempty"`
}

// MoveMark records a move of a parent branch from Base to a chain of landing commits.
type MoveMark struct {
	Base string `json:"base"`
	// Members are the runs the move lands, in chain order.
	Members []MarkMember `json:"members"`
}

// MarkMember is one run a MoveMark lands.
type MarkMember struct {
	Slug string `json:"slug"`
	// Commit is the run's landing commit.
	Commit string `json:"commit"`
	// TaskHead is the task head the landing commit lands.
	TaskHead string `json:"task_head"`
	// Records is the records commit the run's ledger landing holds.
	Records string `json:"records"`
}

// GateMark records a gate under the parent lock,
// or a landing batch from before its chain is built until it has landed, is given up or frees the lock.
// It tells until when the batch takes a run that joins the queue.
type GateMark struct {
	// Leader is the slug of the run that gates or leads the batch;
	// PID and StartTime name its process.
	Leader    string `json:"leader"`
	PID       int    `json:"pid"`
	StartTime string `json:"start_time"`
	// Members are the slugs of the runs the gate or the batch holds, the leader's first.
	Members []string `json:"members"`
	// TakesUntil is the time up to which the leader stops its gate for a run that joins, to take that run into its batch.
	// The zero time takes none.
	TakesUntil time.Time `json:"takes_until"`
}

// BackstopSeams are the reads and the write a backstop makes for each member of a standing move mark.
type BackstopSeams struct {
	// ParentHolds reports whether the parent branch holds commit.
	ParentHolds func(commit string) (bool, error)
	// UpstreamLacks reports whether the parent branch's upstream lacks commit.
	UpstreamLacks func(commit string) (bool, error)
	// WriteLanding records the landing of slug at tip, holding the records commit.
	WriteLanding func(slug, tip, records string) error
}

// Store reads and writes the landing queue of one parent branch.
type Store struct {
	// Dir is the directory holding every branch's queue.
	Dir string
	// Branch is the parent branch the queue lands on.
	Branch string
	// Alive reports whether an owner process lives;
	// nil judges by the pid and start time of a running process, or by the pid alone for an empty start time.
	Alive func(pid int, startTime string) bool
}

// Dir returns the hub-wide landing queue directory under boardDir.
func Dir(boardDir string) string {
	return filepath.Join(boardDir, lymdirs.DotLymDirName, lymdirs.LandingQueueDirName)
}

// branchDir returns the directory holding the queue of the store's branch.
func (s *Store) branchDir() string {
	return filepath.Join(s.Dir, hex.EncodeToString([]byte(s.Branch)))
}

// entryPath returns the path of the entry record of slug.
func (s *Store) entryPath(slug string) string {
	return filepath.Join(s.branchDir(), hex.EncodeToString([]byte(slug))+recordSuffix)
}

// markPath returns the path of the move mark.
func (s *Store) markPath() string {
	return filepath.Join(s.branchDir(), markName)
}

// gateMarkPath returns the path of the gate mark.
func (s *Store) gateMarkPath() string {
	return filepath.Join(s.branchDir(), gateMarkName)
}

// lockPath returns the path of the lock file for the file at path.
func lockPath(path string) string {
	return lock.TrackedFileLockPath(path, lockSuffix)
}

// Join writes entry, replacing the standing one of its slug.
// The join time of the same run's standing entry is kept, so a run that joins again keeps its place.
// The same run's failed or conflict outcome is kept with its commit whatever task head entry names.
// A failed one given until the run joins again is dropped instead.
// A standing landed outcome is kept only while the task head is unchanged.
func (s *Store) Join(entry Entry) error {
	path := s.entryPath(entry.Slug)
	err := state.UpdateJSON(path, lockPath(path), func(standing Entry, found bool) (Entry, error) {
		sameRun := found && standing.RunID == entry.RunID
		if sameRun {
			entry.JoinedAt = standing.JoinedAt
		}
		kept := false
		switch standing.Outcome {
		case OutcomeFailed:
			kept = sameRun && !standing.UntilRejoin
		case OutcomeConflict:
			kept = sameRun
		case OutcomeLanded:
			kept = standing.TaskHead == entry.TaskHead
		}
		if kept {
			entry.Outcome, entry.Commit = standing.Outcome, standing.Commit
		}
		return entry, nil
	})
	if err != nil {
		return fmt.Errorf("join the landing queue as %s: %w", entry.Slug, err)
	}
	return nil
}

// Read returns the entry of slug, found false when none stands.
func (s *Store) Read(slug string) (Entry, bool, error) {
	path := s.entryPath(slug)
	entry, found, err := state.ReadJSON[Entry](path, lockPath(path))
	if err != nil {
		return Entry{}, false, fmt.Errorf("read landing queue entry of %s: %w", slug, err)
	}
	return entry, found, nil
}

// Entries returns every entry of the queue in join order, entries joined at one time ordered by slug.
func (s *Store) Entries() ([]Entry, error) {
	files, err := os.ReadDir(s.branchDir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read landing queue directory: %w", err)
	}
	var entries []Entry
	for _, file := range files {
		name, isRecord := strings.CutSuffix(file.Name(), recordSuffix)
		if file.IsDir() || !isRecord || file.Name() == markName {
			continue
		}
		slug, err := hex.DecodeString(name)
		if err != nil {
			return nil, fmt.Errorf("landing queue entry name %q is not a hex slug: %w", file.Name(), err)
		}
		entry, found, err := s.Read(string(slug))
		if err != nil {
			return nil, err
		}
		if found {
			entries = append(entries, entry)
		}
	}
	slices.SortFunc(entries, func(a, b Entry) int {
		if order := a.JoinedAt.Compare(b.JoinedAt); order != 0 {
			return order
		}
		return strings.Compare(a.Slug, b.Slug)
	})
	return entries, nil
}

// Live reports whether the process that owns entry lives.
func (s *Store) Live(entry Entry) bool {
	return s.alive(entry.PID, entry.StartTime)
}

// alive reports whether the process of pid and startTime lives.
func (s *Store) alive(pid int, startTime string) bool {
	if s.Alive != nil {
		return s.Alive(pid, startTime)
	}
	return parentlock.ProcessAlive(pid, startTime)
}

// SetOutcome gives the entry of slug an outcome and its commit;
// an empty outcome clears both.
func (s *Store) SetOutcome(slug string, outcome Outcome, commit string) error {
	if outcome == "" {
		commit = ""
	}
	return s.update(slug, func(entry *Entry) { entry.Outcome, entry.Commit, entry.UntilRejoin = outcome, commit, false })
}

// FailUntilRejoin gives the entry of slug the failed outcome at commit, which lasts until the run joins again.
func (s *Store) FailUntilRejoin(slug, commit string) error {
	return s.update(slug, func(entry *Entry) { entry.Outcome, entry.Commit, entry.UntilRejoin = OutcomeFailed, commit, true })
}

// SetLanded gives the entry of slug the landed outcome with the landing commit, only while the entry names taskHead.
// An entry that joined again with another head holds work the commit does not land, and keeps its outcome.
func (s *Store) SetLanded(slug, taskHead, commit string) error {
	return s.update(slug, func(entry *Entry) {
		if entry.TaskHead == taskHead {
			entry.Outcome, entry.Commit = OutcomeLanded, commit
		}
	})
}

// Hold marks the entry of slug as held, so it outlasts its owner's process.
func (s *Store) Hold(slug string) error {
	return s.update(slug, func(entry *Entry) { entry.Held = true })
}

// update rewrites the standing entry of slug through change, under the entry's write lock.
func (s *Store) update(slug string, change func(*Entry)) error {
	path := s.entryPath(slug)
	err := state.UpdateJSON(path, lockPath(path), func(entry Entry, found bool) (Entry, error) {
		if !found {
			return Entry{}, errors.New("no entry stands")
		}
		change(&entry)
		return entry, nil
	})
	if err != nil {
		return fmt.Errorf("update the landing queue entry of %s: %w", slug, err)
	}
	return nil
}

// Remove deletes the entry of slug;
// an absent one is no error.
func (s *Store) Remove(slug string) error {
	_, err := removeRecord(s.entryPath(slug), func(Entry) bool { return true })
	if err != nil {
		return fmt.Errorf("remove landing queue entry of %s: %w", slug, err)
	}
	return nil
}

// Prune removes every entry that has no outcome and whose owner is dead, and returns their slugs.
// A held entry stays while the directory of its pair does.
// An entry with an outcome stays until its own run reads it.
// The caller runs it only after Backstop, which gives a landed outcome to the entries a dead mover had already landed.
func (s *Store) Prune() ([]string, error) {
	entries, err := s.Entries()
	if err != nil {
		return nil, err
	}
	var pruned []string
	for _, entry := range entries {
		// Judged again on the record read under its lock, so an entry rejoined since the listing stays.
		removed, err := removeRecord(s.entryPath(entry.Slug), func(current Entry) bool {
			return current.Outcome == "" && !s.Live(current) && !(current.Held && pairStands(current.Pair))
		})
		if err != nil {
			return pruned, fmt.Errorf("prune landing queue entry of %s: %w", entry.Slug, err)
		}
		if removed {
			pruned = append(pruned, entry.Slug)
		}
	}
	return pruned, nil
}

// pairStands reports whether the pair at path has not been removed.
// A path that cannot be examined counts as standing.
func pairStands(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// removeRecord deletes the record at path when drop accepts the record read under the write lock.
// It reports whether it deleted the record.
func removeRecord[T any](path string, drop func(T) bool) (bool, error) {
	// Checked before the lock is taken, since an absent directory has nowhere to hold one.
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	held, err := lock.AcquireWriteLock(lockPath(path))
	if err != nil {
		return false, err
	}
	defer held.Release()

	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var record T
	if err := json.Unmarshal(data, &record); err != nil {
		return false, err
	}
	if !drop(record) {
		return false, nil
	}
	if err := os.Remove(path); err != nil {
		return false, err
	}
	return true, nil
}

// WriteMark records mark, replacing a standing one.
func (s *Store) WriteMark(mark MoveMark) error {
	path := s.markPath()
	if err := state.WriteJSON(path, lockPath(path), mark); err != nil {
		return fmt.Errorf("write landing move mark: %w", err)
	}
	return nil
}

// ReadMark returns the standing move mark, found false when none stands.
func (s *Store) ReadMark() (MoveMark, bool, error) {
	path := s.markPath()
	mark, found, err := state.ReadJSON[MoveMark](path, lockPath(path))
	if err != nil {
		return MoveMark{}, false, fmt.Errorf("read landing move mark: %w", err)
	}
	return mark, found, nil
}

// RemoveMark deletes the standing move mark;
// an absent one is no error.
func (s *Store) RemoveMark() error {
	if _, err := removeRecord(s.markPath(), func(MoveMark) bool { return true }); err != nil {
		return fmt.Errorf("remove landing move mark: %w", err)
	}
	return nil
}

// WriteGateMark records mark, replacing a standing one.
func (s *Store) WriteGateMark(mark GateMark) error {
	path := s.gateMarkPath()
	if err := state.WriteJSON(path, lockPath(path), mark); err != nil {
		return fmt.Errorf("write landing gate mark: %w", err)
	}
	return nil
}

// ReadGateMark returns the standing gate mark, found false when none stands or its leader's process is dead.
func (s *Store) ReadGateMark() (GateMark, bool, error) {
	path := s.gateMarkPath()
	mark, found, err := state.ReadJSON[GateMark](path, lockPath(path))
	if err != nil {
		return GateMark{}, false, fmt.Errorf("read landing gate mark: %w", err)
	}
	if !found || !s.alive(mark.PID, mark.StartTime) {
		return GateMark{}, false, nil
	}
	return mark, true, nil
}

// RemoveGateMark deletes the standing gate mark when it names leader and that leader's process of pid and startTime;
// an absent one, or another's, is no error.
func (s *Store) RemoveGateMark(leader string, pid int, startTime string) error {
	own := func(mark GateMark) bool {
		return mark.Leader == leader && mark.PID == pid && mark.StartTime == startTime
	}
	if _, err := removeRecord(s.gateMarkPath(), own); err != nil {
		return fmt.Errorf("remove landing gate mark: %w", err)
	}
	return nil
}

// Backstop finishes the records of a move whose mover did not, and returns how many landings it wrote.
// A member of a standing mark counts when the parent holds its commit and the parent's upstream lacks it.
// Each such member gets its landing written.
// Its entry, when one stands and still names the task head the mark does, gets the landed outcome.
// The mark is then removed, also when the parent holds none of its commits.
// An error keeps the mark, so a later Backstop retries it.
func (s *Store) Backstop(seams BackstopSeams) (int, error) {
	mark, found, err := s.ReadMark()
	if err != nil || !found {
		return 0, err
	}
	written := 0
	for _, member := range mark.Members {
		holds, err := seams.ParentHolds(member.Commit)
		if err != nil {
			return written, fmt.Errorf("landing backstop: does the parent hold %s: %w", member.Commit, err)
		}
		if !holds {
			continue
		}
		lacks, err := seams.UpstreamLacks(member.Commit)
		if err != nil {
			return written, fmt.Errorf("landing backstop: does the upstream lack %s: %w", member.Commit, err)
		}
		if !lacks {
			continue
		}
		if err := seams.WriteLanding(member.Slug, member.Commit, member.Records); err != nil {
			return written, fmt.Errorf("landing backstop: write the landing of %s: %w", member.Slug, err)
		}
		written++
		_, queued, err := s.Read(member.Slug)
		if err != nil {
			return written, err
		}
		if !queued {
			continue
		}
		if err := s.SetLanded(member.Slug, member.TaskHead, member.Commit); err != nil {
			return written, err
		}
	}
	return written, s.RemoveMark()
}
