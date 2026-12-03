// setup.go holds the writes that make a repository and set it up: clone, init, a new remote and config values.
// Clone and Init take the new repository's directory, since no repository exists there yet to wrap.

package gitrepo

import (
	"fmt"
)

// CloneQuery selects how Clone fetches.
// Its zero value makes an ordinary full clone with a checkout.
type CloneQuery struct {
	// Shallow fetches the tip commit of the remote's default branch alone, and checks nothing out.
	// Against a local path git ignores the depth and clones in full.
	Shallow bool
	// NoTrees also leaves out every tree until a read asks for it, for a throwaway clone that reads few files.
	NoTrees bool
}

// Clone clones url into dest, which git creates.
// A relative dest is read against the Repo's directory, which must exist.
func (r *Repo) Clone(url, dest string, q CloneQuery) error {
	args := []string{"clone"}
	if q.Shallow {
		args = append(args, "--depth", "1", "--no-checkout", "--single-branch")
	}
	if q.NoTrees {
		args = append(args, "--filter=tree:0")
	}
	if _, err := r.runChecked(append(args, "--", url, dest)...); err != nil {
		return fmt.Errorf("gitrepo: clone %s into %s: %w", url, dest, err)
	}
	return nil
}

// InitQuery selects the shape of the repository Init makes.
// Its zero value makes a repository with a work tree, git's default initial branch and the configured template.
type InitQuery struct {
	// Bare makes a repository with no work tree.
	Bare bool
	// InitialBranch names the branch HEAD points to; empty leaves git's default.
	InitialBranch string
	// NoTemplate copies no template files, so the repository holds no sample hook and no info/exclude.
	NoTemplate bool
}

// Init makes dir a new git repository, creating the directory when it is absent.
// A relative dir is read against the Repo's directory, which must exist.
// It commits nothing.
func (r *Repo) Init(dir string, q InitQuery) error {
	args := []string{"init"}
	if q.Bare {
		args = append(args, "--bare")
	}
	if q.InitialBranch != "" {
		args = append(args, "--initial-branch="+q.InitialBranch)
	}
	if q.NoTemplate {
		args = append(args, "--template=")
	}
	if _, err := r.runChecked(append(args, "--", dir)...); err != nil {
		return fmt.Errorf("gitrepo: init %s: %w", dir, err)
	}
	return nil
}

// AddRemoteWithoutTags adds the remote name at url with tag auto-following off, so no fetch from it brings a tag unasked.
// A remote of that name already present is git's refusal.
func (r *Repo) AddRemoteWithoutTags(name, url string) error {
	if _, err := r.runChecked("remote", "add", "--no-tags", name, url); err != nil {
		return fmt.Errorf("gitrepo: add remote %s in %s: %w", name, r.path, err)
	}
	return nil
}

// SetConfig sets key to value in the repository's own config file, replacing every value key held.
func (r *Repo) SetConfig(key, value string) error {
	if _, err := r.runChecked("config", "--replace-all", key, value); err != nil {
		return fmt.Errorf("gitrepo: set %s in %s: %w", key, r.path, err)
	}
	return nil
}

// AddConfig adds value to the values of the multi-valued key in the repository's own config file.
func (r *Repo) AddConfig(key, value string) error {
	if _, err := r.runChecked("config", "--add", key, value); err != nil {
		return fmt.Errorf("gitrepo: add to %s in %s: %w", key, r.path, err)
	}
	return nil
}
