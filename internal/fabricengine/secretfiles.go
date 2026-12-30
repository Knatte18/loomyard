// secretfiles.go checks the commits a push would publish for secrets: files with a secret's name, and secrets in text.

package fabricengine

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/secretform"
)

// ErrSecretFile is wrapped by the error of a push refused because a commit origin lacks adds a secret.
var ErrSecretFile = fabriccore.ErrSecretFile

// secretKeys returns the full names of the config keys that adjust the check for secrets.
func secretKeys() fabriccore.SecretKeys {
	return fabriccore.SecretKeys{
		Paths:    configengine.KeyName("fabric", SecretPathsKey),
		Fixtures: configengine.KeyName("fabric", SecretFixturesKey),
	}
}

// secretRules is what the check for secrets goes by in one checkout.
type secretRules struct {
	// records is whether the checkout is one of the records repository, where the names of files do not count.
	records bool
	keys    fabriccore.SecretKeys
	// loadConfig returns the config that adjusts the check in the checkout at path.
	loadConfig func(path string) (Config, error)
}

// hubSecretRules returns the rules of the check in the hub's checkout at path.
func hubSecretRules(path string) secretRules {
	return secretRules{records: isRecordsCheckout(path), keys: secretKeys(), loadConfig: secretConfig}
}

// isRecordsCheckout reports whether path, a checkout in a hub, is one of the records repository, the board's included.
func isRecordsCheckout(path string) bool {
	name := filepath.Base(path)
	_, records := fabriclayout.WeftWarpSlug(name)
	return records || name == fabriclayout.BoltDirName
}

// secretConfig loads the fabric config that adjusts the check for secrets in the hub's checkout at path.
func secretConfig(path string) (Config, error) {
	if isRecordsCheckout(path) {
		return LoadConfig(configengine.Dirs{Board: fabriclayout.BoltDir(filepath.Dir(path))})
	}
	l, err := lymcwd.ResolveWorktree(path)
	if err != nil {
		return Config{}, err
	}
	return LoadConfig(ConfigDirs(l))
}

// unpublishedSecretCommits returns the commits up to tip that origin lacks and that add a secret.
// Origin holds what its branches held when last fetched or pushed.
// path is the hub's checkout of repo.
func unpublishedSecretCommits(repo *gitrepo.Repo, path, tip string) ([]fabriccore.SecretCommit, error) {
	return secretCommits(repo, path, tip, hubSecretRules(path))
}

// secretCommits returns the commits up to tip that origin lacks and that add a secret.
// path is the checkout of repo, and rules are what the check goes by there.
func secretCommits(repo *gitrepo.Repo, path, tip string, rules secretRules) ([]fabriccore.SecretCommit, error) {
	unpublished := gitrepo.CommitQuery{
		Tips:     []string{tip},
		HideRefs: []gitrepo.RefSet{{Glob: "refs/remotes/" + originRemoteName + "/*"}},
	}
	commits, err := commitsAddingSecretTexts(repo, unpublished)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: check the unpushed commits of %s for secrets: %w", path, err)
	}
	var added []gitrepo.CommitAdditions
	if !rules.records {
		if added, err = repo.AddedPaths(unpublished); err != nil {
			return nil, fmt.Errorf("fabricengine: check the unpushed commits of %s for secret files: %w", path, err)
		}
	}
	if len(commits) == 0 && len(added) == 0 {
		return nil, nil
	}
	config, err := rules.loadConfig(path)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: read what adjusts the check for secrets in %s: %w", path, err)
	}
	if commits, err = withoutFixtures(commits, config); err != nil {
		return nil, err
	}
	return withSecretFiles(commits, added, config)
}

// commitsAddingSecretTexts returns the commits query selects that add a line holding a secret, with those secrets.
func commitsAddingSecretTexts(repo *gitrepo.Repo, query gitrepo.CommitQuery) ([]fabriccore.SecretCommit, error) {
	runs, err := repo.AddedTexts(query)
	if err != nil {
		return nil, err
	}
	var commits []fabriccore.SecretCommit
	files := committedKeys{repo: repo, keys: map[committedFile][]keyInFile{}}
	reported := map[committedKey]bool{}
	for _, run := range runs {
		texts, err := files.secretsOfRun(run)
		if err != nil {
			return nil, err
		}
		for _, text := range texts {
			// A key that several runs of one commit reach is named once.
			if text.Form == secretform.PrivateKeyForm {
				key := committedKey{committedFile{run.Commit, run.Path}, text.Line}
				if reported[key] {
					continue
				}
				reported[key] = true
			}
			if len(commits) == 0 || commits[len(commits)-1].Commit != run.Commit {
				commits = append(commits, fabriccore.SecretCommit{Commit: run.Commit})
			}
			last := &commits[len(commits)-1]
			last.Texts = append(last.Texts, text)
		}
	}
	return commits, nil
}

// committedFile names a file as a commit leaves it.
type committedFile struct{ commit, path string }

// committedKey names a private key by its file and the line its header stands on.
type committedKey struct {
	file committedFile
	line int
}

// keyInFile is a private key of a committed file, with the number of the line its body ends on.
type keyInFile struct {
	text fabriccore.SecretText
	last int
}

// committedKeys finds the private keys that added lines belong to, reading each file of repo once.
type committedKeys struct {
	repo *gitrepo.Repo
	keys map[committedFile][]keyInFile
}

// secretsOfRun returns the secrets the lines of run hold or belong to.
func (c committedKeys) secretsOfRun(run gitrepo.AddedText) ([]fabriccore.SecretText, error) {
	var texts []fabriccore.SecretText
	foundKey := false
	for _, match := range secretform.Find(run.Text) {
		foundKey = foundKey || match.Form == secretform.PrivateKeyForm
		texts = append(texts, fabriccore.SecretText{
			Path: run.Path, Line: run.Line + match.Line, Form: match.Form, Fingerprint: match.Fingerprint,
		})
	}
	// A commit that replaces the body under an unchanged header adds no header, so the whole file is read.
	if foundKey || !secretform.HoldsKeyLines(run.Text) {
		return texts, nil
	}
	around, err := c.keysAround(run)
	return append(texts, around...), err
}

// keysAround returns the private keys of the file of run, as its commit leaves it, that share a line with run.
func (c committedKeys) keysAround(run gitrepo.AddedText) ([]fabriccore.SecretText, error) {
	file := committedFile{run.Commit, run.Path}
	keys, read := c.keys[file]
	if !read {
		// Git reads the file, since a push also runs in a repository the in-process reader cannot open.
		content, _, err := c.repo.FileAt(run.Commit, run.Path)
		if err != nil {
			return nil, err
		}
		for _, match := range secretform.Find(string(content)) {
			if match.Form == secretform.PrivateKeyForm {
				text := fabriccore.SecretText{Path: run.Path, Line: 1 + match.Line, Form: match.Form, Fingerprint: match.Fingerprint}
				keys = append(keys, keyInFile{text, 1 + match.LastLine})
			}
		}
		c.keys[file] = keys
	}
	runEnd := run.Line + strings.Count(run.Text, "\n")
	var shared []fabriccore.SecretText
	for _, key := range keys {
		if key.text.Line <= runEnd && key.last >= run.Line {
			shared = append(shared, key.text)
		}
	}
	return shared, nil
}

// withoutFixtures returns commits without the texts config lists as harmless, and without a commit left with none.
func withoutFixtures(commits []fabriccore.SecretCommit, config Config) ([]fabriccore.SecretCommit, error) {
	fixtures, err := config.SecretFixtureFingerprints()
	if err != nil {
		return nil, err
	}
	var kept []fabriccore.SecretCommit
	for _, commit := range commits {
		var texts []fabriccore.SecretText
		for _, text := range commit.Texts {
			if !fixtures[text.Fingerprint] {
				texts = append(texts, text)
			}
		}
		if len(texts) > 0 {
			kept = append(kept, fabriccore.SecretCommit{Commit: commit.Commit, Texts: texts})
		}
	}
	return kept, nil
}

// withSecretFiles returns commits joined by those of added that add a file with a secret's name, with those files.
func withSecretFiles(commits []fabriccore.SecretCommit, added []gitrepo.CommitAdditions, config Config) ([]fabriccore.SecretCommit, error) {
	matcher, err := config.SecretPathMatcher()
	if err != nil {
		return nil, err
	}
	position := map[string]int{}
	for i, commit := range commits {
		position[commit.Commit] = i
	}
	for _, addition := range added {
		var files []fabriccore.SecretHit
		for _, hit := range matcher.Hits(addition.Paths) {
			files = append(files, fabriccore.SecretHit(hit))
		}
		if len(files) == 0 {
			continue
		}
		if i, found := position[addition.Commit]; found {
			commits[i].Files = files
			continue
		}
		commits = append(commits, fabriccore.SecretCommit{Commit: addition.Commit, Files: files})
	}
	return commits, nil
}

// secretRefusal returns the error of a push refused over commits, with the way forward in the checkout at path.
// rules are what the check went by there.
func secretRefusal(commits []fabriccore.SecretCommit, path string, rules secretRules) error {
	return fmt.Errorf("%w; way forward: %s", fabriccore.SecretFileError(commits, rules.keys),
		fabriccore.SecretFileWayForward(path, rules.records))
}

// refuseSecretSeed returns an error wrapping ErrSecretFile when the seed of origin would publish a secret.
// It reads the records branch and the board of seed.
// The error names no config key, since the hub that would hold it is removed with the failed clone.
func refuseSecretSeed(seed *cloneSeed) error {
	records, board := gitrepo.New(seed.recordsPath), gitrepo.New(seed.boardDir)
	recordsTip, err := records.RefSHA("refs/heads/" + seed.recordsBranch)
	if err != nil {
		return fmt.Errorf("fabricengine: read the records branch %s to seed it: %w", seed.recordsBranch, err)
	}
	boardTip, err := board.CurrentSHA()
	if err != nil {
		return fmt.Errorf("fabricengine: read the board to seed it: %w", err)
	}
	for _, seeded := range []struct {
		repo      *gitrepo.Repo
		path, tip string
	}{{records, seed.recordsPath, recordsTip}, {board, seed.boardDir, boardTip}} {
		commits, err := unpublishedSecretCommits(seeded.repo, seeded.path, seeded.tip)
		if err != nil {
			return err
		}
		if len(commits) > 0 {
			return fmt.Errorf("%w; the text stems from what the clone was given, such as a URL that holds a token, so take it out there",
				fabriccore.SecretFileError(commits, fabriccore.SecretKeys{}))
		}
	}
	return nil
}

// refuseSecretFiles returns an error wrapping ErrSecretFile when a push of tip would publish a secret.
// path is the hub's checkout that holds tip, a full commit name, and the error gives the way forward there.
func refuseSecretFiles(reader *snapshotReader, path, tip string) error {
	commits, err := reader.unpublishedSecrets(path, tip)
	if err != nil || len(commits) == 0 {
		return err
	}
	return secretRefusal(commits, path, hubSecretRules(path))
}

// holdsPublishableCommit reports whether the checkout at path holds the commit sha and a push of it publishes no secret.
func holdsPublishableCommit(reader *snapshotReader, path, sha string) (bool, error) {
	held, err := reader.repo(path).HasCommit(sha)
	if err != nil || !held {
		return false, err
	}
	commits, err := reader.unpublishedSecrets(path, sha)
	if err != nil {
		return false, err
	}
	if len(commits) > 0 {
		logger.Warn("fabricengine: commit not pushed over a secret", "path", path, "commit", sha, "error", fabriccore.SecretFileError(commits, secretKeys()))
	}
	return len(commits) == 0, nil
}

// pushRetriedTip pushes the job's checkout again after a rejection.
// With no ceiling it sends the branch's tip as it is now.
func (j *pushJob) pushRetriedTip() error {
	tip := j.opts.ceiling
	if tip == "" {
		// The branch may have been amended since its first check, which would leave that commit abandoned.
		var err error
		if tip, err = localBranchTip(j.repo, j.branch); err != nil {
			return err
		}
	}
	return publishBranch(j.reads, branchPublication{dir: j.path, branch: j.branch, commit: tip})
}

// readUnpushed reads whether the branch has unpushed commits, and which of them add a secret.
func (j *pushJob) readUnpushed() {
	j.facts.UnpushedRead = true
	// Read ahead of the unpushed commits, so a commit made meanwhile is left to the next push.
	j.facts.CheckedTip = j.facts.Ceiling
	if j.facts.CheckedTip == "" {
		j.facts.CheckedTip, j.facts.SecretsErr = j.repo.CurrentSHA()
	}
	j.facts.Unpushed, j.facts.UnpushedErr = j.repo.HasUnpushed()
	if j.facts.CheckedTip == "" {
		return
	}
	if !j.facts.Unpushed && j.facts.UnpushedErr == nil {
		// The upstream holds the branch already, so sending it publishes nothing.
		j.reads.rememberClean(j.path, j.facts.CheckedTip)
		return
	}
	j.facts.SecretKeys = secretKeys()
	j.facts.SecretCommits, j.facts.SecretsErr = j.reads.unpublishedSecrets(j.path, j.facts.CheckedTip)
}
