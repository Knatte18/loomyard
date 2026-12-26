// secretpush.go holds the refusal of a push whose commits would publish a secret, by a file's name or by its text.
// It covers the error, its way forward and where the refusal stands in a side's push.

package fabriccore

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// ErrSecretFile is wrapped by the error of a push refused because a commit it would publish adds a secret.
var ErrSecretFile = errors.New("fabricengine: refusing to push a secret")

// SecretCommit is a commit origin lacks, by its full hex name, with the secrets it adds.
type SecretCommit struct {
	Commit string
	// Files are the added files whose name marks them as secret.
	Files []SecretHit
	// Texts are the secrets in added lines.
	Texts []SecretText
}

// SecretText is a secret in a line a commit adds.
// It never holds the secret itself.
type SecretText struct {
	Path string
	// Line is the 1-based number of the line in the file as the commit leaves it.
	Line int
	// Form names the kind of secret, and Fingerprint tells it from any other.
	Form        string
	Fingerprint string
}

// SecretKeys are the full names of the config keys that adjust the check for secrets.
type SecretKeys struct {
	// Paths is the key a hub adds secret-file patterns under.
	Paths string
	// Fixtures is the key a hub lists the fingerprints of harmless texts under.
	Fixtures string
}

// SecretFileError returns the error of a push refused over commits, wrapping ErrSecretFile.
// It names each commit with the files and texts found in it, and prints no secret.
// An empty key of keys is left out, with the step that needs it.
func SecretFileError(commits []SecretCommit, keys SecretKeys) error {
	items := make([]string, len(commits))
	var files, texts bool
	for i, commit := range commits {
		var found []string
		if len(commit.Files) > 0 {
			files = true
			found = append(found, describeSecretHits(commit.Files))
		}
		for _, text := range commit.Texts {
			texts = true
			found = append(found, fmt.Sprintf("%s at %s:%d (fingerprint %s)", text.Form, text.Path, text.Line, text.Fingerprint))
		}
		items[i] = fmt.Sprintf("commit %s adds %s", commit.Commit, strings.Join(found, ", "))
	}
	message := strings.Join(items, "; ")
	if files {
		message += "; each file matches a secret-file pattern lym ships"
		if keys.Paths != "" {
			message += fmt.Sprintf(" or %s adds", keys.Paths)
		}
		message += "; rename a file that holds no secret so that it matches no pattern"
	}
	if texts && keys.Fixtures != "" {
		module, key, _ := strings.Cut(keys.Fixtures, ".")
		message += fmt.Sprintf("; a text that only looks like a secret passes once %s lists its fingerprint, "+
			"which the orch or the operator sets from the prime worktree with `lym config %s --set %s=\"<fingerprints>\"`, "+
			"giving the fingerprints already listed too, since --set writes the whole value", keys.Fixtures, module, key)
	}
	return fmt.Errorf("%w: %s", ErrSecretFile, message)
}

// SecretFileWayForward returns the step that takes the named secrets out of the unpushed commits of worktree.
// records says that worktree is a checkout of records or of the board.
func SecretFileWayForward(worktree string, records bool) string {
	step := fmt.Sprintf("in %s, rewrite the commits origin lacks so that none of them adds a named file or text, "+
		"since a later commit that deletes it leaves it in the history", worktree)
	if records {
		step += "; that rewrite in a records or board checkout is the operator's step"
	}
	return step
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

// judgeSecrets returns the verdict that refuses the push over secrets, and whether it is refused.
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
	verdict.Err = SecretFileError(facts.SecretCommits, facts.SecretKeys)
	for _, commit := range facts.SecretCommits {
		verdict.Commits = append(verdict.Commits, commit.Commit)
	}
	return verdict, true
}
