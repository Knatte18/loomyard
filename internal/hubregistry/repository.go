// repository.go reads the repository name a hub works on, the identity creel.trusted_hubs lists a hub by.

package hubregistry

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/githubclient"
)

// The longest owner and repository names GitHub allows.
const (
	maxOwnerLength      = 39
	maxRepositoryLength = 100
)

// ErrNoRepository is wrapped by the refusal of a hub with no readable origin remote.
// It is wrapped by the refusal of a hub whose origin names no valid GitHub repository too.
var ErrNoRepository = errors.New("creel: hub names no GitHub repository")

// noRepositoryError carries a refusal's own text and matches ErrNoRepository.
type noRepositoryError string

// Error implements error.
func (e noRepositoryError) Error() string { return string(e) }

// Is reports whether target is ErrNoRepository.
func (e noRepositoryError) Is(target error) bool { return target == ErrNoRepository }

// RepositoryName answers the full name, owner/repo, of the GitHub repository the hub at hubPath works on,
// the one the origin remote of the hub's prime worktree names.
// A name reused on another machine or by a later hub therefore still names the repository, never the shortname.
// Each refusal matches ErrNoRepository.
func RepositoryName(hubPath string) (string, error) {
	url, err := fabricengine.HubOriginURL(hubPath)
	if err != nil {
		return "", noRepositoryError(fmt.Sprintf("the hub %s has no readable origin remote: %v", hubPath, err))
	}
	owner, repo, err := githubclient.ParseOwnerRepo(url)
	if err != nil {
		return "", noRepositoryError(fmt.Sprintf("the origin remote of the hub %s names no GitHub repository: %v", hubPath, err))
	}
	if !validName(owner, maxOwnerLength) || !validName(repo, maxRepositoryLength) {
		return "", noRepositoryError(fmt.Sprintf("the origin remote of the hub %s names no GitHub repository: %q is no owner/repo of letters, digits, hyphens, underscores and dots", hubPath, owner+"/"+repo))
	}
	return owner + "/" + repo, nil
}

// RecordHub upserts entry into the machine record with the repository name of its hub in place of the entry's own.
// A hub that names no GitHub repository is recorded with an empty one.
func (r Records) RecordHub(entry Entry) error {
	repository, err := RepositoryName(entry.HubPath)
	if err != nil {
		repository = ""
	}
	entry.Repository = repository
	return r.Record(entry)
}

// HubName answers the name of the GitHub repository the hub at hubPath works on, without its owner.
// A hub that names no GitHub repository gets the name of its directory, without the suffix every hub directory has.
func HubName(hubPath string) string {
	if repository, err := RepositoryName(hubPath); err == nil {
		_, name, _ := strings.Cut(repository, "/")
		return name
	}
	return strings.TrimSuffix(filepath.Base(hubPath), fabriclayout.HubSuffix)
}

// validName reports whether name is one to maxLength characters of ASCII letters, digits, hyphens, underscores and dots.
// It also requires that name is neither "." nor "..", which GitHub reserves.
func validName(name string, maxLength int) bool {
	if name == "" || name == "." || name == ".." || len(name) > maxLength {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}
