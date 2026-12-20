// entries_batten_test.go covers the Config keys of innerRunEntry: the durations it takes and the values it refuses.

package shedrecipe

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestInnerRunEntry_ConfigKeys builds with every duration key set.
// It refuses a negative value of each and the retired poll_attempts key, naming the key.
func TestInnerRunEntry_ConfigKeys(t *testing.T) {
	tiergate.Require(t, 0)

	explicit := Config{"poll_interval_s": 30, "notice_quiet_min": 10, "driver_exit_grace_s": 60, "notice_probe_s": 5}
	if producer, err := innerRunEntry(RowIdentity{Name: "InnerRun"}, explicit, newTestEnv(t)); err != nil || producer == nil {
		t.Fatalf("innerRunEntry(%v) = %v, %v; want a producer", explicit, producer, err)
	}

	for key, value := range map[string]int{"poll_interval_s": -1, "notice_quiet_min": -1, "driver_exit_grace_s": -1, "notice_probe_s": -1, "poll_attempts": 3} {
		t.Run(key, func(t *testing.T) {
			_, err := innerRunEntry(RowIdentity{Name: "InnerRun"}, Config{key: value}, newTestEnv(t))
			assertErrContains(t, err, key)
		})
	}
}
