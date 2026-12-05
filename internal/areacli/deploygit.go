// deploygit.go holds the git calls and the checks of `lym area deploy`, and the run of the area file's deploy command.
// Git runs only in the deploy clone, and only against the URL built from the area file.

package areacli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// deployCloneDirName is the directory in the area state directory that holds the deploy clone.
	deployCloneDirName = "deploy-clone"
	// deployFetchedRef is the ref of the deploy clone that takes the fetched deploy branch.
	deployFetchedRef = "refs/lym/deploy-fetched"
	// githubURLPrefix and githubURLSuffix frame the repository of the area file into the URL the deploy clones.
	githubURLPrefix = "https://github.com/"
	githubURLSuffix = ".git"
)

var (
	// repositoryPattern is an owner and a name, neither opening with a hyphen.
	repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*/[A-Za-z0-9_.][A-Za-z0-9_.-]*$`)
	// branchPattern is a branch name of the characters git takes in a ref, none opening with a hyphen.
	branchPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]*$`)
)

// deployTarget is what the area file says to deploy and how.
type deployTarget struct {
	repository string
	url        string
	branch     string
	command    string
}

// deployTargetOf reads the deploy target from file, and refuses a missing or malformed setting.
// It makes no git call, so a malformed value never reaches git.
func deployTargetOf(file areaengine.File, p places) (deployTarget, error) {
	wayForward := fmt.Sprintf("way forward: write repository, deploy and deploy_branch into the area file %s from a host shell", p.areaFile())
	var missing []string
	for _, setting := range []struct{ key, value string }{
		{"repository", file.Repository}, {"deploy", file.Deploy}, {"deploy_branch", file.DeployBranch},
	} {
		if setting.value == "" {
			missing = append(missing, setting.key)
		}
	}
	if len(missing) != 0 {
		return deployTarget{}, fmt.Errorf("area: the area file %s lacks %s; %s", p.areaFile(), strings.Join(missing, ", "), wayForward)
	}
	if !validRepository(file.Repository) {
		return deployTarget{}, fmt.Errorf("area: the repository %q of the area file is not <owner>/<name>; %s", file.Repository, wayForward)
	}
	if !validBranch(file.DeployBranch) {
		return deployTarget{}, fmt.Errorf("area: the deploy_branch %q of the area file is no branch name; %s", file.DeployBranch, wayForward)
	}
	return deployTarget{
		repository: file.Repository,
		url:        githubURLPrefix + file.Repository + githubURLSuffix,
		branch:     file.DeployBranch,
		command:    file.Deploy,
	}, nil
}

// validRepository reports whether repository is an owner and a name that open with no hyphen and hold no "..".
func validRepository(repository string) bool {
	return repositoryPattern.MatchString(repository) && !strings.Contains(repository, "..") && !strings.HasSuffix(repository, "/.")
}

// validBranch reports whether branch is a valid ref name that opens with no hyphen.
func validBranch(branch string) bool {
	return branchPattern.MatchString(branch) &&
		!strings.Contains(branch, "..") && !strings.Contains(branch, "//") && !strings.Contains(branch, "/.") &&
		!strings.HasSuffix(branch, "/") && !strings.HasSuffix(branch, ".") && !strings.HasSuffix(branch, ".lock")
}

// gitIn runs git with args in dir.
func gitIn(dir string, args ...string) (string, error) {
	out, err := gitexec.Run(args, dir)
	return out, wrapGitFailure(err)
}

// wrapGitFailure adds the way forward for a failed git call in the deploy clone, and keeps nil as nil.
func wrapGitFailure(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("area: %w; way forward: run `lym area deploy` again, and if git keeps failing remove the %s directory "+
		"in the area state directory so the next run clones afresh", err, deployCloneDirName)
}

// exitedWithOne reports whether err is a git call that ended with exit status 1, which the calls below use for "no".
func exitedWithOne(err error) bool {
	var gitErr *gitexec.GitError
	return errors.As(err, &gitErr) && gitErr.ExitCode == 1
}

// fetchDeployBranch clones the target's repository into clone when no clone is there, and fetches the deploy branch.
// The fetch names the URL and the refspec itself, so it never trusts a remote the clone's config names.
func fetchDeployBranch(stateDir, clone string, target deployTarget) error {
	if _, err := os.Stat(filepath.Join(clone, ".git")); errors.Is(err, os.ErrNotExist) {
		if _, err := gitIn(stateDir, "clone", "--quiet", "--no-checkout", "--", target.url, clone); err != nil {
			return err
		}
	}
	_, err := gitIn(clone, "fetch", "--quiet", "--no-tags", "--", target.url, "+refs/heads/"+target.branch+":"+deployFetchedRef)
	return err
}

// holdsCommit reports whether the clone holds the commit with the full id commit.
// Only git's answer that it has no such commit reads as false; a broken clone is an error.
func holdsCommit(clone, commit string) (bool, error) {
	_, err := gitexec.Run([]string{"rev-parse", "--verify", "--quiet", commit + "^{commit}"}, clone)
	if exitedWithOne(err) {
		return false, nil
	}
	return err == nil, wrapGitFailure(err)
}

// commitOnDeployBranch reports whether the commit with the full id commit is on the fetched deploy branch.
func commitOnDeployBranch(clone, commit string) (bool, error) {
	if held, err := holdsCommit(clone, commit); !held || err != nil {
		return false, err
	}
	_, err := gitexec.Run([]string{"merge-base", "--is-ancestor", commit, deployFetchedRef}, clone)
	if exitedWithOne(err) {
		return false, nil
	}
	return err == nil, wrapGitFailure(err)
}

// recordDeployedSince records commit as the last deployed one, which the clone must hold after its fetch.
func recordDeployedSince(stateDir, clone, commit string) error {
	const wayForward = "way forward: run `lym area deploy --since <commit>` with a full commit id the deploy branch holds"
	if !areaengine.IsCommitID(commit) {
		return fmt.Errorf("area: --since %q is no full commit id; %s", commit, wayForward)
	}
	held, err := holdsCommit(clone, commit)
	if err != nil {
		return err
	}
	if !held {
		return fmt.Errorf("area: the fetched clone holds no commit %s; %s", commit, wayForward)
	}
	return areaengine.UpdateDeployRecord(stateDir, func(record *areaengine.DeployRecord) { record.Deployed = commit })
}

// showDeployChanges writes the commits and the diff stat from deployed to pending, read from the clone, to w.
func showDeployChanges(clone, deployed, pending string, w io.Writer) error {
	commits, err := gitIn(clone, "log", "--oneline", "--no-decorate", deployed+".."+pending)
	if err != nil {
		return err
	}
	stat, err := gitIn(clone, "diff", "--stat", deployed, pending)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "Commits %s..%s:\n%s\n%s\n", deployed, pending, commits, stat)
	return err
}

// checkoutDetached checks the commit out in the clone with no branch.
func checkoutDetached(clone, commit string) error {
	_, err := gitIn(clone, "checkout", "--quiet", "--force", "--detach", commit)
	return err
}

// environmentWithoutHubPaths answers the NAME=value entries of environment.
// Every absolute path under hubPath is removed from them.
// A value is read as a path list; an entry that holds no such path is kept as it was.
func environmentWithoutHubPaths(environment []string, hubPath string) []string {
	kept := make([]string, 0, len(environment))
	for _, entry := range environment {
		name, value, _ := strings.Cut(entry, "=")
		elements := filepath.SplitList(value)
		remaining := slices.DeleteFunc(slices.Clone(elements), func(element string) bool {
			return filepath.IsAbs(element) && isWithin(element, hubPath)
		})
		switch {
		case len(remaining) == len(elements):
			kept = append(kept, entry)
		case len(remaining) != 0:
			kept = append(kept, name+"="+strings.Join(remaining, string(os.PathListSeparator)))
		}
	}
	return kept
}

// runDeployCommand runs command through sh in the clone with the host's environment, its output going to w.
// Each element of a variable's value, split as a path list, that lies under the hub root is left out,
// and a variable with no element left is dropped, so no cache or tool path of the area is used.
func runDeployCommand(clone, command, hubPath string, w io.Writer) error {
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = clone
	cmd.Env = environmentWithoutHubPaths(os.Environ(), hubPath)
	cmd.Stdout, cmd.Stderr = w, w
	logger.Info("area: run the deploy command", "dir", clone, "command", command)
	err := cmd.Run()
	logger.Info("area: the deploy command ended", "err", err)
	if err != nil {
		return fmt.Errorf("area: the deploy command failed: %w; way forward: fix the command in the area file or the failure above, then run `lym area deploy` again", err)
	}
	return nil
}
