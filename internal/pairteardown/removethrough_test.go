// removethrough_test.go pins what a teardown request hands the pair's removal.

package pairteardown

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// recordingRemover is a pairRemover that records the arguments of its origin removal.
// It also records whether that removal was asked to discard the task branch.
type recordingRemover struct {
	slug          string
	force, remote bool
	rerun         string
	discard       bool
}

func (r *recordingRemover) Remove(_ *lymcwd.Location, slug string, force, remote bool, rerun string) (fabriclayout.RemoveResult, error) {
	r.slug, r.force, r.remote, r.rerun = slug, force, remote, rerun
	return fabriclayout.RemoveResult{}, nil
}

func (r *recordingRemover) RemoveDiscardingTaskBranch(_ *lymcwd.Location, slug string, force bool, rerun string) (fabriclayout.RemoveResult, error) {
	r.slug, r.force, r.remote, r.rerun, r.discard = slug, force, true, rerun, true
	return fabriclayout.RemoveResult{}, nil
}

func (r *recordingRemover) RemoveLocal(*lymcwd.Location, string, bool) (fabriclayout.RemoveResult, error) {
	return fabriclayout.RemoveResult{}, nil
}

func TestRemoveThrough_HandsTheRequestToTheOriginRemoval(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		req  Request
		want recordingRemover
	}{
		{
			name: "PlainRemoval",
			req:  Request{Slug: "slug", Force: true, Remote: true, Rerun: "lym fabric remove slug --remote"},
			want: recordingRemover{slug: "slug", force: true, remote: true, rerun: "lym fabric remove slug --remote"},
		},
		{
			name: "RemovalThatDiscardsTheTaskBranch",
			req:  Request{Slug: "slug", Force: true, Remote: true, DiscardTaskBranch: true, Rerun: "lym batten cancel slug --remove"},
			want: recordingRemover{slug: "slug", force: true, remote: true, rerun: "lym batten cancel slug --remove", discard: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := &recordingRemover{}
			if _, err := removeThrough(got, nil, tt.req); err != nil {
				t.Fatalf("removeThrough() error = %v; want nil", err)
			}
			if *got != tt.want {
				t.Errorf("removeThrough() asked for %+v; want %+v", *got, tt.want)
			}
		})
	}
}
