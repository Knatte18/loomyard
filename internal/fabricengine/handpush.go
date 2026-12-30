// handpush.go runs a push by hand, given as git's own arguments, behind the check for secrets.

package fabricengine

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// HandPush runs `git push` with args in the directory dir, an absolute path, and returns the refspecs it sent.
// It serves any repository, one outside a hub included, and any ref to a commit, also a deletion.
// A push that would publish a secret is not run, and returns an error wrapping ErrSecretFile with the way forward.
// The check reads the commits origin lacks, whatever remote the push names.
func HandPush(dir string, args []string) ([]string, error) {
	root, _, err := dotgit.FindRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: find the repository to push: %w", err)
	}
	rules := hubSecretRules(root)
	inHub := pathPresent(fabriclayout.BoltDir(filepath.Dir(root)))
	if !inHub {
		// Outside a hub nothing configures the check, so what lym ships decides alone,
		// and a directory's name does not make it a records checkout.
		rules = secretRules{loadConfig: func(string) (Config, error) { return Config{}, nil }}
	}
	repo := gitrepo.New(root)
	return repo.PushArgs(args, func(sources []string) error {
		for _, source := range sources {
			commits, err := secretCommits(repo, root, source, rules)
			if err != nil {
				return err
			}
			if len(commits) == 0 {
				continue
			}
			refusal := secretRefusal(commits, root, rules)
			if !inHub && slices.ContainsFunc(commits, func(commit fabriccore.SecretCommit) bool { return len(commit.Texts) > 0 }) {
				refusal = fmt.Errorf("%w; a text that only looks like a secret is pushed by the operator from their own shell", refusal)
			}
			return refusal
		}
		return nil
	})
}
