// remote.go implements RemoteURL, RemoteFetchRefspecs and LocalConfig.
// They are go-git-backed reads of a named remote and of the repository's own remote and branch keys.

package gitrepo

import (
	"errors"
	"fmt"
	"strings"

	"github.com/go-git/go-git/v5"
)

// LocalConfig returns the value of key in the repository's own config file, and false when the file does not set it.
// It reads only a `remote.<name>.<key>` or `branch.<name>.<key>` key, which the repository's own file holds.
// The read is in process with no git process, and global and system config are not read.
// The section and the key's last part match without regard to case, and the name in between matches exactly, as git does.
// Any other key is an error.
// A repository whose ref storage go-git cannot open is read through git instead.
// That read also covers global and system config.
func (r *Repo) LocalConfig(key string) (string, bool, error) {
	section, rest, _ := strings.Cut(key, ".")
	dot := strings.LastIndex(rest, ".")
	if dot <= 0 || dot == len(rest)-1 || (!strings.EqualFold(section, "remote") && !strings.EqualFold(section, "branch")) {
		return "", false, fmt.Errorf("gitrepo: read %s in %s: only a remote.<name>.<key> or branch.<name>.<key> key is read in process", key, r.path)
	}
	subsection, name := rest[:dot], rest[dot+1:]

	type configValue struct {
		value string
		set   bool
	}
	read, err := readGoGit(r, func(repo *git.Repository) (configValue, error) {
		cfg, err := repo.Config()
		if err != nil {
			return configValue{}, fmt.Errorf("gitrepo: read config in %s: %w", r.path, err)
		}
		if !cfg.Raw.HasSection(section) || !cfg.Raw.Section(section).HasSubsection(subsection) {
			return configValue{}, nil
		}
		options := cfg.Raw.Section(section).Subsection(subsection).Options
		if !options.Has(name) {
			return configValue{}, nil
		}
		return configValue{value: options.Get(name), set: true}, nil
	})
	if errors.Is(err, git.ErrUnknownExtension) {
		return r.Config(key)
	}
	return read.value, read.set, err
}

// errRemoteHasNoURLs is wrapped into RemoteURL's error when the named remote exists but its
// configured URL list is empty.
var errRemoteHasNoURLs = errors.New("remote has no configured URL")

// ErrRemoteNotConfigured is wrapped into RemoteURL's error when the repository has no usable remote of that name.
// The remote is absent, or it carries no URL.
// Any other RemoteURL error is a failure to read the repository's configuration.
var ErrRemoteNotConfigured = errors.New("remote is not configured")

// RemoteFetchRefspecs returns the remote.<name>.fetch refspecs of the remote named name, read via go-git's local config.
// It spawns no git process.
// A remote that is not configured returns an error wrapping ErrRemoteNotConfigured;
// any other config read failure is returned as it is.
func (r *Repo) RemoteFetchRefspecs(name string) ([]string, error) {
	return readGoGit(r, func(repo *git.Repository) ([]string, error) {
		remote, err := repo.Remote(name)
		if errors.Is(err, git.ErrRemoteNotFound) {
			return nil, fmt.Errorf("gitrepo: read remote %q fetch refspecs in %s: %w: %w", name, r.path, ErrRemoteNotConfigured, err)
		}
		if err != nil {
			return nil, fmt.Errorf("gitrepo: read remote %q fetch refspecs in %s: %w", name, r.path, err)
		}

		var refspecs []string
		for _, spec := range remote.Config().Fetch {
			refspecs = append(refspecs, spec.String())
		}
		return refspecs, nil
	})
}

// RemoteURL returns the configured URL of the remote named name, read via go-git's local config.
// It resolves state already on disk and spawns no git process,
// so it is not among the methods that `PATTERN-gitrepo-client-boundary` pins to run or runChecked.
// A remote that exists but carries no configured URL is an error, never an index panic.
func (r *Repo) RemoteURL(name string) (string, error) {
	return readGoGit(r, func(repo *git.Repository) (string, error) {
		remote, err := repo.Remote(name)
		if errors.Is(err, git.ErrRemoteNotFound) {
			return "", fmt.Errorf("gitrepo: read remote %q URL in %s: %w: %w", name, r.path, ErrRemoteNotConfigured, err)
		}
		if err != nil {
			return "", fmt.Errorf("gitrepo: read remote %q URL in %s: %w", name, r.path, err)
		}

		urls := remote.Config().URLs
		if len(urls) == 0 {
			return "", fmt.Errorf("gitrepo: read remote %q URL in %s: %w: %w", name, r.path, ErrRemoteNotConfigured, errRemoteHasNoURLs)
		}
		return urls[0], nil
	})
}
