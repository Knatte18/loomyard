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

	tests := []struct {
		name     string
		skipPush bool
		facts    fabriccore.RemoteResetFacts
		want     fabriccore.RemoteResetAction
		wantRead bool
	}{
		{"SkipPushLeavesTheRemoteAlone", true, fabriccore.RemoteResetFacts{OriginTip: "tip", PastTip: []string{"a"}}, fabriccore.RemoteResetSkip, false},
		{"NoRemoteTipLeavesTheRemoteAlone", false, fabriccore.RemoteResetFacts{}, fabriccore.RemoteResetSkip, true},
		{"RemoteOnlyCommitRefuses", false, fabriccore.RemoteResetFacts{OriginTip: "tip", OriginOnly: []string{"x"}}, fabriccore.RemoteResetRefuse, true},
		{"TargetBehindTheTipLeavesTheRemoteAlone", false, fabriccore.RemoteResetFacts{OriginTip: "tip"}, fabriccore.RemoteResetSkip, true},
		{"TargetPastTheTipUpdates", false, fabriccore.RemoteResetFacts{OriginTip: "tip", PastTip: []string{"a"}}, fabriccore.RemoteResetUpdate, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			read := false
			got, err := fabriccore.DecideRemoteReset(tt.skipPush, func() (fabriccore.RemoteResetFacts, error) {
				read = true
				return tt.facts, nil
			})
			if err != nil {
				t.Fatalf("DecideRemoteReset() error = %v; want nil", err)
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

func TestDecideRemoteReset_ReadErrorIsReturned(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failure := errors.New("remote unreachable")
	got, err := fabriccore.DecideRemoteReset(false, func() (fabriccore.RemoteResetFacts, error) {
		return fabriccore.RemoteResetFacts{}, failure
	})
	if !errors.Is(err, failure) {
		t.Errorf("DecideRemoteReset() error = %v; want %v", err, failure)
	}
	if got != fabriccore.RemoteResetSkip {
		t.Errorf("DecideRemoteReset() = %v; want RemoteResetSkip", got)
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
