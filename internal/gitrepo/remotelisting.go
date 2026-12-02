// remotelisting.go holds ListRemote, the read of the refs a remote advertises, and the RemoteListing it returns.

package gitrepo

import (
	"fmt"
	"strings"
	"time"
)

// RemoteQuery shapes a read of the refs a remote advertises.
type RemoteQuery struct {
	// Patterns, when non-empty, keeps only the refs whose name matches one of them from the end, as `git ls-remote` matches.
	Patterns []string

	// Symrefs asks the remote for the targets of its symbolic refs, such as the branch its HEAD names.
	Symrefs bool

	// Deadline, when positive, bounds the read and replaces gitexec's own bound on a remote command.
	Deadline time.Duration
}

// RemoteRef is one ref a remote advertises.
type RemoteRef struct {
	// Name is the ref's full name on the remote, without a peel suffix.
	Name string

	// SHA is the object the ref names, or for a peeled entry the object the annotated tag names.
	SHA string

	// Peeled marks the entry a remote advertises for an annotated tag's object, beside the entry of the tag itself.
	Peeled bool
}

// RemoteListing is the refs a remote advertises, in the remote's order.
type RemoteListing struct {
	Refs []RemoteRef

	// Symrefs maps each symbolic ref the remote reported, such as HEAD, to the full name of its target.
	// It is empty unless the query asked for symbolic refs.
	Symrefs map[string]string
}

// Tip returns the object the unpeeled ref named ref names, and false when the remote does not advertise it.
func (l RemoteListing) Tip(ref string) (string, bool) {
	for _, advertised := range l.Refs {
		if advertised.Name == ref && !advertised.Peeled {
			return advertised.SHA, true
		}
	}
	return "", false
}

// ListRemote reads the refs remote advertises through `git ls-remote`, contacting it.
// remote is the name of a configured remote or a URL.
// It takes no lock and writes no ref.
// A remote that cannot be reached returns gitexec's error wrapped, so gitexec.IsTransportFailure still tells it apart.
func (r *Repo) ListRemote(remote string, q RemoteQuery) (RemoteListing, error) {
	if strings.HasPrefix(remote, "-") {
		return RemoteListing{}, ErrInvalidSHA
	}
	args := []string{"ls-remote"}
	if q.Symrefs {
		args = append(args, "--symref")
	}
	args = append(append(args, remote), q.Patterns...)

	var stdout string
	var err error
	if q.Deadline > 0 {
		stdout, err = r.runCheckedWithin(q.Deadline, args...)
	} else {
		stdout, err = r.runChecked(args...)
	}
	if err != nil {
		return RemoteListing{}, fmt.Errorf("gitrepo: git ls-remote %s in %s: %w", remote, r.path, err)
	}

	listing := RemoteListing{Symrefs: map[string]string{}}
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if target, isSymref := strings.CutPrefix(line, "ref: "); isSymref {
			if to, from, found := strings.Cut(target, "\t"); found {
				listing.Symrefs[from] = to
			}
			continue
		}
		sha, name, found := strings.Cut(line, "\t")
		if !found {
			continue
		}
		base, peeled := strings.CutSuffix(name, "^{}")
		listing.Refs = append(listing.Refs, RemoteRef{Name: base, SHA: sha, Peeled: peeled})
	}
	return listing, nil
}
