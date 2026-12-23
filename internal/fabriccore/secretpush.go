// secretpush.go holds the refusal of a code push whose commits would publish a secret file.
// It covers the error, its way forward and where the refusal stands in a side's push.

package fabriccore

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// ErrSecretFile is wrapped by the error of a push refused because a commit it would publish adds a secret file.
var ErrSecretFile = errors.New("fabricengine: refusing to push a secret file")

// SecretCommit is a commit origin lacks, by its full hex name, with the secret files it adds.
type SecretCommit struct {
	Commit string
	Files  []SecretHit
}

// SecretFileError returns the error of a push refused over commits, wrapping ErrSecretFile.
// It names each commit with its files and their patterns.
// key is the full name of the config key a hub adds patterns under.
func SecretFileError(commits []SecretCommit, key string) error {
	items := make([]string, len(commits))
	for i, commit := range commits {
		items[i] = fmt.Sprintf("commit %s adds %s", commit.Commit, describeSecretHits(commit.Files))
	}
	return fmt.Errorf("%w: %s; each file matches a secret-file pattern lym ships or %s adds",
		ErrSecretFile, strings.Join(items, "; "), key)
}

// SecretFileWayForward returns the step that takes the named secret files out of the unpushed commits of worktree.
func SecretFileWayForward(worktree string) string {
	return fmt.Sprintf("in %s, rewrite the commits origin lacks so that none of them adds a named file, "+
		"since a later commit that deletes it leaves it in the history; rename a file that holds no secret so that it matches no pattern", worktree)
}

// describeSecretHits renders hits as `<path> (pattern <pattern>)` items joined by ", ".
func describeSecretHits(hits []SecretHit) string {
	items := make([]string, len(hits))
	for i, hit := range hits {
		items[i] = fmt.Sprintf("%s (pattern %s)", hit.Path, hit.Pattern)
	}
	return strings.Join(items, ", ")
}

// SendLimit returns the newest commit the push may send, empty when it may send the whole branch.
// The value is the one read, so a push sent again from the same facts sends the tip first checked.
func (f PushSideFacts) SendLimit() string {
	if f.Ceiling != "" {
		return f.Ceiling
	}
	return f.CheckedTip
}

// judgeSecrets returns the verdict that refuses the push over secret files, and whether it is refused.
// A push whose commits could not be checked is refused too.
func judgeSecrets(facts PushSideFacts) (verdict PushVerdict, refused bool) {
	if facts.SecretsErr != nil {
		verdict = failedAs(fabriclayout.PushFailureOther)
		verdict.Err = facts.SecretsErr
		return verdict, true
	}
	if len(facts.SecretCommits) == 0 {
		return PushVerdict{}, false
	}
	verdict = failedAs(fabriclayout.PushFailureSecretFile)
	verdict.Err = SecretFileError(facts.SecretCommits, facts.SecretKey)
	for _, commit := range facts.SecretCommits {
		verdict.Commits = append(verdict.Commits, commit.Commit)
	}
	return verdict, true
}
