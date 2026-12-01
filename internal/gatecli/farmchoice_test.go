// farmchoice_test.go covers the modules a farm request carries.

package gatecli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFarmModules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		moduleLines int
		wantModules int
		// wantCause is what the cause holds; empty means the run may go to the farm.
		wantCause string
	}{
		{"AGoSumThatFitsOneFrameIsSent", 3, 3, ""},
		{"AGoSumPastTheFrameCapKeepsTheRunLocal", 4000, 0, "over the farm's cap of " + strconv.Itoa(farmwire.MaxFrameBytes) + " bytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			var goSum strings.Builder
			for i := range tt.moduleLines {
				fmt.Fprintf(&goSum, "example.com/module%d v1.0.0 h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\n", i)
			}
			if err := os.WriteFile(filepath.Join(root, "go.sum"), []byte(goSum.String()), 0o644); err != nil {
				t.Fatal(err)
			}
			e := &execution{request: testRequest{root: root}}

			modules, cause := e.farmModules(tierRun{number: 1})

			if len(modules) != tt.wantModules || (tt.wantCause == "") != (cause == "") || !strings.Contains(cause, tt.wantCause) {
				t.Errorf("farmModules() = %d modules, cause %q; want %d modules and a cause holding %q",
					len(modules), cause, tt.wantModules, tt.wantCause)
			}
		})
	}
}
