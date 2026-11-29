// archive.go holds the helpers that archive the tips a teardown deletes, under archive/<slug>/ tags.
// They create a tag, push it to the store's archive prefix on origin and read a local branch's tip.
// The tags keep the run records on those tips reachable after their branch is gone.
// Tag creation and push destroy nothing, so they stay out of destroy.go.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// archiveTagPushHook is nil in production.
// When set, it runs before each attempt of an archive-tag push with the tag's full ref.
// An error it returns is that attempt's failure.
var archiveTagPushHook func(tagRef string) error

// archiveTagPushDelays returns the sleeps between attempts of an archive-tag push the remote refuses retryably.
// The delays double from 2 s to 32 s, six attempts in all.
// A teardown archives while it holds the pair's teardown lock exclusively.
// The pair's pushes, an Add and a discard of the slug, contend for that lock too.
// So the schedule waits out a remote hiccup of about a minute; a plain push's shorter schedule would fail the row.
func archiveTagPushDelays() []time.Duration {
	return []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second}
}

// ErrArchiveFailed is the sentinel every archive error wraps.
// A teardown caller tests for it with errors.Is to tell a failed archive from other refusals.
// A failed archive leaves the pair untouched, so a plain re-run retries it.
// The message names neither side of the pair, for callers outside the fabric vocabulary.
var ErrArchiveFailed = errors.New("archiving the pair's records before teardown failed")

// archiveTaskTip archives tip, a commit of the task branch of slug, under its archive tag in the repo at repoDir.
// The tag is archive/<slug>/<first 12 hex of tip>, and it is pushed to the repo's origin.
// A tag already at tip is reused, and a tag of that name elsewhere is refused.
// A push the remote refuses retryably is retried on the archive push's delay schedule, sleeping through sleep.
// A nil sleep sleeps for real.
// Every returned error wraps ErrArchiveFailed.
// KindTagPushed is recorded on rec only after the push observably succeeded.
func archiveTaskTip(rec *Mutations, repoDir, slug, tip string, sleep func(time.Duration)) (string, error) {
	tag, err := tagAndPushArchiveTip(rec, repoDir, slug, tip, "task", sleep)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrArchiveFailed, err)
	}
	return tag, nil
}

// tagAndPushArchiveTip tags tip under its archive name in the repo at repoDir and pushes that tag to origin.
// The name is archive/<slug>/<first 12 hex of tip>, and a tag already at tip is reused.
// side names the branch's side, weft or task, in the refusal for a tag of that name sitting elsewhere.
// A push refused with a bare "(failed)", "cannot lock ref" or "missing necessary objects" is retried.
// Retries wait on the archive push's delay schedule, sleeping through sleep.
func tagAndPushArchiveTip(rec *Mutations, repoDir, slug, tip, side string, sleep func(time.Duration)) (string, error) {
	tag, err := createArchiveTag(repoDir, slug, tip, side)
	if err != nil {
		return "", err
	}
	if err := pushArchiveTag(rec, repoDir, tag, sleep); err != nil {
		return "", err
	}
	return tag, nil
}

// archiveTagNamespaceAt returns the origin namespace the archive tags of the repository at dir live under.
// A store that reads the one-repository namespace keeps its tags there.
// A code store whose hub's records store reads that namespace has a prefix of its own below the namespace root.
// So no archive tag of a one-repository hub lands under origin's plain refs/tags/.
// Neither store lists or fetches the other's tags and commits.
// The hub's records store is the records sibling of the code store's prime worktree.
// How either store spells origin's URL plays no part.
// Any other repository, and a dir that holds no repository, keeps its tags under refs/tags/.
// A records store whose layout cannot be read is an error, so no tag is pushed to a namespace guessed past it.
func archiveTagNamespaceAt(dir string) (gitrepo.RefNamespace, error) {
	identity := gitrepo.RefNamespace{}
	ns, err := originNamespaceAt(dir)
	if err != nil || ns != identity {
		return ns, err
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err != nil {
		return identity, nil
	}
	commonDir, err := gitrepo.New(dir).CommonDir()
	if err != nil {
		return identity, fmt.Errorf("fabricengine: find the hub of the repository at %s: %w", dir, err)
	}
	if filepath.Base(commonDir) != ".git" {
		return identity, nil
	}
	prime := filepath.Dir(commonDir)
	recordsRoot := weftname.SiblingPath(filepath.Dir(prime), filepath.Base(prime))
	recordsNamespace, err := originNamespaceAt(recordsRoot)
	if err != nil || recordsNamespace == identity {
		return identity, err
	}
	return gitrepo.RefNamespace{Tags: fabriclayout.RecordsNamespaceRoot + fabriclayout.RecordsNamespaceCodeTags}, nil
}

// pushArchiveTag pushes the tag named tag in the repo at repoDir to origin.
// The tag lands under the store's own archive prefix on origin:
// a one-repository hub gives each of its stores one below the records namespace root;
// any other repository pushes to refs/tags/.
// A push refused with a bare "(failed)", "cannot lock ref" or "missing necessary objects" is retried.
// The retries follow the archive push's delay schedule and sleep through sleep; a nil sleep sleeps for real.
// KindTagPushed is recorded on rec only after the push observably succeeded.
func pushArchiveTag(rec *Mutations, repoDir, tag string, sleep func(time.Duration)) error {
	tagRef := "refs/tags/" + tag
	ns, err := archiveTagNamespaceAt(repoDir)
	if err != nil {
		return fmt.Errorf("push archive tag %q to %q: %w", tag, originRemoteName, err)
	}

	pushTag := func() error {
		if archiveTagPushHook != nil {
			if err := archiveTagPushHook(tagRef); err != nil {
				return err
			}
		}
		_, err := gitexec.Run([]string{"push", originRemoteName, tagRef + ":" + ns.Tag(tag)}, repoDir)
		return err
	}
	if err := gitrepo.PushWithRetryReasons(pushTag, tagRef, ns, archiveTagPushDelays(), sleep, []string{"missing necessary objects"}); err != nil {
		return fmt.Errorf("push archive tag %q to %q: %w", tag, originRemoteName, err)
	}
	rec.Append(fabriclayout.KindTagPushed, repoDir, tag)
	return nil
}

// createArchiveTag tags tip as archive/<slug>/<first 12 hex of tip> in the repo at repoDir.
// It touches no remote and returns the tag name.
// A tag already at tip is reused.
// A tag of that name at another commit is refused, and the error names side as the branch's side.
// A teardown takes it before it deletes a branch locally,
// so the tip stays reachable while the tag's push is still to come.
func createArchiveTag(repoDir, slug, tip, side string) (string, error) {
	tag := fabriclayout.ArchiveTagName(slug, tip)
	if err := createTagAt(repoDir, tag, tip, side); err != nil {
		return "", err
	}
	return tag, nil
}

// createTagAt tags tip as tag in the repo at repoDir, touching no remote.
// A tag already at tip is reused.
// A tag of that name at another commit is refused, and the error names side as the branch's side.
func createTagAt(repoDir, tag, tip, side string) error {
	existing, err := gitexec.Run([]string{"for-each-ref", "--format=%(objectname)", "refs/tags/" + tag}, repoDir)
	if err != nil {
		return fmt.Errorf("look up archive tag %q: %w", tag, err)
	}
	switch existing = strings.TrimSpace(existing); {
	case existing == "":
		if _, err := gitexec.Run([]string{"tag", tag, tip}, repoDir); err != nil {
			return fmt.Errorf("create archive tag %q at %s: %w", tag, tip, err)
		}
	case existing != tip:
		return fmt.Errorf("archive tag %q already exists at %s, not the %s tip %s", tag, existing, side, tip)
	}
	return nil
}

// localBranchTip returns the full SHA of refs/heads/<branch> in the repo at repoDir.
// It returns an empty SHA when the branch does not exist.
func localBranchTip(repoDir, branch string) (string, error) {
	out, err := gitexec.Run([]string{"for-each-ref", "--format=%(objectname)", "refs/heads/" + branch}, repoDir)
	if err != nil {
		return "", fmt.Errorf("resolve branch %q: %w", branch, err)
	}
	return strings.TrimSpace(out), nil
}
