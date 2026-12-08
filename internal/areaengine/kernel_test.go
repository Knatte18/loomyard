// kernel_test.go covers the kernel check's judgement of the terminal input setting.

package areaengine_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCheckLegacyTIOCSTI(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		value   string
		wantAll []string
	}{
		{"TerminalInputOff", "0", nil},
		{"TerminalInputOn", "1", []string{"dev.tty.legacy_tiocsti", "root"}},
		{"TerminalInputUnread", "", []string{"dev.tty.legacy_tiocsti", "root"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := areaengine.CheckLegacyTIOCSTI(tt.value)
			if (err == nil) != (tt.wantAll == nil) {
				t.Fatalf("CheckLegacyTIOCSTI(%q) = %v; want a refusal %v", tt.value, err, tt.wantAll != nil)
			}
			for _, want := range tt.wantAll {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("CheckLegacyTIOCSTI(%q) = %q; want it to name %q", tt.value, err, want)
				}
			}
		})
	}
}
