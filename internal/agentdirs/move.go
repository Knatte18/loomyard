// move.go moves the files of a run that an earlier build of lym started from their old places to their folders.
// A file an agent writes was then kept beside lym's own files, so its old place belongs to lym alone now.
// A file of lym's was kept beside an agent's, so its old place is still the agent's, and it is moved only once.

package agentdirs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Knatte18/loomyard/internal/lazyregexp"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// folderRule places the files of one kind.
// earlier matches a file's old slash path under `_lym`: its first group is the directory and its last the file name.
// folder returns the file's folder from that directory and the match's middle groups.
type folderRule struct {
	earlier func() *regexp.Regexp
	folder  func(dir, round string) string
}

// reviewRule returns the rule of the files role writes in a round, whose names carry one of kinds.
func reviewRule(role ReviewRole, kinds string) folderRule {
	return folderRule{
		earlier: lazyregexp.New(`^(reviews/[^/]+)/(round-\d+-(?:` + kinds + `)[^/]*)$`),
		folder: func(dir, name string) string {
			round := name[:strings.Index(name[len("round-"):], "-")+len("round-")]
			return filepath.Join(dir, round, string(role))
		},
	}
}

// inFolder returns the rule of the files that move from the directory pattern matches to that directory's folder.
func inFolder(pattern string, folder func(dir string) string) folderRule {
	return folderRule{earlier: lazyregexp.New(pattern), folder: func(dir, _ string) string { return folder(dir) }}
}

// reviewerRule places a reviewer's files, which under `.lym` are the reports of the review's assistant.
var reviewerRule = reviewRule(Reviewer, `review[.-]`)

// folderRules lists every kind of file an agent writes under `_lym` that an earlier build kept among lym's files.
var folderRules = []folderRule{
	reviewerRule,
	reviewRule(Fixer, `fixer-report[.-]`),
	reviewRule(Judge, `bouncer-(?:verdict|ledger)[.-]`),
	reviewRule(Verifier, `verification[.-]`),
	reviewRule(Focus, `focus[.-]`),
	inFolder(`^(shed/[^/]+)/((?:condition-)?stop-marker)$`, Markers),
	inFolder(`^(shed/[^/]+/(?:arbiter|tackler)/[^/]+)/(verdict\.yaml|case-brief\.md)$`, Verdict),
	inFolder(`^(drift)/(expected\.yaml)$`, DriftExpectation),
	inFolder(`^(drift)/(judgement\.yaml)$`, DriftJudgement),
	inFolder(`^(raddle)/(proposal\.yaml)$`, RaddleProposal),
}

// lymsCopy matches the copies lym keeps of an assistant's and a parent's report beside a review.
// They are lym's files, so they stay where they are.
var lymsCopy = lazyregexp.New(`/round-\d+-review\.(?:assist-[^/]*\.md|parent\.yaml)$`)

// folderRoots are the directories under `_lym` that hold the files the rules place.
var folderRoots = []string{"reviews", lymdirs.ShedDirName, "drift", "raddle"}

// Place returns where the file at path belongs.
// That is its place in its agent's folder for a path an earlier build used, and path itself for every other path.
// The path is absolute, or relative to the directory that holds `_lym`.
func Place(path string) string {
	slash := filepath.ToSlash(path)
	marker, rules := "/"+lymdirs.LymDirName+"/", folderRules
	at := strings.LastIndex("/"+slash, marker)
	if at < 0 {
		marker, rules = "/"+lymdirs.DotLymDirName+"/", []folderRule{reviewerRule}
		at = strings.LastIndex("/"+slash, marker)
	}
	if at < 0 {
		return path
	}
	end := at + len(marker) - 1
	root, rel := slash[:end], slash[end:]
	if lymsCopy().MatchString("/" + rel) {
		return path
	}
	for _, rule := range rules {
		if match := rule.earlier().FindStringSubmatch(rel); match != nil {
			return filepath.Join(filepath.FromSlash(root), rule.folder(match[1], match[2]), match[2])
		}
	}
	return path
}

// EarlierPlace returns the path an earlier build used for the file at path in an agent's folder.
// It reports false for a path that had no other place.
func EarlierPlace(path string) (string, bool) {
	base, dir := filepath.Base(path), filepath.Dir(path)
	for range 2 {
		dir = filepath.Dir(dir)
		if earlier := filepath.Join(dir, base); Place(earlier) == filepath.Clean(path) {
			return earlier, true
		}
	}
	return "", false
}

// Find returns the path that holds the file at path in an agent's folder.
// That is the place an earlier build used when only that one holds a file, and path itself otherwise.
func Find(path string) string {
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return path
	}
	earlier, ok := EarlierPlace(path)
	if !ok {
		return path
	}
	if _, err := os.Stat(earlier); err != nil {
		return path
	}
	return earlier
}

// Adopt moves the file an earlier build's agent left for path to path, when path itself holds none or an older one.
// It changes nothing when neither place holds a file.
func Adopt(path string) error {
	earlier, ok := EarlierPlace(path)
	if !ok {
		return nil
	}
	_, err := moveFile(earlier, path)
	return err
}

// Moved is one moved file, each path relative to the directory that holds `_lym`.
type Moved struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// MoveAgentFiles moves every agent's file under anchor's `_lym` that lies in its old place to its folder.
// A file whose folder already holds a later one of its name stays where it is.
// Each move is noted as pending before the first file is moved.
func MoveAgentFiles(anchor string) error {
	var moves []Moved
	for _, root := range folderRoots {
		dir := filepath.Join(anchor, lymdirs.LymDirName, filepath.FromSlash(root))
		err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil || entry.IsDir() {
				return err
			}
			if to := Place(path); to != path {
				moves = append(moves, Moved{From: path, To: to})
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("agentdirs: list %s: %w", dir, err)
		}
	}
	if len(moves) == 0 {
		return nil
	}
	if err := notePending(anchor, moves); err != nil {
		return err
	}
	return moveAll(moves)
}

// settledRecordName is the name of the record that a run's files lie in their present places.
const settledRecordName = "agent-folders.json"

// settledRecord is the content of that record, whose presence is all it says.
type settledRecord struct {
	Settled bool `json:"settled"`
}

// SettledRel returns the path of the record that a run is settled, relative to the directory that holds `_lym`.
// The path is forward-slash on every OS.
func SettledRel() string {
	return lymdirs.LymDirName + "/" + settledRecordName
}

// Settled reports whether the files of the run under anchor lie in their present places.
func Settled(anchor string) bool {
	_, err := os.Stat(filepath.Join(anchor, SettledRel()))
	return err == nil
}

// HoldSettle takes the lock that lets one process at a time settle the run under anchor, and returns its release.
func HoldSettle(anchor string) (release func(), err error) {
	record := filepath.Join(anchor, SettledRel())
	moveLock := lock.TrackedFileLockPath(record, ".move.lock")
	if err := os.MkdirAll(filepath.Dir(moveLock), 0o755); err != nil {
		return nil, fmt.Errorf("agentdirs: make the lock directory of %s: %w", record, err)
	}
	held, err := lock.AcquireWriteLock(moveLock)
	if err != nil {
		return nil, fmt.Errorf("agentdirs: lock the move of %s: %w", anchor, err)
	}
	return func() { _ = held.Release() }, nil
}

// MoveOnce runs the moves of lym's own files, and convert, for a run that is not settled, and then settles it.
// The paths of moves are relative to anchor, the directory that holds `_lym`.
// The moves are noted as pending first, also when there is no file to move.
// The caller holds the settle lock.
func MoveOnce(anchor string, moves []Moved, convert func() error) error {
	if Settled(anchor) {
		return nil
	}
	absolute := make([]Moved, len(moves))
	for i, move := range moves {
		absolute[i] = Moved{From: filepath.Join(anchor, move.From), To: filepath.Join(anchor, move.To)}
	}
	if err := notePending(anchor, absolute); err != nil {
		return err
	}
	if err := moveAll(absolute); err != nil {
		return err
	}
	if err := convert(); err != nil {
		return err
	}
	record := filepath.Join(anchor, SettledRel())
	if err := state.WriteJSON(record, lock.TrackedFileLockPath(record, ".lock"), settledRecord{Settled: true}); err != nil {
		return fmt.Errorf("agentdirs: write %s: %w", record, err)
	}
	return nil
}

// pendingRecordName is the name of the never-tracked record of the moves that no commit has taken yet.
const pendingRecordName = "agent-folders-pending.json"

// pendingRecord is the content of that record, each path relative to the directory that holds `_lym`.
type pendingRecord struct {
	Moves []Moved `json:"moves"`
}

// pendingPath returns the path of the record of pending moves of the run under anchor.
func pendingPath(anchor string) string {
	return filepath.Join(anchor, lymdirs.DotLymDirName, pendingRecordName)
}

// notePending adds moves, their paths absolute, to the pending moves of the run under anchor.
func notePending(anchor string, moves []Moved) error {
	path := pendingPath(anchor)
	err := state.UpdateJSON(path, path+".lock", func(record pendingRecord, _ bool) (pendingRecord, error) {
		for _, move := range moves {
			from, err := filepath.Rel(anchor, move.From)
			if err != nil {
				return record, err
			}
			to, err := filepath.Rel(anchor, move.To)
			if err != nil {
				return record, err
			}
			record.Moves = append(record.Moves, Moved{From: from, To: to})
		}
		return record, nil
	})
	if err != nil {
		return fmt.Errorf("agentdirs: note the moves in %s: %w", path, err)
	}
	return nil
}

// PendingMoves returns the noted moves of the run under anchor that no commit has taken yet.
// Their paths are relative to anchor.
// It reports false when nothing awaits a commit; a true answer may come with no move.
func PendingMoves(anchor string) ([]Moved, bool, error) {
	path := pendingPath(anchor)
	record, found, err := state.ReadJSON[pendingRecord](path, path+".lock")
	if err != nil {
		return nil, false, fmt.Errorf("agentdirs: read %s: %w", path, err)
	}
	return record.Moves, found, nil
}

// ForgetPendingMoves drops the pending moves of the run under anchor, once a commit has taken them.
func ForgetPendingMoves(anchor string) error {
	if err := os.Remove(pendingPath(anchor)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("agentdirs: remove the pending moves: %w", err)
	}
	return nil
}

// moveAll moves each file of moves.
func moveAll(moves []Moved) error {
	for _, move := range moves {
		if _, err := moveFile(move.From, move.To); err != nil {
			return err
		}
	}
	return nil
}

// moveFile moves the file at from to to and reports whether it did.
// It does nothing when from is absent, or when to holds a file that was not written before the one at from.
func moveFile(from, to string) (bool, error) {
	source, err := os.Lstat(from)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("agentdirs: look at %s: %w", from, err)
	}
	// An agent of an earlier build that is told to write its file again writes it in the old place once more.
	if taken, err := os.Lstat(to); err == nil && !source.ModTime().After(taken.ModTime()) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return false, fmt.Errorf("agentdirs: make the folder of %s: %w", to, err)
	}
	err = os.Rename(from, to)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("agentdirs: move %s to %s: %w", from, to, err)
	}
	return true, nil
}
