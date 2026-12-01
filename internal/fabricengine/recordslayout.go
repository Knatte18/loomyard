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
	"github.com/Knatte18/loomyard/internal/gitexec"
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
func originNamespaceAt(dir string) (gitrepo.RefNamespace, error) {
	key := filepath.Clean(dir)
	if cached, found := namespaceAnswers.Load(key); found {
		return cached.(gitrepo.RefNamespace), nil
	}
	if _, err := os.Lstat(filepath.Join(key, ".git")); errors.Is(err, os.ErrNotExist) {
		return gitrepo.RefNamespace{}, nil
	} else if err != nil {
		return gitrepo.RefNamespace{}, fmt.Errorf("fabricengine: look for the repository at %s: %w", key, err)
	}

	refspecs, err := gitrepo.New(key).RemoteFetchRefspecs(originRemoteName)
	originMissing := errors.Is(err, gitrepo.ErrRemoteNotConfigured)
	if err != nil && !originMissing {
		return gitrepo.RefNamespace{}, fmt.Errorf("fabricengine: read the layout of the repository at %s: %w", key, err)
	}

	heads, tags, namespaced := fabriccore.RecordsNamespaceOf(refspecs)
	answer := gitrepo.RefNamespace{Heads: heads, Tags: tags}
	if !namespaced {
		claim, err := recordsStoreClaim(key)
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

// recordsStoreClaim names the setting that marks the repository at dir a one-repository records store.
// It returns empty when no setting does.
func recordsStoreClaim(dir string) (string, error) {
	pushKey := "remote." + originRemoteName + ".push"
	pattern := "^(" + strings.ReplaceAll(pushKey, ".", `\.`) + "|" + strings.ReplaceAll(strings.ToLower(fabriclayout.PrimeRecordsBranchKey), ".", `\.`) + `|branch\..+\.merge)$`
	listing, err := gitexec.Run([]string{"config", "--get-regexp", pattern}, dir)
	var gitErr *gitexec.GitError
	if errors.As(err, &gitErr) && gitErr.ExitCode == 1 {
		// git config exits 1 when no key matches.
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return fabriccore.RecordsStoreClaim(listing, pushKey), nil
}

// OriginRefNamesAt returns the origin ref names of branch and of the tag under the layout of the repository at dir.
// A one-repository records store keeps both under its refs/lym/ namespace;
// any other repository keeps them under refs/heads/ and refs/tags/.
// It serves a command a person runs by hand, which must name the ref the store's origin holds.
func OriginRefNamesAt(dir, branch, tag string) (branchRef, tagRef string, err error) {
	ns, err := originNamespaceAt(dir)
	if err != nil {
		return "", "", err
	}
	return ns.Branch(branch), ns.Tag(tag), nil
}

// legacyBoltBranch is the branch an earlier one-repository layout kept its board on.
// It is a branch lym owned in that layout, never read from git.
// A clone reads it only to recognise the layout and refuse it.
const legacyBoltBranch = "lym-bolt"

// originLayout is what a one-URL clone reads from origin before it creates anything.
type originLayout struct {
	fabriccore.OriginLayout
}

// readOriginLayout reads origin's default branch, its records-namespace branches and the earlier layout's board branch.
// It runs one ls-remote against url from cwd, so a clone learns the layout before it creates anything.
// An unreachable origin fails with the probe error prefix, and an unborn origin reads as an empty layout.
func readOriginLayout(cwd, url string) (originLayout, error) {
	ns := oneRepositoryNamespace()
	legacyRef := "refs/heads/" + legacyBoltBranch
	out, err := gitexec.Run([]string{"ls-remote", "--symref", filepath.ToSlash(url), "HEAD", ns.Branch("*"), legacyRef}, cwd)
	if err != nil {
		return originLayout{}, wrapProbeError(url, "ls-remote", err)
	}

	layout := originLayout{fabriccore.ParseOriginLayout(out, legacyRef)}
	layout.AnchorFile, layout.LymDir = lymcwd.AnchorFileName, lymdirs.LymDirName
	return layout, nil
}

// refuseOneURLClone refuses a one-URL clone that origin's layout rules out, each refusal naming its way forward.
// When the decision rests on the default branch's root, it is read through a throwaway shallow clone under cwd.
func refuseOneURLClone(cwd string, layout originLayout, opts fabriclayout.CloneOptions) error {
	refusal, needProbe := fabriccore.OneURLCloneRefusal(layout.OriginLayout, opts, nil)
	if needProbe {
		bindingFound, recordsFound, err := probeCodeOriginRoot(cwd, opts.WeftURL)
		if err != nil {
			return err
		}
		refusal, _ = fabriccore.OneURLCloneRefusal(layout.OriginLayout, opts, &fabriccore.CodeRootProbe{BindingFound: bindingFound, RecordsFound: recordsFound})
	}
	if refusal != "" {
		return errors.New(refusal)
	}
	return nil
}
