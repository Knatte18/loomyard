// lymbinary_integration_test.go covers the lym binary's judge over a freshly built lym.

package areaengine_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestIsLymBinary(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	testBinary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		path string
		want bool
	}{
		{"BuiltLym", lymbin.Build(t), true},
		{"TestBinary", testBinary, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := areaengine.IsLymBinary(tt.path); got != tt.want {
				t.Errorf("IsLymBinary(%s) = %v; want %v", tt.path, got, tt.want)
			}
		})
	}
}
