// originlandings.go fetches a worktree's branch from origin and lists what landed on it since a given commit.

package fabricengine

import (
	"context"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// OriginLandings is what origin's branch holds past a commit.
type OriginLandings struct {
	// Tip is the full id of the branch's newest commit on origin.
	Tip string
	// Contains reports whether the commit asked about is in Tip's history.
	Contains bool
	// Subjects are the first lines of the landings past that commit, newest first, and nil when Contains is false.
	Subjects []string
}

// FetchOriginLandings fetches the branch checked out at l from origin and returns what landed on it after since.
// since is a commit id, and may be empty or name a commit the repository lacks.
// The checked-out files and the local branch stay as they are.
// Its call to origin goes through the network gate ctx carries, ahead of the process's installed gate, and ends with ctx.
func FetchOriginLandings(ctx context.Context, l *lymcwd.Location, since string) (OriginLandings, error) {
	reader := newSnapshotReader()
	reader.network = ctx
	branch, detached, err := reader.headRef(l.WorktreePath())
	if err != nil {
		return OriginLandings{}, err
	}
	if detached {
		return OriginLandings{}, fmt.Errorf("the worktree %s has no branch checked out", l.WorktreeName)
	}
	repo := reader.repo(l.WorktreePath())
	ref := originRefPrefix + branch
	if _, err := repo.FetchWithArgs("--no-tags", originRemoteName, "+refs/heads/"+branch+":"+ref); err != nil {
		return OriginLandings{}, err
	}
	landings := OriginLandings{}
	if landings.Tip, err = repo.ResolveSHA(ref); err != nil {
		return OriginLandings{}, err
	}
	if !repo.SHAExists(since) {
		return landings, nil
	}
	if landings.Contains, err = repo.IsAncestor(since, landings.Tip); err != nil || !landings.Contains {
		return landings, err
	}
	messages, err := repo.FirstParentMessages(since + ".." + landings.Tip)
	if err != nil {
		return OriginLandings{}, err
	}
	for _, message := range messages {
		subject, _, _ := strings.Cut(message.Message, "\n")
		landings.Subjects = append(landings.Subjects, subject)
	}
	return landings, nil
}
