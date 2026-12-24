// interruptpolicy_test.go covers InterruptPolicyFor's own contract and the table's closed value vocabulary.
// It does not check the table against loom's assembled rows: internal/loomrecipe's interruptpolicy_meta_test.go does.

package loomshed

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestInterruptPolicyFor(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		row  string
		want string
	}{
		{"weave handback", NameWeave, shedverbs.InterruptPolicyHandback},
		{"gate reinvoke", NamePreflight, shedverbs.InterruptPolicyReinvoke},
		{"beam reinvoke", pawlengine.NameBeamUp, shedverbs.InterruptPolicyReinvoke},
		{"empty name", "", ""},
		{"unknown name", "Not-A-Real-Row", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := InterruptPolicyFor(tt.row); got != tt.want {
				t.Errorf("InterruptPolicyFor(%q) = %q; want %q", tt.row, got, tt.want)
			}
		})
	}
}

//testtiming:keep pins that every policy value is a declared constant, which TestArchivedRunRecordDirs never asserts
func TestInterruptPolicies_ClosedVocabulary(t *testing.T) {
	tiergate.Require(t, 0)
	for row, policy := range InterruptPolicies {
		if policy != shedverbs.InterruptPolicyReinvoke && policy != shedverbs.InterruptPolicyHandback {
			t.Errorf("InterruptPolicies[%q] = %q; want %q or %q", row, policy, shedverbs.InterruptPolicyReinvoke, shedverbs.InterruptPolicyHandback)
		}
	}
}
