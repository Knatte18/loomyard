// livestrands_test.go pins the lookup of a run's live strands by role over a scripted reed status.

package shuttleengine

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLiveStrandsOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	status := reedengine.StatusResult{Strands: []reedengine.StrandStatus{
		{Name: "ly:task:arbiter", Live: true},
		{Name: "ly:task:arbiter-2", Live: true},
		{Name: "ly:task:arbiter-3", Live: false},
		{Name: "ly:other:arbiter", Live: true},
		{Name: "ly:arbiter", Live: true},
		{Name: "ly:task:driver", Live: true},
		{Name: "ly:task:arbiterx", Live: true},
		{Name: "not an agent name", Live: true},
	}}

	tests := []struct {
		name    string
		slug    string
		status  reedengine.StatusResult
		err     error
		want    []string
		wantErr bool
	}{
		{name: "LiveStrandsOfTheRunAndRolePlainOrNumbered", slug: "task", status: status, want: []string{"ly:task:arbiter", "ly:task:arbiter-2"}},
		{name: "AnEmptySlugSelectsThePrimesOwnStrands", slug: "", status: status, want: []string{"ly:arbiter"}},
		{name: "AnAbsentSessionHasNone", slug: "task", err: fmt.Errorf("reed status: %w", reedengine.ErrNoSession)},
		{name: "AnotherStatusErrorIsReturned", slug: "task", err: errors.New("tmux server unreachable"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reed := &fakeReed{StatusQueue: []reedengine.StatusResult{tt.status}, StatusErr: tt.err}
			got, err := LiveStrandsOf(reed, tt.slug, "arbiter")
			if (err != nil) != tt.wantErr {
				t.Fatalf("LiveStrandsOf() error = %v; want error %v", err, tt.wantErr)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("LiveStrandsOf() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
