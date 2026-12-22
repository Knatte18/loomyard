// tagdelete_integration_test.go tests Repo.DeleteRemoteTagsLeased against a real bare remote.
// One call answers each tag its own outcome, and a call past the per-push ref cap goes out in several pushes.

package gitrepo_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDeleteRemoteTagsLeased(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	namespace := gitrepo.RefNamespace{Heads: "refs/lym/heads/", Tags: "refs/lym/tags/"}

	t.Run("each tag in one call is answered its own outcome", func(t *testing.T) {
		t.Parallel()

		container, bareRemote, clonePath, repo := gitrepo.NewPushedMainClone(t)
		first := gitkit.RevParse(t, clonePath, "HEAD")
		second := gitkit.CommitFile(t, clonePath, "second.txt", "second", "second commit")
		gitkit.Git(t, clonePath, "push", "origin", first+":"+namespace.Tag("a"), first+":"+namespace.Tag("b"))
		gitkit.Git(t, clonePath, "push", "--force", "origin", second+":"+namespace.Tag("b"))

		tags := []gitrepo.TagLease{{Name: "a", Expect: first}, {Name: "b", Expect: first}, {Name: "gone", Expect: first}}
		errs := repo.DeleteRemoteTagsLeased("origin", tags, namespace)

		if len(errs) != len(tags) {
			t.Fatalf("DeleteRemoteTagsLeased() returned %d errors; want %d", len(errs), len(tags))
		}
		if errs[0] != nil {
			t.Errorf("DeleteRemoteTagsLeased() for a = %v; want nil", errs[0])
		}
		for i, name := range []string{"b", "gone"} {
			err := errs[i+1]
			if !errors.Is(err, gitrepo.ErrLeaseRejected) {
				t.Errorf("DeleteRemoteTagsLeased() for %s = %v; want ErrLeaseRejected", name, err)
			} else if !strings.Contains(err.Error(), name) {
				t.Errorf("DeleteRemoteTagsLeased() for %s = %q; want it to name the tag", name, err)
			}
		}
		listed := gitkit.Git(t, container, "ls-remote", bareRemote, "refs/lym/tags/*")
		if want := second + "\t" + namespace.Tag("b"); listed != want {
			t.Errorf("origin's tags after the call = %q; want only %q", listed, want)
		}
	})

	t.Run("a call past the per-push cap deletes every tag in several pushes", func(t *testing.T) {
		t.Parallel()

		container, bareRemote, clonePath, repo := gitrepo.NewPushedMainClone(t)
		tip := gitkit.RevParse(t, clonePath, "HEAD")
		pushArgs := []string{"push", "origin"}
		var tags []gitrepo.TagLease
		for i := range gitrepo.MaxRefsPerPush + 1 {
			name := fmt.Sprintf("tag-%03d", i)
			pushArgs = append(pushArgs, tip+":"+namespace.Tag(name))
			tags = append(tags, gitrepo.TagLease{Name: name, Expect: tip})
		}
		gitkit.Git(t, clonePath, pushArgs...)

		hookRuns := filepath.Join(container, "hook-runs")
		hook := "#!/bin/sh\necho ran >> '" + filepath.ToSlash(hookRuns) + "'\n"
		if err := os.WriteFile(filepath.Join(bareRemote, "hooks", "pre-receive"), []byte(hook), 0o755); err != nil {
			t.Fatalf("write pre-receive hook: %v", err)
		}

		errs := repo.DeleteRemoteTagsLeased("origin", tags, namespace)

		for i, err := range errs {
			if err != nil {
				t.Errorf("DeleteRemoteTagsLeased() for %s = %v; want nil", tags[i].Name, err)
			}
		}
		if listed := gitkit.Git(t, container, "ls-remote", bareRemote, "refs/lym/tags/*"); listed != "" {
			t.Errorf("origin's tags after the call = %q; want none", listed)
		}
		runs, err := os.ReadFile(hookRuns)
		if err != nil {
			t.Fatalf("read the hook's run log: %v", err)
		}
		if got := strings.Count(string(runs), "ran"); got != 2 {
			t.Errorf("pushes origin received = %d; want 2", got)
		}
	})
}
