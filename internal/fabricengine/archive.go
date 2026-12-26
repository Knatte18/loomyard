// archive.go holds the helpers that archive the tips a teardown deletes, under archive/<slug>/ tags.
// They create a tag, push it to the store's archive prefix on origin and read a local branch's tip.
// Tag creation and push destroy nothing, so they stay out of destroy.go.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// archiveTagPushHook, nil in production, runs before each archive-tag push attempt with the tag's full ref.
// An error it returns is that attempt's failure.
var archiveTagPushHook func(tagRef string) error

// archiveTagPushDelays returns the sleeps between attempts of an archive-tag push the remote refuses retryably.
// A teardown archives while it holds the pair's teardown lock exclusively,
// and other work contends for that lock,
// so the schedule waits out a remote hiccup of about a minute;
// a plain push's shorter schedule would fail the teardown.
func archiveTagPushDelays() []time.Duration {
	return []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second}
}

// ErrArchiveFailed is the sentinel every archive error wraps.
// A failed archive leaves the pair untouched, so a plain re-run retries it.
// The message names neither side of the pair, for callers outside the fabric vocabulary.
var ErrArchiveFailed = errors.New("archiving the pair's records before teardown failed")

// archiveTagNamespaceAt returns the origin namespace the archive tags of the repository at dir live under.
// A store that reads the one-repository namespace keeps its tags there.
// A code store whose hub's records store reads that namespace has a prefix of its own below the namespace root,
// so no archive tag of a one-repository hub lands under origin's plain refs/tags/.
// Any other repository, and a dir that holds no repository, keeps its tags under refs/tags/.
func archiveTagNamespaceAt(reader *snapshotReader, dir string) (gitrepo.RefNamespace, error) {
	identity := gitrepo.RefNamespace{}
	repo := reader.repo(dir)
	ns, err := originNamespaceAt(repo, dir)
	if err != nil || ns != identity {
		return ns, err
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err != nil {
		return identity, nil
	}
	commonDir, err := repo.CommonDir()
	if err != nil {
		return identity, fmt.Errorf("fabricengine: find the hub of the repository at %s: %w", dir, err)
	}
	if filepath.Base(commonDir) != ".git" {
		return identity, nil
	}
	prime := filepath.Dir(commonDir)
	recordsRoot := weftname.SiblingPath(filepath.Dir(prime), filepath.Base(prime))
	recordsNamespace, err := originNamespaceAt(reader.repo(recordsRoot), recordsRoot)
	if err != nil || recordsNamespace == identity {
		return identity, err
	}
	return gitrepo.RefNamespace{Tags: fabriclayout.RecordsNamespaceRoot + fabriclayout.RecordsNamespaceCodeTags}, nil
}

// pushArchiveTag pushes the tag named tag in the repo at repoDir to origin, under the store's own archive prefix.
// Some push refusals are retried over the archive delay schedule.
// Those are a bare "(failed)", "cannot lock ref" and "missing necessary objects".
// A nil sleep sleeps for real.
// A tag that would publish a secret is not pushed, and returns an error wrapping ErrSecretFile.
// KindTagPushed is recorded on rec only after the push observably succeeded.
func pushArchiveTag(rec *Mutations, reader *snapshotReader, repoDir, tag string, sleep func(time.Duration)) error {
	tagRef := "refs/tags/" + tag
	repo := reader.repo(repoDir)
	ns, err := archiveTagNamespaceAt(reader, repoDir)
	if err != nil {
		return fmt.Errorf("push archive tag %q to %q: %w", tag, originRemoteName, err)
	}
	if err := refuseSecretFiles(repo, repoDir, tagRef); err != nil {
		return fmt.Errorf("push archive tag %q to %q: %w", tag, originRemoteName, err)
	}

	pushTag := func() error {
		if archiveTagPushHook != nil {
			if err := archiveTagPushHook(tagRef); err != nil {
				return err
			}
		}
		return repo.PushTag(originRemoteName, tag, ns)
	}
	if err := gitrepo.PushWithRetryReasons(pushTag, tagRef, ns, archiveTagPushDelays(), sleep, []string{"missing necessary objects"}); err != nil {
		return fmt.Errorf("push archive tag %q to %q: %w", tag, originRemoteName, err)
	}
	rec.Append(fabriclayout.KindTagPushed, repoDir, tag)
	return nil
}

// createTagAt tags tip as tag in repo, touching no remote.
// A tag already at tip is reused.
// side is the branch's side, as an error names it.
func createTagAt(repo *gitrepo.Repo, tag, tip, side string) error {
	existing, found, err := repo.RefObject("refs/tags/" + tag)
	if err != nil {
		return fmt.Errorf("look up archive tag %q: %w", tag, err)
	}
	switch {
	case !found:
		if err := repo.CreateTag(tag, tip); err != nil {
			return fmt.Errorf("create archive tag %q at %s: %w", tag, tip, err)
		}
	case existing != tip:
		return fmt.Errorf("archive tag %q already exists at %s, not the %s tip %s", tag, existing, side, tip)
	}
	return nil
}

// localBranchTip returns the full SHA of refs/heads/<branch> in repo, or "" when the branch does not exist.
func localBranchTip(repo *gitrepo.Repo, branch string) (string, error) {
	tip, _, err := repo.RefObject("refs/heads/" + branch)
	if err != nil {
		return "", fmt.Errorf("resolve branch %q: %w", branch, err)
	}
	return tip, nil
}
