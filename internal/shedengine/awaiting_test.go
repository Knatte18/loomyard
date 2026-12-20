// awaiting_test.go covers the parent notice an Awaiting verdict carries.

package shedengine

import (
	"context"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStep_AwaitingPersistsAndReturnsParentNotice(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)
	shed.Producers = []ProducerDef{{Name: "A", Producer: noticeProducer("  settle the\r\ncircling call \n")}}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

	res, err := shed.Step(context.Background())
	if err != nil {
		t.Fatalf("Step #1 = _, %v", err)
	}
	const want = "settle the circling call"
	if res.ParentNotice != want {
		t.Errorf("StepResult.ParentNotice = %q; want %q", res.ParentNotice, want)
	}
	got := readStatus(t, statusPath, statusLockPath)
	if got.ParentNotice != want {
		t.Errorf("persisted ParentNotice = %q; want %q", got.ParentNotice, want)
	}
	if !strings.Contains(statusJSON(t, got), `"parent_notice":"settle the circling call"`) {
		t.Errorf("status JSON lacks parent_notice: %s", statusJSON(t, got))
	}

	// The next step re-calls the producer, which finishes: the resume write and the done write clear the notice.
	res, err = shed.Step(context.Background())
	if err != nil {
		t.Fatalf("Step #2 = _, %v", err)
	}
	if res.ParentNotice != "" {
		t.Errorf("Step #2 ParentNotice = %q; want empty (a notice is read only on Awaiting)", res.ParentNotice)
	}
	got = readStatus(t, statusPath, statusLockPath)
	if got.ParentNotice != "" || strings.Contains(statusJSON(t, got), "parent_notice") {
		t.Errorf("status after the next step carries a stale notice: %s", statusJSON(t, got))
	}
}
