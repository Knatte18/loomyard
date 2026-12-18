// remoteurl.go reads a remote's URL from the config read in process, as `git remote get-url` prints it.
// It runs that command only where the read cannot answer as git would.

package gitexec

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/dotgit"
)

// gitDirOption opens the global option that names a repository's git directory.
const gitDirOption = "--git-dir="

// ErrRemoteURLNeedsGit is wrapped by the failure of a read of a remote's URL that only git can answer.
// It covers a name no config entry configures, a remote with no URL, and a config the read does not follow.
var ErrRemoteURLNeedsGit = errors.New("gitexec: only git can answer this remote's URL")

// urlRewrite is one url.<base> section's rewrites: base stands in for every URL that starts with one of prefixes.
type urlRewrite struct {
	base     string
	prefixes []string
}

// ConfiguredRemoteURL returns the URL `git remote get-url` prints for the remote name, the push URL when push is set.
// gitDirArgs are the global options a call names the repository's git directory with, as `--git-dir=<path>`;
// with none, the repository is found from cwd.
// It reads the config in process and starts no git.
// It fails with ErrRemoteURLNeedsGit where that read cannot answer as git would:
// for a name no config entry configures, a remote with no URL, or a config the read does not follow.
// A system config file whose place only git has named so far is such a config.
// git answers the first two from its legacy remote files.
func ConfiguredRemoteURL(gitDirArgs []string, cwd, name string, push bool) (string, error) {
	return readRemoteURL(gitDirArgs, cwd, name, push, false)
}

// readRemoteURL answers ConfiguredRemoteURL's question from the config read in process.
// gitAllowed lets the read ask git to list the config or to name the system config file.
func readRemoteURL(gitDirArgs []string, cwd, name string, push, gitAllowed bool) (string, error) {
	gitDir, named := gitDirOf(gitDirArgs)
	if !named {
		return "", fmt.Errorf("%w: global options %q name more than a git directory", ErrRemoteURLNeedsGit, gitDirArgs)
	}
	kept, err := repoConfigs.configFor(gitDir, cwd, gitAllowed)
	if err != nil {
		return "", fmt.Errorf("%w: read the config in %s: %v", ErrRemoteURLNeedsGit, cwd, err)
	}
	return remoteURLFromConfig(kept.entries, name, push)
}

// RemoteURL returns the URL `git remote get-url` prints for the remote name, the push URL when push is set.
// gitDirArgs are the global options a call names the repository's git directory with, as `--git-dir=<path>`;
// with none, the repository is found from cwd.
// It reads the config in process, and runs `git remote get-url` only where that read cannot answer as git would.
// git answers a name no config entry configures, so it refuses an unconfigured name itself.
func RemoteURL(gitDirArgs []string, cwd, name string, push bool) (string, error) {
	url, err := readRemoteURL(gitDirArgs, cwd, name, push, true)
	if !errors.Is(err, ErrRemoteURLNeedsGit) {
		return url, err
	}
	args := slices.Concat(gitDirArgs, []string{"remote", "get-url"})
	if push {
		args = append(args, "--push")
	}
	out, err := runUnconfined(append(args, name), cwd)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// gitDirOf returns the git directory gitDirArgs name, empty for none.
// named is unset for global options other than one `--git-dir=<path>`, which the in-process read does not follow.
func gitDirOf(gitDirArgs []string) (gitDir string, named bool) {
	switch {
	case len(gitDirArgs) == 0:
		return "", true
	case len(gitDirArgs) == 1 && strings.HasPrefix(gitDirArgs[0], gitDirOption):
		return strings.TrimPrefix(gitDirArgs[0], gitDirOption), true
	}
	return "", false
}

// remoteURLFromConfig returns the URL git answers for the remote name from the config entries.
// It is the push URL when push is set.
// A remote's URLs are rewritten by the longest url.<base>.insteadOf prefix they start with.
// Its push URLs are its pushurl keys, rewritten the same way;
// a remote with none pushes to the URLs a url.<base>.pushInsteadOf prefix rewrites, or else to its URLs.
// The answer is the first URL.
// It fails with ErrRemoteURLNeedsGit for a name no local or worktree entry configures, a remote with no URL,
// and a URL key or rewrite git refuses or reads apart.
func remoteURLFromConfig(entries []dotgit.ConfigEntry, name string, push bool) (string, error) {
	var urls, pushURLs []string
	var rewrites, pushRewrites []urlRewrite
	configured := false
	for _, entry := range entries {
		section, subsection, variable, hasSubsection := dotgit.SplitConfigKey(entry.Key)
		switch {
		case section == "url" && (variable == "insteadof" || variable == "pushinsteadof"):
			if !hasSubsection || !entry.HasValue {
				return "", fmt.Errorf("%w: %s has no base or no value", ErrRemoteURLNeedsGit, entry.Key)
			}
			if variable == "insteadof" {
				rewrites = addURLRewrite(rewrites, subsection, entry.Value)
			} else {
				pushRewrites = addURLRewrite(pushRewrites, subsection, entry.Value)
			}
		case section == "remote" && hasSubsection && subsection == name:
			if entry.Scope == dotgit.ConfigScopeLocal || entry.Scope == dotgit.ConfigScopeWorktree {
				configured = true
			}
			if variable != "url" && variable != "pushurl" {
				continue
			}
			// An empty URL clears the list from git 2.46 on and is a URL before it.
			if !entry.HasValue || entry.Value == "" {
				return "", fmt.Errorf("%w: %s is empty", ErrRemoteURLNeedsGit, entry.Key)
			}
			if variable == "url" {
				urls = append(urls, entry.Value)
			} else {
				pushURLs = append(pushURLs, entry.Value)
			}
		}
	}
	if !configured {
		return "", fmt.Errorf("%w: no config entry configures remote %s", ErrRemoteURLNeedsGit, name)
	}
	if len(urls) == 0 {
		return "", fmt.Errorf("%w: remote %s has no URL", ErrRemoteURLNeedsGit, name)
	}
	explicitPush := len(pushURLs) > 0
	for i, url := range pushURLs {
		pushURLs[i], _ = rewriteURL(url, rewrites)
	}
	for i, url := range urls {
		if pushURL, rewritten := rewriteURL(url, pushRewrites); !explicitPush && rewritten {
			pushURLs = append(pushURLs, pushURL)
		}
		urls[i], _ = rewriteURL(url, rewrites)
	}
	if push && len(pushURLs) > 0 {
		return pushURLs[0], nil
	}
	return urls[0], nil
}

// addURLRewrite adds prefix to the rewrite of base in rewrites, which keep the order each base first appeared in.
func addURLRewrite(rewrites []urlRewrite, base, prefix string) []urlRewrite {
	for i := range rewrites {
		if rewrites[i].base == base {
			rewrites[i].prefixes = append(rewrites[i].prefixes, prefix)
			return rewrites
		}
	}
	return append(rewrites, urlRewrite{base: base, prefixes: []string{prefix}})
}

// rewriteURL returns url with its longest prefix in rewrites replaced by that rewrite's base.
// Of equal prefixes the first wins.
// rewritten is unset, and url returned as it is, when no prefix starts url.
func rewriteURL(url string, rewrites []urlRewrite) (result string, rewritten bool) {
	var base string
	prefixLength := 0
	for _, candidate := range rewrites {
		for _, prefix := range candidate.prefixes {
			if strings.HasPrefix(url, prefix) && (!rewritten || len(prefix) > prefixLength) {
				base, prefixLength, rewritten = candidate.base, len(prefix), true
			}
		}
	}
	if !rewritten {
		return url, false
	}
	return base + url[prefixLength:], true
}
