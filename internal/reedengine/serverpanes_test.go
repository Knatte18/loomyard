// serverpanes_test.go pins how the server-wide pane listing reads answers a real tmux server cannot be driven to give.
// Those are a listing line it cannot parse, a server that holds no session and a failure of the listing itself.

package reedengine

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestParseServerPanes_SkipsALineItCannotParse(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	out := "worktree\tgarbage\n" +
		"worktree\t$0 100 200 @0 1 0 0 %1 0 notapid t\n" +
		"worktree\t$0 100 200 @0 1 0 0 %2 0 4322 t"

	got := parseServerPanes(out)

	if len(got) != 1 || got[0].Pane.PaneID != "%2" || got[0].Pane.PID != 4322 {
		t.Errorf("parseServerPanes() = %+v; want only the pane %%2 with pid 4322", got)
	}
}

func TestListServerPanes_ReadsAnEmptyServerAsNoPane(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		err     error
		wantErr bool
	}{
		{"NoSession", errors.New("exit status 1: no current target"), false},
		{"AnotherFailure", errors.New("exit status 1: server exited unexpectedly"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newTestEngine(t)
			fake := installFakeTmux(t, e)
			fake.answer(serverListVerb, "", tt.err)

			listing, err := e.ListServerPanes()

			if gotErr := err != nil; gotErr != tt.wantErr {
				t.Fatalf("ListServerPanes() = %v; want an error = %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			st := &ReedState{Strands: []Strand{{GUID: "g", PaneID: "%2"}}}
			if diff := cmp.Diff([]StrandLiveness{{GUID: "g"}}, listing.SessionStrands("worktree", st)); diff != "" {
				t.Errorf("SessionStrands() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
