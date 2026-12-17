// hostrecords.go has the host write a tented verb's records store git through the strand broker's git requests:
// the commits and pulls of its own pair's records worktree, and the commits and pulls of its hub's Bolt checkout.

package creelcli

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/strandbroker"
)

// TentHost answers the routes a tented lym process takes to the host for its writes of the records store's git.
// Each sends one of the strand broker's git requests.
func TentHost() fabricengine.TentHost {
	return fabricengine.TentHost{
		CommitRecords: CommitRecordsOnHost,
		PullRecords:   PullRecordsOnHost,
		CommitBoard:   CommitBoardOnHost,
		PullBoard:     PullBoardOnHost,
	}
}

// CommitRecordsOnHost has the host make commit in the records worktree of the pair at own.
// It sends the commit as the strand broker's records commit.
// It answers the commit the host landed, empty when it landed none.
// A refusal, an unreachable broker and a commit the host could not make are errors that carry the host's text.
func CommitRecordsOnHost(own *lymcwd.Location, commit fabricengine.TentRecordsCommit) (string, error) {
	answer, err := askHostGit(own, "records commit", strandbroker.GitRequest{
		Op:         string(fabricengine.HostGitRecordsCommit),
		Pathspecs:  commit.Pathspecs,
		Message:    commit.Message,
		AllowEmpty: commit.AllowEmpty,
	})
	return answer.Commit, err
}

// PullRecordsOnHost has the host fast-forward the records worktree of the pair at own from its upstream.
// It sends the pull as the strand broker's records pull.
// A refusal, an unreachable broker and a pull the host could not make are errors that carry the host's text.
func PullRecordsOnHost(own *lymcwd.Location) error {
	_, err := askHostGit(own, "records pull", strandbroker.GitRequest{Op: string(fabricengine.HostGitRecordsPull)})
	return err
}

// CommitBoardOnHost has the host commit the worktree content of paths alone, under message, in own's hub's board.
// It sends the commit as the strand broker's board commit.
// It answers the commit the host landed, empty when the paths change nothing.
// A refusal, an unreachable broker and a commit the host could not make are errors that carry the host's text.
func CommitBoardOnHost(own *lymcwd.Location, message string, paths []string) (string, error) {
	answer, err := askHostGit(own, "board commit", strandbroker.GitRequest{
		Op:        string(fabricengine.HostGitBoardCommit),
		Pathspecs: paths,
		Message:   message,
	})
	return answer.Commit, err
}

// PullBoardOnHost has the host bring the Bolt checkout of own's hub up to date with its upstream.
// It sends the pull as the strand broker's board pull.
// It answers the skip that left the board where it was and its detail, both empty for a board brought up to date.
// A refusal, an unreachable broker and a pull the host could not make are errors that carry the host's text.
func PullBoardOnHost(own *lymcwd.Location) (fabriclayout.BoltSkip, string, error) {
	answer, err := askHostGit(own, "board pull", strandbroker.GitRequest{Op: string(fabricengine.HostGitBoardPull)})
	return fabriclayout.BoltSkip(answer.Skip), answer.SkipDetail, err
}

// askHostGit sends req to the strand broker for the pair at own and answers what the host ran.
// An operation the host ran and failed is an error naming what, with the host's text.
func askHostGit(own *lymcwd.Location, what string, req strandbroker.GitRequest) (strandbroker.GitAnswer, error) {
	client, err := BrokerClient(own)
	if err != nil {
		return strandbroker.GitAnswer{}, err
	}
	answer, err := client.Git(req)
	if err != nil {
		return strandbroker.GitAnswer{}, err
	}
	if answer.ExitCode != 0 {
		return strandbroker.GitAnswer{}, fmt.Errorf("creel: the host ran no %s: %s", what, strings.TrimSpace(answer.Stderr))
	}
	return answer, nil
}
