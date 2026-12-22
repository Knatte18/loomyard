// resetremote_test.go tests what a code reset does to the remote task branch of a pair.

package fabriccore_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDecideRemoteReset(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failure := errors.New("remote unreachable")
	tests := []struct {
		name     string
		skipPush bool
		facts    fabriccore.RemoteResetFacts
		readErr  error
		want     fabriccore.RemoteResetAction
		wantRead bool
	}{
		{"SkipPushLeavesTheRemoteAlone", true, fabriccore.RemoteResetFacts{OriginTip: "tip", PastTip: []string{"a"}}, nil, fabriccore.RemoteResetSkip, false},
		{"NoRemoteTipLeavesTheRemoteAlone", false, fabriccore.RemoteResetFacts{}, nil, fabriccore.RemoteResetSkip, true},
		{"RemoteOnlyCommitRefuses", false, fabriccore.RemoteResetFacts{OriginTip: "tip", OriginOnly: []string{"x"}}, nil, fabriccore.RemoteResetRefuse, true},
		{"TargetBehindTheTipLeavesTheRemoteAlone", false, fabriccore.RemoteResetFacts{OriginTip: "tip"}, nil, fabriccore.RemoteResetSkip, true},
		{"TargetPastTheTipUpdates", false, fabriccore.RemoteResetFacts{OriginTip: "tip", PastTip: []string{"a"}}, nil, fabriccore.RemoteResetUpdate, true},
		{"ReadErrorIsReturned", false, fabriccore.RemoteResetFacts{}, failure, fabriccore.RemoteResetSkip, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			read := false
			got, err := fabriccore.DecideRemoteReset(tt.skipPush, func() (fabriccore.RemoteResetFacts, error) {
				read = true
				return tt.facts, tt.readErr
			})
			if !errors.Is(err, tt.readErr) {
				t.Fatalf("DecideRemoteReset() error = %v; want %v", err, tt.readErr)
			}
			if got != tt.want {
				t.Errorf("DecideRemoteReset() = %v; want %v", got, tt.want)
			}
			if read != tt.wantRead {
				t.Errorf("DecideRemoteReset() read the remote = %v; want %v", read, tt.wantRead)
			}
		})
	}
}

func TestRemoteDivergenceWayForward(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	got := fabriccore.RemoteDivergenceWayForward("origin", "task")
	for _, part := range []string{"git merge --strategy ours origin/task", "someone else's work"} {
		if !strings.Contains(got, part) {
			t.Errorf("RemoteDivergenceWayForward() = %q; want it to contain %q", got, part)
		}
	}
}
