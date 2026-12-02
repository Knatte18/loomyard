// landingindexrow_test.go covers the drift verdict word an index row holds.

package loomcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDriftVerdictWord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		records driftengine.Records
		want    string
	}{
		{"NoScopeRecorded", driftengine.Records{}, ""},
		{"OffScope", driftengine.Records{ScopeFound: true, Scope: driftengine.ScopeRecord{Scope: driftengine.ScopeOff}}, "off"},
		{"DeferredCheck", driftengine.Records{ScopeFound: true, Scope: driftengine.ScopeRecord{Scope: driftengine.ScopeFull, Deferred: true}}, "deferred"},
		{"NoCheckRun", driftengine.Records{ScopeFound: true, Scope: driftengine.ScopeRecord{Scope: driftengine.ScopeFull}}, "not run"},
		{"PassedCheck", driftengine.Records{ScopeFound: true, Scope: driftengine.ScopeRecord{Scope: driftengine.ScopeFull,
			LastCheck: driftengine.CheckResult{Head: "abc", Passed: true}}}, "passed"},
		{"FailedCheck", driftengine.Records{ScopeFound: true, Scope: driftengine.ScopeRecord{Scope: driftengine.ScopeFull,
			LastCheck: driftengine.CheckResult{Head: "abc"}}}, "failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := driftVerdictWord(tt.records); got != tt.want {
				t.Errorf("driftVerdictWord() = %q; want %q", got, tt.want)
			}
		})
	}
}
