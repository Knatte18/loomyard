// yield_test.go pins the Yield outcome: a step over a yielding producer leaves the run as it was.

package shedengine

import (
	"bytes"
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStep_YieldPersistsNothing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	shed, statusPath, _, statusLockPath := newTestShed(t)
	yielding := fixedOutcomeProducer(Yield, "")
	var commitCalls []commitStatusCall
	shed.CommitStatus = recordingCommitStatus(&commitCalls)
	shed.Producers = []ProducerDef{
		{Name: "A", Producer: yielding, OnStuck: "A", OnDone: "B"},
		{Name: "B", Producer: fixedOutcomeProducer(Done, "")},
	}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))
	before, err := os.ReadFile(statusPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(statusPath)
	if err != nil {
		t.Fatal(err)
	}

	res := mustStep(t, shed)
	if res.Outcome != Yield || res.State != StateRunning || res.Next != "A" || res.Producer != "A" {
		t.Errorf("Step() = %+v; want a Yield outcome, state running, producer and next A", res)
	}

	after, err := os.ReadFile(statusPath)
	if err != nil {
		t.Fatal(err)
	}
	afterInfo, err := os.Stat(statusPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Errorf("status file changed across a yield: bytes equal %v, mtime before %v after %v", bytes.Equal(before, after), beforeInfo.ModTime(), afterInfo.ModTime())
	}
	if got := readStatus(t, statusPath, statusLockPath); len(got.History) != 0 {
		t.Errorf("History = %+v; want none appended", got.History)
	}
	if len(commitCalls) != 0 {
		t.Errorf("CommitStatus calls = %v; want none", commitCalls)
	}
	if yielding.calls != 1 {
		t.Errorf("producer calls = %d; want 1", yielding.calls)
	}
}
