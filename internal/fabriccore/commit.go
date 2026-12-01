// commit.go holds the flow of a commit: its refusals, its phase requests and its actions.
// It also holds the weft commit message and the verdict a commit ends in.

package fabriccore

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// The parts of a snapshot that a commit asks for.
const (
	// FieldCommitPaths is the files of a commit split into the warp, weft and never-committed lists.
	FieldCommitPaths Field = "commit_paths"
	// FieldCommitSecrets is the secret files the commit would add.
	FieldCommitSecrets Field = "commit_secrets"
	// FieldCommitWarpHead is the warp HEAD a weft commit corresponds to.
	FieldCommitWarpHead Field = "commit_warp_head"
)

// ActionWeftCommit commits the weft pathspec: Paths, Message and AllowEmpty.
const ActionWeftCommit ActionKind = "weft_commit"

// SecretHit is a path a commit would add that matches a secret-file pattern.
type SecretHit struct {
	Path    string
	Pattern string
}

// CommitFacts is what a commit is handed and reads, and what its actions record about what they made.
// Each read keeps its own error, so the caller returns it unchanged.
type CommitFacts struct {
	// Files are the paths the commit names, and Message is its message.
	Files   []string
	Message string
	// Tags are the snapshot tags, and Trailers end the weft commit's message.
	Tags     []string
	Trailers []fabriclayout.Trailer
	// SkipGit leaves the weft side out.
	SkipGit bool
	// Read holds the fields read so far.
	Read map[Field]bool

	WarpFiles      []string
	WeftFiles      []string
	NeverCommitted []string
	PathsErr       error

	SecretHits []SecretHit
	// SecretKey names the config key a hub adds secret-file patterns under.
	SecretKey  string
	SecretsErr error

	// WarpHead is the warp HEAD, empty while WarpUnborn.
	WarpHead    string
	WarpUnborn  bool
	WarpHeadErr error

	// WarpSHA and WarpCommitted are set by the warp commit.
	WarpSHA       string
	WarpCommitted bool
	// WeftSHA and WeftCommitted are set by the weft commit.
	WeftSHA       string
	WeftCommitted bool
}

// WeftSide reports whether the commit takes the weft side: it has weft files or tags and does not skip it.
func (f CommitFacts) WeftSide() bool {
	return (len(f.WeftFiles) > 0 || len(f.Tags) > 0) && !f.SkipGit
}

// CommitRule is the flow of a commit.
// It refuses a never-committed path, then a secret file, before any lock.
// Under the lock it commits the warp side, then the weft side.
// It records the correspondence of a weft commit made on a born warp.
// A read that failed and an action that failed answer nothing.
func CommitRule(snapshot Snapshot) Answer {
	facts := snapshot.Commit
	ask := func(field Field) Answer { return Answer{Phase: PhasePreLock, Read: []Field{field}} }

	switch {
	case !facts.Read[FieldCommitPaths]:
		return ask(FieldCommitPaths)
	case facts.PathsErr != nil:
		return Answer{}
	case len(facts.NeverCommitted) > 0:
		return Answer{Refusal: &Refusal{Reason: fmt.Sprintf("fabricengine: refusing to commit %q: paths under %s are never committed",
			facts.NeverCommitted[0], fabriclayout.StructuralNeverCommittedDirs()[0])}}
	case !facts.Read[FieldCommitSecrets]:
		return ask(FieldCommitSecrets)
	case facts.SecretsErr != nil:
		return Answer{}
	case len(facts.SecretHits) > 0:
		return Answer{Refusal: secretRefusal(facts)}
	case len(facts.WarpFiles) == 0 && !facts.WeftSide():
		return Answer{}
	case !slices.Contains(snapshot.Phases, PhaseUnderLock):
		answer := Answer{Phase: PhaseUnderLock}
		if len(facts.WarpFiles) == 0 {
			answer.Read = []Field{FieldCommitWarpHead}
		}
		return answer
	case lastFailed(snapshot):
		return Answer{}
	}

	ran := func(kind ActionKind) bool {
		return countRun(snapshot, func(a Action) bool { return a.Kind == kind }) > 0
	}
	if len(facts.WarpFiles) > 0 && !ran(ActionCommit) {
		answer := Answer{Actions: []Action{{Kind: ActionCommit, Store: StoreCode, Paths: facts.WarpFiles, Message: facts.Message}}}
		// Read after the warp commit, so the trailer names the commit this call made.
		if facts.WeftSide() {
			answer.Reread = []Field{FieldCommitWarpHead}
		}
		return answer
	}

	switch {
	case !facts.WeftSide() || facts.WarpHeadErr != nil:
		return Answer{}
	case !ran(ActionWeftCommit):
		message, allowEmpty, err := CommitWeftMessage(facts.Message, facts.WarpHead, facts.WarpUnborn, facts.Tags, facts.Trailers)
		if err != nil {
			return Answer{}
		}
		return Answer{Actions: []Action{{Kind: ActionWeftCommit, Paths: facts.WeftFiles, Message: message, AllowEmpty: allowEmpty}}}
	case facts.WeftCommitted && !facts.WarpUnborn && !ran(ActionCorrespondenceWrite):
		return Answer{Actions: []Action{{Kind: ActionCorrespondenceWrite, SHA: facts.WarpHead, RecordsSHA: facts.WeftSHA}}}
	}
	return Answer{}
}

// secretRefusal refuses a commit that would add the secret files of facts, naming each with its pattern.
func secretRefusal(facts CommitFacts) *Refusal {
	items := make([]string, len(facts.SecretHits))
	for i, hit := range facts.SecretHits {
		items[i] = fmt.Sprintf("%s (pattern %s)", hit.Path, hit.Pattern)
	}
	return &Refusal{
		Reason: fmt.Sprintf("fabricengine: refusing to commit %s: each matches a secret-file pattern lym ships or fabric.yaml's %s adds",
			strings.Join(items, ", "), facts.SecretKey),
		WayForward: "way forward: delete each named file or move it out of the repository, then commit again",
	}
}

// CommitWeftMessage composes the message of a weft commit and reports whether the commit may be empty.
// On a born warp it appends the Warp-SHA trailer, the snapshot trailers and then trailers,
// and an empty commit is allowed when there are tags or trailers.
// On an unborn warp the tags are dropped, no empty commit is allowed and trailers alone end the message.
// An invalid tag returns an *ErrInvalidSnapshotTag.
// The trailers must already be valid.
func CommitWeftMessage(message, warpSHA string, unborn bool, tags []string, trailers []fabriclayout.Trailer) (string, bool, error) {
	if !unborn {
		var err error
		message, err = AppendSnapshotTrailers(AppendWarpSHATrailer(message, warpSHA), tags)
		if err != nil {
			return "", false, err
		}
	}
	for _, trailer := range trailers {
		message = AppendTrailerLine(message, trailer.Key, trailer.Value)
	}
	return message, !unborn && (len(tags) > 0 || len(trailers) > 0), nil
}

// CommitOutcome is what a commit ended in.
type CommitOutcome struct {
	// Result holds what landed on each side; its mutation record is empty.
	Result fabriclayout.CommitResult
	// WarpFailed reports a failed warp commit, after which nothing landed.
	WarpFailed bool
	// WeftFailed reports a failed weft side, and WeftLanded that its commit landed all the same.
	WeftFailed bool
	WeftLanded bool
	// InvalidTag is the snapshot tag error the weft message failed on, nil otherwise.
	InvalidTag *ErrInvalidSnapshotTag
	// Landed reports a commit on either side.
	Landed bool
}

// CommitVerdict reads the outcome of the commit that ended on snapshot.
func CommitVerdict(snapshot Snapshot) CommitOutcome {
	facts := snapshot.Commit
	verdict := CommitOutcome{Result: fabriclayout.CommitResult{
		WarpSHA: facts.WarpSHA, WarpCommitted: facts.WarpCommitted,
		WeftSHA: facts.WeftSHA, WeftCommitted: facts.WeftCommitted,
	}}
	verdict.Landed = verdict.Result.Committed()

	for _, outcome := range snapshot.Outcomes {
		if outcome.Class == OutcomeDone {
			continue
		}
		switch outcome.Action.Kind {
		case ActionCommit:
			verdict.WarpFailed = true
		case ActionWeftCommit:
			verdict.WeftFailed = true
		case ActionCorrespondenceWrite:
			verdict.WeftFailed, verdict.WeftLanded = true, true
		}
	}
	if verdict.WarpFailed || !facts.WeftSide() || !facts.Read[FieldCommitWarpHead] {
		return verdict
	}
	if facts.WarpHeadErr != nil {
		verdict.WeftFailed = true
		return verdict
	}
	if _, _, err := CommitWeftMessage(facts.Message, facts.WarpHead, facts.WarpUnborn, facts.Tags, facts.Trailers); errors.As(err, &verdict.InvalidTag) {
		verdict.WeftFailed = true
	}
	return verdict
}
