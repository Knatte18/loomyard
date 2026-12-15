// hostrecords.go has the host commit a tented session's own records, through the strand broker's records commit.

package creelcli

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/strandbroker"
)

// CommitRecordsOnHost has the host make commit in the records worktree of the pair at own.
// It sends the commit as the strand broker's records commit.
// It answers the commit the host landed, empty when it landed none.
// A refusal, an unreachable broker and a commit the host could not make are errors that carry the host's text.
func CommitRecordsOnHost(own *lymcwd.Location, commit fabricengine.TentRecordsCommit) (string, error) {
	client, err := GitBroker(own)
	if err != nil {
		return "", err
	}
	answer, err := client.Git(strandbroker.GitRequest{
		Op:         string(fabricengine.HostGitRecordsCommit),
		Pathspecs:  commit.Pathspecs,
		Message:    commit.Message,
		AllowEmpty: commit.AllowEmpty,
	})
	if err != nil {
		return "", err
	}
	if answer.ExitCode != 0 {
		return "", fmt.Errorf("creel: the host made no records commit: %s", strings.TrimSpace(answer.Stderr))
	}
	return answer.Commit, nil
}
