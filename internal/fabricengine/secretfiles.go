// secretfiles.go checks the code commits a push would publish for secret files.

package fabricengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// ErrSecretFile is wrapped by the error of a code push refused because a commit origin lacks adds a secret file.
var ErrSecretFile = fabriccore.ErrSecretFile

// unpublishedSecretCommits returns, newest first, the commits up to tip that origin lacks and that add a secret file.
// Origin holds what its branches held when last fetched or pushed.
// path is the checkout of repo whose hub names the secret-file patterns.
func unpublishedSecretCommits(repo *gitrepo.Repo, path, tip string) ([]fabriccore.SecretCommit, error) {
	added, err := repo.AddedPaths(gitrepo.CommitQuery{
		Tips:     []string{tip},
		HideRefs: []gitrepo.RefSet{{Glob: "refs/remotes/" + originRemoteName + "/*"}},
	})
	if err != nil {
		return nil, fmt.Errorf("fabricengine: check the unpushed commits of %s for secret files: %w", path, err)
	}
	if len(added) == 0 {
		return nil, nil
	}
	l, err := lymcwd.ResolveWorktree(path)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: resolve %s to read its secret-file patterns: %w", path, err)
	}
	config, err := LoadConfig(ConfigDirs(l))
	if err != nil {
		return nil, fmt.Errorf("fabricengine: read the secret-file patterns of %s: %w", path, err)
	}
	matcher, err := config.SecretPathMatcher()
	if err != nil {
		return nil, err
	}

	var commits []fabriccore.SecretCommit
	for _, commit := range added {
		var files []fabriccore.SecretHit
		for _, hit := range matcher.Hits(commit.Paths) {
			files = append(files, fabriccore.SecretHit(hit))
		}
		if len(files) > 0 {
			commits = append(commits, fabriccore.SecretCommit{Commit: commit.Commit, Files: files})
		}
	}
	return commits, nil
}

// refuseSecretFiles returns an error wrapping ErrSecretFile when a push of tip would publish a secret file.
// path is the code checkout of repo, and the error gives the way forward there.
func refuseSecretFiles(repo *gitrepo.Repo, path, tip string) error {
	commits, err := unpublishedSecretCommits(repo, path, tip)
	if err != nil || len(commits) == 0 {
		return err
	}
	return fmt.Errorf("%w; way forward: %s", fabriccore.SecretFileError(commits, configengine.KeyName("fabric", SecretPathsKey)), fabriccore.SecretFileWayForward(path))
}

// holdsPublishableCommit reports whether repo holds the commit sha and a push of it publishes no secret file.
// path is the checkout of repo.
func holdsPublishableCommit(repo *gitrepo.Repo, path, sha string) (bool, error) {
	held, err := repo.HasCommit(sha)
	if err != nil || !held {
		return false, err
	}
	commits, err := unpublishedSecretCommits(repo, path, sha)
	if err != nil {
		return false, err
	}
	if len(commits) > 0 {
		logger.Warn("fabricengine: commit not pushed over a secret file", "path", path, "commit", sha, "error", fabriccore.SecretFileError(commits, configengine.KeyName("fabric", SecretPathsKey)))
	}
	return len(commits) == 0, nil
}

// pushRetriedTip pushes the job's checkout again after a rejection.
// A code side with no ceiling sends the branch's tip as it is now, once that tip is checked for secret files.
func (j *pushJob) pushRetriedTip() error {
	if j.side == fabriclayout.RepoCode && j.opts.ceiling == "" {
		// The branch may have been amended since its first check, which would leave that commit abandoned.
		tip, err := localBranchTip(j.repo, j.branch)
		if err != nil {
			return err
		}
		if err := refuseSecretFiles(j.repo, j.path, tip); err != nil {
			return err
		}
		j.facts.CheckedTip = tip
	}
	return pushCheckout(j.repo, j.path, j.branch, j.facts.SendLimit())
}

// readUnpushed reads whether the branch has unpushed commits, and for a code side which of them add a secret file.
func (j *pushJob) readUnpushed() {
	j.facts.UnpushedRead = true
	if j.side == fabriclayout.RepoCode {
		// Read ahead of the unpushed commits, so a commit made meanwhile is left to the next push.
		j.facts.CheckedTip = j.facts.Ceiling
		if j.facts.CheckedTip == "" {
			j.facts.CheckedTip, j.facts.SecretsErr = j.repo.CurrentSHA()
		}
	}
	j.facts.Unpushed, j.facts.UnpushedErr = j.repo.HasUnpushed()
	if j.facts.CheckedTip == "" || (!j.facts.Unpushed && j.facts.UnpushedErr == nil) {
		return
	}
	j.facts.SecretKey = configengine.KeyName("fabric", SecretPathsKey)
	j.facts.SecretCommits, j.facts.SecretsErr = unpublishedSecretCommits(j.repo, j.path, j.facts.CheckedTip)
}
