// recordslayout.go reads the one-repository hub layout from a store's fetch refspecs.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// oneRepositoryNamespace returns the ref namespace of a one-repository hub's records store.
func oneRepositoryNamespace() gitrepo.RefNamespace {
	return gitrepo.RefNamespace{
		Heads: fabriclayout.RecordsNamespaceRoot + fabriclayout.RecordsNamespaceHeads,
		Tags:  fabriclayout.RecordsNamespaceRoot + fabriclayout.RecordsNamespaceTags,
	}
}

// ErrRecordsLayout is matched by the error of a one-repository records store whose origin layout cannot be read.
// The error's message names the git config that restores the layout.
var ErrRecordsLayout = errors.New("the records store's origin layout cannot be read")

// namespaceAnswers caches originNamespaceAt's answers for the process, keyed by the cleaned store path.
var namespaceAnswers sync.Map

// originNamespaceAt returns the remote ref namespace of the repository whose worktree is at dir.
// It reads the namespace from the repository's origin fetch refspecs.
// A refspec whose source starts under the records namespace's branches answers the one-repository namespace.
// Any other store, a code store with git's default refspecs included, answers the identity namespace.
// A dir that does not exist or holds no .git entry answers identity and is not cached,
// so a store created there later is read then.
// A repository with no origin remote answers identity, and a read of an existing store is cached for the process.
// A store that holds the prime's records branch key or a push refspec into the namespace is a records store.
// So is one with a branch whose merge setting names a ref under the namespace.
// For such a store a missing namespaced fetch refspec or a missing origin is an error naming the way forward:
// read as identity, its board would push to origin's code branches.
// That error matches ErrRecordsLayout.
// A failed config read is returned as an error, and no error is cached.
// repo is the handle on dir.
func originNamespaceAt(repo *gitrepo.Repo, dir string) (gitrepo.RefNamespace, error) {
	key := filepath.Clean(dir)
	if cached, found := namespaceAnswers.Load(key); found {
		return cached.(gitrepo.RefNamespace), nil
	}
	if _, err := os.Lstat(filepath.Join(key, ".git")); errors.Is(err, os.ErrNotExist) {
		return gitrepo.RefNamespace{}, nil
	} else if err != nil {
		return gitrepo.RefNamespace{}, fmt.Errorf("fabricengine: look for the repository at %s: %w", key, err)
	}

	refspecs, err := repo.RemoteFetchRefspecs(originRemoteName)
	originMissing := errors.Is(err, gitrepo.ErrRemoteNotConfigured)
	if err != nil && !originMissing {
		return gitrepo.RefNamespace{}, fmt.Errorf("fabricengine: read the layout of the repository at %s: %w", key, err)
	}

	heads, tags, namespaced := fabriccore.RecordsNamespaceOf(refspecs)
	answer := gitrepo.RefNamespace{Heads: heads, Tags: tags}
	if !namespaced {
		claim, err := recordsStoreClaim(repo)
		if err != nil {
			return gitrepo.RefNamespace{}, fmt.Errorf("fabricengine: read the layout of the repository at %s: %w", key, err)
		}
		if claim != "" {
			return gitrepo.RefNamespace{}, &sentinelError{sentinel: ErrRecordsLayout, msg: fabriccore.RecordsLayoutMessage(key, claim, originRemoteName, originMissing)}
		}
	}
	namespaceAnswers.Store(key, answer)
	return answer, nil
}

// recordsStoreClaim names the setting that marks the repository of repo a one-repository records store.
// It returns empty when no setting does.
func recordsStoreClaim(repo *gitrepo.Repo) (string, error) {
	pushKey := "remote." + originRemoteName + ".push"
	pattern := "^(" + strings.ReplaceAll(pushKey, ".", `\.`) + "|" + strings.ReplaceAll(strings.ToLower(fabriclayout.PrimeRecordsBranchKey), ".", `\.`) + `|branch\..+\.merge)$`
	entries, err := repo.ConfigEntries(pattern)
	if err != nil {
		return "", err
	}
	settings := make([]fabriccore.ConfigSetting, len(entries))
	for i, entry := range entries {
		settings[i] = fabriccore.ConfigSetting{Key: entry.Key, Value: entry.Value}
	}
	return fabriccore.RecordsStoreClaim(settings, pushKey), nil
}

// OriginRefNamesAt returns the origin ref names of branch and of the tag under the layout of the repository at dir.
// A one-repository records store keeps both under its refs/lym/ namespace;
// any other repository keeps them under refs/heads/ and refs/tags/.
// It serves a command a person runs by hand, which must name the ref the store's origin holds.
func OriginRefNamesAt(dir, branch, tag string) (branchRef, tagRef string, err error) {
	ns, err := originNamespaceAt(newSnapshotReader("", nil).repo(dir), dir)
	if err != nil {
		return "", "", err
	}
	return ns.Branch(branch), ns.Tag(tag), nil
}

// legacyBoltBranch is the branch an earlier one-repository layout kept its board on.
// It is a branch lym owned in that layout, never read from git.
// A clone reads it only to recognise the layout and refuse it.
const legacyBoltBranch = "lym-bolt"

// readOriginLayout reads origin's default branch, its records-namespace branches and the earlier layout's board branch.
// It lists origin once through cwd, the handle on the clone's working directory,
// so a clone learns the layout before it creates anything.
// An unreachable origin fails with the probe error prefix, and an unborn origin reads as an empty layout.
func readOriginLayout(cwd *gitrepo.Repo, url string) (fabriccore.OriginLayout, error) {
	ns := oneRepositoryNamespace()
	legacyRef := "refs/heads/" + legacyBoltBranch
	listing, err := cwd.ListRemote(filepath.ToSlash(url), gitrepo.RemoteQuery{
		Symrefs:  true,
		Patterns: []string{"HEAD", ns.Branch("*"), legacyRef},
	})
	if err != nil {
		return fabriccore.OriginLayout{}, wrapProbeError(url, err)
	}

	advertised := make(map[string]string, len(listing.Refs))
	for _, ref := range listing.Refs {
		if !ref.Peeled {
			advertised[ref.Name] = ref.SHA
		}
	}
	layout := fabriccore.OriginLayoutOf(listing.Symrefs["HEAD"], advertised, legacyRef)
	layout.AnchorFile, layout.LymDir = lymcwd.AnchorFileName, lymdirs.LymDirName
	return layout, nil
}

// refuseOneURLClone refuses a one-URL clone that origin's layout rules out, each refusal naming its way forward.
// When the decision rests on the default branch's root, it is read through a throwaway shallow clone under cwd.
// The clone is made and read through reader.
func refuseOneURLClone(reader *snapshotReader, cwd string, layout fabriccore.OriginLayout, opts fabriclayout.CloneOptions) error {
	refusal, needProbe := fabriccore.OneURLCloneRefusal(layout, opts, nil)
	if needProbe {
		bindingFound, recordsFound, err := probeCodeOriginRoot(reader, cwd, opts.WeftURL)
		if err != nil {
			return err
		}
		refusal, _ = fabriccore.OneURLCloneRefusal(layout, opts, &fabriccore.CodeRootProbe{BindingFound: bindingFound, RecordsFound: recordsFound})
	}
	if refusal != "" {
		return errors.New(refusal)
	}
	return nil
}
