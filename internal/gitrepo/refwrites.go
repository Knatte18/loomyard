// refwrites.go holds the writes that add a tag or set a branch's upstream, none of which moves or deletes a ref.

package gitrepo

import "fmt"

// CreateTag creates the lightweight tag name on sha.
// It fails with nothing changed when a tag of that name already exists.
func (r *Repo) CreateTag(name, sha string) error {
	if _, err := r.runChecked("tag", name, sha); err != nil {
		return fmt.Errorf("gitrepo: create tag %s at %s in %s: %w", name, sha, r.path, err)
	}
	return nil
}

// SetBranchUpstream sets the upstream of the local branch to mergeRef on remote.
// It writes branch.<branch>.remote and branch.<branch>.merge, so the remote-tracking ref need not exist yet.
// mergeRef is the branch's full ref name on remote.
// A branch with no section in the repository's own config file gets one written in process, under git's lock on the file.
// That holds where git would write the names as they are.
func (r *Repo) SetBranchUpstream(branch, remote, mergeRef string) error {
	if r.setUpstreamInProcess(branch, remote, mergeRef) {
		return nil
	}
	for _, setting := range [][2]string{{"branch." + branch + ".remote", remote}, {"branch." + branch + ".merge", mergeRef}} {
		if _, err := r.runChecked("config", setting[0], setting[1]); err != nil {
			return fmt.Errorf("gitrepo: set %s in %s: %w", setting[0], r.path, err)
		}
	}
	return nil
}
