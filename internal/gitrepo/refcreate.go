// refcreate.go holds the write that creates an annotated tag.
// It deletes no ref and touches no remote.

package gitrepo

import "fmt"

// CreateAnnotatedTag puts the annotated tag name, carrying message, on target.
// git refuses a tag name that already exists.
func (r *Repo) CreateAnnotatedTag(name, target, message string) error {
	if !validRev(name) || !validRev(target) {
		return ErrInvalidSHA
	}
	if _, err := r.runChecked("tag", "-a", "-m", message, name, target); err != nil {
		return fmt.Errorf("gitrepo: create annotated tag %s at %s in %s: %w", name, target, r.path, err)
	}
	return nil
}
