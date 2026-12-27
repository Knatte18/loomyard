// pull.go implements the fast-forward-only pull, and the fetch that never touches the local branch.
// The fetch prunes remote-tracking refs only and never a local tag.
// Both run git under the repository's remote-refs lock, since both write remote-tracking refs.

package gitrepo

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/gitexec"
)

// ErrFetchTransport marks a Fetch that git ended over a failure in transit, so running it again can plausibly succeed.
// A fetch killed for outliving its deadline or stalling does not carry it.
// That one holds a *gitexec.GitError whose Timeout is set.
var ErrFetchTransport = errors.New("the fetch failed in transit")

// fetchRemote is the remote whose fetch refspecs bound the prune.
// A checkout with no remote of this name is fetched but never pruned.
const fetchRemote = "origin"

// remoteTrackingPrefix opens the destination of a fetch refspec that writes remote-tracking refs.
const remoteTrackingPrefix = "refs/remotes/"

// Pull fast-forwards the current branch from upstream via `git pull --ff-only`.
// Errors name the repo path and git's exit code, and give the command that reproduces git's own diagnosis.
// Raw stderr stays out of the error.
// It brings no tag.
// An object that a ref names and the repository lacks is restored from origin when it fails the pull.
func (r *Repo) Pull() error {
	var code int
	var stderr, failedCommand string
	pull := func() (runErr error) {
		args := append(r.withoutTagRefspecs(), "pull", "--ff-only", "--no-tags")
		failedCommand = quotedRefspecCommand(args)
		//gitexec:raw — a non-zero exit IS a failure, but git's stderr would leak `fatal:`; the reproduction pointer stands in.
		_, stderr, code, runErr = r.run(args...)
		return runErr
	}
	err := r.withRemoteRefs(func() error {
		runErr := pull()
		if runErr == nil && code != 0 && !r.failedInTransit("pull", stderr) && r.restoreMissingObjects() {
			return pull()
		}
		return runErr
	})
	if err != nil {
		return fmt.Errorf("gitrepo: pull --ff-only in %s: %w", r.path, err)
	}
	if code != 0 {
		return fmt.Errorf("gitrepo: pull --ff-only in %s: git exited %d (run `git -C %s %s` for git's own diagnosis)", r.path, code, r.path, failedCommand)
	}
	return nil
}

// Fetch refreshes remote-tracking refs via `git fetch` and leaves the local branch where it is.
// It also drops the tracking ref of every branch the remote no longer holds,
// so a reader of the fetched refs never sees a branch deleted on the remote as present.
// The prune covers only origin's fetch refspecs whose destination is under refs/remotes/,
// so a local tag is never pruned, even one a configured refspec fetches into refs/tags/.
// It brings no tag, neither one that points into fetched history nor one a configured refspec maps.
// An object that a ref names and the repository lacks is restored from origin when it fails the fetch.
// Errors name the repo path and git's exit code, and give the command that reproduces git's own diagnosis.
// Raw stderr stays out of the error.
// An exit whose stderr names a failure in transit also wraps ErrFetchTransport.
func (r *Repo) Fetch() error {
	var code int
	var stderr, failedCommand string
	fetch := func() error {
		var runErr error
		first := append(r.withoutTagRefspecs(), "fetch", "--no-tags")
		oneRun := r.fetchesInOneRun()
		if oneRun {
			first = append(first, "--prune", fetchRemote)
		}
		failedCommand = quotedRefspecCommand(first)
		//gitexec:raw — a non-zero exit IS a failure, but git's stderr would leak `fatal:`; the reproduction pointer stands in.
		_, stderr, code, runErr = r.run(first...)
		if runErr != nil || code != 0 || oneRun {
			return runErr
		}
		refspecs, runErr := r.RemoteFetchRefspecs(fetchRemote)
		if errors.Is(runErr, ErrRemoteNotConfigured) {
			return nil
		}
		if runErr != nil {
			return runErr
		}
		pruned := remoteTrackingRefspecs(refspecs)
		if len(pruned) == 0 {
			return nil
		}
		args := append([]string{"fetch", "--prune", "--no-tags", fetchRemote}, pruned...)
		failedCommand = quotedRefspecCommand(args)
		//gitexec:raw — same justification as the plain fetch above.
		_, stderr, code, runErr = r.run(args...)
		return runErr
	}
	err := r.withRemoteRefs(func() error {
		runErr := fetch()
		if runErr == nil && code != 0 && !r.failedInTransit("fetch", stderr) && r.restoreMissingObjects() {
			return fetch()
		}
		return runErr
	})
	if err != nil {
		return fmt.Errorf("gitrepo: fetch in %s: %w", r.path, err)
	}
	if code != 0 {
		failure := fmt.Errorf("gitrepo: fetch in %s: git exited %d (run `git -C %s %s` for git's own diagnosis)", r.path, code, r.path, failedCommand)
		if r.failedInTransit("fetch", stderr) {
			return fmt.Errorf("%w; %w", failure, ErrFetchTransport)
		}
		return failure
	}
	return nil
}

// failedInTransit reports whether stderr, of a failed run of the remote subcommand, names a failure in transit.
func (r *Repo) failedInTransit(subcommand, stderr string) bool {
	return gitexec.IsTransportFailure(&gitexec.GitError{Args: []string{subcommand}, Stderr: stderr, Dir: r.path})
}

// quotedRefspecCommand joins a git command's arguments for a shell, quoting those that hold a glob or a caret.
func quotedRefspecCommand(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = arg
		if strings.ContainsAny(arg, "*^") {
			quoted[i] = "'" + arg + "'"
		}
	}
	return strings.Join(quoted, " ")
}

// fetchCommand returns the git arguments of a fetch with args that brings no tag args do not name.
func (r *Repo) fetchCommand(args ...string) []string {
	var positional int
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			positional++
		}
	}
	command := append([]string{"fetch", "--no-tags"}, args...)
	// Named refspecs take the place of the configured ones, so only a fetch of a bare remote needs those left out.
	if positional > 1 {
		return command
	}
	return append(r.withoutTagRefspecs(), command...)
}

// withoutTagRefspecs returns the git options that keep origin's configured refspecs from fetching into refs/tags/.
// It returns none when no refspec does so or the config cannot be read.
func (r *Repo) withoutTagRefspecs() []string {
	refspecs, err := r.RemoteFetchRefspecs(fetchRemote)
	if err != nil {
		return nil
	}
	var options []string
	for _, refspec := range refspecs {
		source, destination, _ := strings.Cut(strings.TrimPrefix(refspec, "+"), ":")
		if strings.HasPrefix(destination, localTagsPrefix) {
			options = append(options, "-c", "remote."+fetchRemote+".fetch=^"+source)
		}
	}
	return options
}

// fetchesInOneRun reports whether one `git fetch --prune origin` does what two fetches would:
// a plain fetch, then a prune of origin's remote-tracking refspecs.
// That holds when origin has fetch refspecs and each has a destination under refs/remotes/.
// The checked-out branch's remote must be origin or unset.
// fetch.all, fetch.pruneTags and remote.origin.pruneTags must be off.
// It answers false wherever it cannot read the config.
func (r *Repo) fetchesInOneRun() bool {
	refspecs, err := r.RemoteFetchRefspecs(fetchRemote)
	if err != nil || len(refspecs) == 0 || len(remoteTrackingRefspecs(refspecs)) != len(refspecs) {
		return false
	}
	branch, _, err := r.HeadRef()
	if err != nil {
		return false
	}
	entries, err := gitexec.RepositoryConfig(r.gitDirArgs, r.path)
	if err != nil {
		return false
	}
	branchRemoteKey := "branch." + branch + ".remote"
	remoteIsOrigin := true
	// widens holds the last value of each setting that makes a plain fetch or a prune reach further.
	widens := map[string]bool{}
	for _, entry := range entries {
		switch entry.Key {
		case branchRemoteKey:
			if branch != "" {
				remoteIsOrigin = entry.HasValue && entry.Value == fetchRemote
			}
		case "fetch.all", "fetch.prunetags", "remote." + fetchRemote + ".prunetags":
			enabled, parseErr := dotgit.ParseConfigBool(entry.Value, entry.HasValue)
			if parseErr != nil {
				return false
			}
			widens[entry.Key] = enabled
		}
	}
	return remoteIsOrigin && !widens["fetch.all"] && !widens["fetch.prunetags"] && !widens["remote."+fetchRemote+".prunetags"]
}

// remoteTrackingRefspecs returns the refspecs whose destination lies under refs/remotes/.
// A refspec with no destination, such as a negative one, never qualifies.
func remoteTrackingRefspecs(refspecs []string) []string {
	var kept []string
	for _, refspec := range refspecs {
		_, destination, hasDestination := strings.Cut(refspec, ":")
		if hasDestination && strings.HasPrefix(destination, remoteTrackingPrefix) {
			kept = append(kept, refspec)
		}
	}
	return kept
}
