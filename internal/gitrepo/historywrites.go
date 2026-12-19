// historywrites.go holds the two writes a rewrite of a branch's history needs:
// the commits of a chain written by fast-import over trees that already exist,
// and the expiry of unreachable reflog entries.

package gitrepo

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// importScratchRef is the ref a fast-import stream writes its commits to.
// It names no branch of the repository and is deleted when the stream ends.
const importScratchRef = "refs/gitrepo-import/scratch"

// ImportChain writes commits as a chain of new commit objects and returns their SHAs in order.
// The first commit's parent is from, or none when from is empty, which makes it a root;
// each later commit's parent is its predecessor.
// Each commit takes its tree, author, committer, dates and message from the ChainCommit as given,
// and its SHA field is ignored.
// The dates are written in UTC.
// The same inputs give the same SHAs.
// Every tree and a non-empty from must be valid hex object names, else ErrInvalidSHA before git runs.
// It touches no working tree, no index and no ref that remains once it returns.
// An author or committer name or email holding '<', '>' or a newline cannot be written and panics.
func (r *Repo) ImportChain(from string, commits []ChainCommit) (shas []string, err error) {
	if from != "" && !validSHA(from) {
		return nil, ErrInvalidSHA
	}
	for _, commit := range commits {
		if !validSHA(commit.Tree) {
			return nil, ErrInvalidSHA
		}
		for _, identity := range []string{commit.AuthorName, commit.AuthorEmail, commit.CommitterName, commit.CommitterEmail} {
			if strings.ContainsAny(identity, "<>\n") {
				panic(fmt.Sprintf("gitrepo: ImportChain: identity %q holds a character fast-import cannot carry", identity))
			}
		}
	}
	if len(commits) == 0 {
		return nil, nil
	}

	defer func() {
		if _, deleteErr := r.runChecked("update-ref", "-d", importScratchRef); deleteErr != nil {
			err = errors.Join(err, fmt.Errorf("gitrepo: delete %s in %s: %w", importScratchRef, r.path, deleteErr))
		}
	}()

	stdout, err := r.runCheckedStdin(importStream(from, commits), "fast-import", "--quiet", "--force", "--done")
	if err != nil {
		return nil, fmt.Errorf("gitrepo: fast-import %d commits in %s: %w", len(commits), r.path, err)
	}
	shas = strings.Fields(stdout)
	if len(shas) != len(commits) {
		return nil, fmt.Errorf("gitrepo: fast-import %d commits in %s: read back %d commit names", len(commits), r.path, len(shas))
	}
	return shas, nil
}

// importStream renders commits as the fast-import stream that ImportChain feeds git.
func importStream(from string, commits []ChainCommit) string {
	var stream strings.Builder
	for i, commit := range commits {
		mark := i + 1
		fmt.Fprintf(&stream, "commit %s\nmark :%d\n", importScratchRef, mark)
		fmt.Fprintf(&stream, "author %s\n", importIdentity(commit.AuthorName, commit.AuthorEmail, commit.Authored.Unix()))
		fmt.Fprintf(&stream, "committer %s\n", importIdentity(commit.CommitterName, commit.CommitterEmail, commit.Committed.Unix()))
		fmt.Fprintf(&stream, "data %d\n%s\n", len(commit.Message), commit.Message)
		switch {
		case i > 0:
			fmt.Fprintf(&stream, "from :%d\n", mark-1)
		case from != "":
			fmt.Fprintf(&stream, "from %s\n", from)
		}
		fmt.Fprintf(&stream, "M 040000 %s \"\"\nget-mark :%d\n", commit.Tree, mark)
	}
	stream.WriteString("done\n")
	return stream.String()
}

// importIdentity renders a name, an email and a Unix date as the identity of an author or committer line.
func importIdentity(name, email string, unixSeconds int64) string {
	return name + " <" + email + "> " + strconv.FormatInt(unixSeconds, 10) + " +0000"
}

// ExpireUnreachableReflog drops, for each of refs, the reflog entries that the ref's current tip no longer reaches.
// For HEAD it drops those no ref reaches.
// One git run covers every ref, and a ref it cannot expire keeps none of the others from expiring.
// It prunes no object, and it keeps every entry the tip reaches, the one naming the tip itself included.
// A kept entry whose predecessor was dropped no longer names the predecessor's commit as its old value.
func (r *Repo) ExpireUnreachableReflog(refs ...string) error {
	args := append([]string{"reflog", "expire", "--expire=never", "--expire-unreachable=now", "--rewrite"}, refs...)
	if _, err := r.runChecked(args...); err != nil {
		return fmt.Errorf("gitrepo: expire the unreachable reflog entries of %s in %s: %w", strings.Join(refs, " "), r.path, err)
	}
	return nil
}
