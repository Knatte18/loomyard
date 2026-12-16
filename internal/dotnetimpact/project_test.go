// project_test.go covers the search for a file's project over a directory that is missing or unreadable.

package dotnetimpact

import (
	"runtime"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNearestProject_ClimbsPastAMissingDirectoryAndRefusesAnUnreadableOne(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		rel  string
		// windowsSkips is whether a Windows read of the path reports it missing, so the row cannot show an unreadable directory.
		windowsSkips bool
		want         string
		wantReason   string
	}{
		{name: "AMissingDirectoryIsClimbedPast", rel: "Calc.Tests/gone/Deep.cs", want: "Calc.Tests/Calc.Tests.csproj"},
		{name: "ADirectoryThatIsAFileNamesTheReadError", rel: "Calc.Tests/data.json/Deep.cs", windowsSkips: true, wantReason: "cannot read Calc.Tests/data.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.windowsSkips && runtime.GOOS == "windows" {
				t.Skip("a Windows read of a path below a file reports it missing")
			}
			root := t.TempDir()
			plankit.WriteTree(t, root, map[string]string{"Calc.Tests/Calc.Tests.csproj": "<Project />\n", "Calc.Tests/data.json": "{}\n"})
			got, reason := NearestProject(root, tt.rel)
			if got != tt.want || (tt.wantReason == "") != (reason == "") || !strings.Contains(reason, tt.wantReason) {
				t.Errorf("NearestProject(%q) = %q, %q; want project %q and a reason holding %q", tt.rel, got, reason, tt.want, tt.wantReason)
			}
		})
	}
}
