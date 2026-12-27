// refcreate.go holds the write that creates an annotated tag.
// It deletes no ref and touches no remote.

package gitrepo

import "fmt"

// CreateAnnotatedTag puts the annotated tag name, carrying message, on target.
// It waits while a fetch, a pull or a pruning gc holds the repository's remote-refs lock.
func (r *Repo) CreateAnnotatedTag(name, target, message string) error {
	if !validRev(name) || !validRev(target) {
		return ErrInvalidSHA
	}
	err := r.withTagWriteLocked(func() error {
		_, err := r.runChecked("tag", "-a", "-m", message, name, target)
		return err
	})
	if err != nil {
		return fmt.Errorf("gitrepo: create annotated tag %s at %s in %s: %w", name, target, r.path, err)
	}
	return nil
}
