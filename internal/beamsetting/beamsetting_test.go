// beamsetting_test.go pins the forms an account value is read in.

package beamsetting_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestReadAccount pins the letter and the form of each way an account value is written.
func TestReadAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		value      string
		wantLetter string
		wantForm   beamsetting.AccountForm
	}{
		{"auto", "", beamsetting.AccountFormAuto},
		{"default", "", beamsetting.AccountFormAuto},
		{"A", "A", beamsetting.AccountFormLetter},
		{"Z", "Z", beamsetting.AccountFormLetter},
		{"1", "A", beamsetting.AccountFormLegacyNumber},
		{"2", "B", beamsetting.AccountFormLegacyNumber},
		{"26", "Z", beamsetting.AccountFormLegacyNumber},
		{"27", "", beamsetting.AccountFormUnlettered},
		{"0", "", beamsetting.AccountFormInvalid},
		{"-1", "", beamsetting.AccountFormInvalid},
		{"02", "", beamsetting.AccountFormInvalid},
		{"a", "", beamsetting.AccountFormInvalid},
		{"AB", "", beamsetting.AccountFormInvalid},
		{"", "", beamsetting.AccountFormInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			t.Parallel()
			letter, form := beamsetting.ReadAccount(tt.value)
			if letter != tt.wantLetter || form != tt.wantForm {
				t.Errorf("ReadAccount(%q) = %q, %v; want %q, %v", tt.value, letter, form, tt.wantLetter, tt.wantForm)
			}
		})
	}
}
