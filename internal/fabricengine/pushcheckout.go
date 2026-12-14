// pushcheckout.go sends one checkout's branch to origin without rebasing.

package fabricengine

import "github.com/Knatte18/loomyard/internal/gitrepo"

// pushCheckout runs the rebase-free push of branch from the checkout at path, under the namespace of its repository.
// A non-empty ceiling sends branch no commit past it.
// With no ceiling and an empty branch, it pushes the checked-out branch.
func pushCheckout(repo *gitrepo.Repo, path, branch, ceiling string) error {
	ns, err := originNamespaceAt(repo, path)
	if err != nil {
		return err
	}
	switch {
	case ceiling != "":
		// The empty remote makes it the default push, which gives a branch with no upstream its upstream.
		return repo.PushCommit("", ceiling, branch, ns)
	case branch != "":
		return repo.PushBranch("", branch, ns)
	}
	return repo.PushRebaseFree(ns)
}
