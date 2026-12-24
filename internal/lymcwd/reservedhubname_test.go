// reservedhubname_test.go pins that the names "_pattern" and "_raddle" are not reserved.
// The full coverage of IsReservedHubName is in fabriclayout/hubpaths_test.go.

package lymcwd_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestIsReservedHubName_RetiredNamesAreNotReserved(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, name := range []string{"_pattern", "_raddle"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// _pattern is part of _lym, and raddle has no hub-level presence: its design is the anchor-level `_lym/raddle/`.
			// nil is passed for junctionNames rather than a fixture naming the slug:
			// a slug injected through junctionNames is reserved, so the assertion would prove nothing.
			if got := fabriclayout.IsReservedHubName(name, nil); got {
				t.Errorf("IsReservedHubName(%q, nil) = %v; want false", name, got)
			}
		})
	}
}
