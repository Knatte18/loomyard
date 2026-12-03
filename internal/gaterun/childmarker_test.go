// childmarker_test.go pins the form of the environment entry that marks a tied child's processes.

package gaterun_test

import (
	"fmt"
	"os"
	"regexp"
	"testing"

	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNewChildMarkerCarriesThisProcessesPidAndRandomToken(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	token := gaterun.ChildMarkerToken()
	marker := gaterun.NewChildMarker()

	if !regexp.MustCompile(`^[A-Z2-7]+$`).MatchString(token) {
		t.Errorf("the marker token = %q; want one or more base32 letters or digits", token)
	}
	want := fmt.Sprintf(`^LYM_GATE_CHILD_%d_%s_[0-9]+=1$`, os.Getpid(), token)
	if !regexp.MustCompile(want).MatchString(marker) {
		t.Errorf("newChildMarker() = %q; want one matching %s", marker, want)
	}
}
