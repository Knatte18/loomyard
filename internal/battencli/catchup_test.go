// catchup_test.go pins the once-per-detach notice about a run whose code worktree is detached.

package battencli

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestDetachNotice_IsPostedOncePerDetach drives successive reads of one run over one receiver:
// a pass's catch-up, a pass without one, and the hub's catch-up record, with seams that answer as each step says.
func TestDetachNotice_IsPostedOncePerDetach(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		catchUpPass = iota
		continuePass
		hubRecord
	)
	c := newFakeReceiver(t, nil)
	record := HubCatchUp(context.Background(), c.location, nil).NoticeDetachOnce
	steps := []struct {
		name      string
		reader    int
		detached  bool
		posted    bool
		postErr   error
		wantPosts int
	}{
		{name: "a failed post refuses nothing", reader: catchUpPass, detached: true, postErr: errors.New("creel refused"), wantPosts: 1},
		{name: "a notice nobody received is tried again", reader: catchUpPass, detached: true, wantPosts: 2},
		{name: "the notice goes out", reader: catchUpPass, detached: true, posted: true, wantPosts: 3},
		{name: "a run still detached is not told again", reader: catchUpPass, detached: true, posted: true, wantPosts: 3},
		{name: "a pass without a catch-up shares the record", reader: continuePass, detached: true, posted: true, wantPosts: 3},
		{name: "the hub's catch-up record is the same one", reader: hubRecord, detached: true, posted: true, wantPosts: 3},
		{name: "a run no longer detached posts nothing", reader: continuePass, posted: true, wantPosts: 3},
		{name: "a later detach is told again", reader: continuePass, detached: true, posted: true, wantPosts: 4},
		{name: "a catch-up that lists it no more forgets it", reader: catchUpPass, posted: true, wantPosts: 4},
		{name: "the detach after that is told", reader: hubRecord, detached: true, posted: true, wantPosts: 5},
	}

	posts := 0
	for _, step := range steps {
		post := func() (bool, error) {
			posts++
			return step.posted, step.postErr
		}
		c.catchUp = func() (dobbyengine.CatchUpReport, error) {
			if !step.detached {
				return dobbyengine.CatchUpReport{}, nil
			}
			return dobbyengine.CatchUpReport{Detached: []string{c.slug}}, nil
		}
		c.codeDetached = func() (bool, error) { return step.detached, nil }
		c.detachNotice = func(line string) (bool, error) {
			if !strings.Contains(line, "the code worktree of some-slug has a detached HEAD") {
				t.Errorf("%s: notice = %q; want it to name the detached run", step.name, line)
			}
			return post()
		}

		switch step.reader {
		case catchUpPass:
			if err := c.catchUpRun(); err != nil {
				t.Errorf("%s: catchUpRun() = %v; want nil", step.name, err)
			}
		case continuePass:
			c.noticeContinuePassDetach()
		case hubRecord:
			record(c.slug, step.detached, post)
		}
		if posts != step.wantPosts {
			t.Errorf("%s: notices posted = %d; want %d", step.name, posts, step.wantPosts)
		}
	}
}
