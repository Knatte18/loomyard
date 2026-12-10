// buildercalls_test.go pins how the fixture builder count reads a file's call sites.

package scankit

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCallSites(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	importPaths := []string{"example.com/repos", "example.com/fixtures"}
	exempt := []string{"HermeticGitEnv"}
	tests := []struct {
		name string
		src  string
		want int
	}{
		{"NoBuilderImport", `package p
import "example.com/other"
func f() { other.Build(); other.Build() }`, 0},
		{"CountsEachBuilderPackage", `package p
import (
	"example.com/fixtures"
	"example.com/repos"
)
func f() { repos.Copy(fixtures.Read()); fixtures.Run() }`, 3},
		{"SkipsTheEnvironmentSetup", `package p
import "example.com/fixtures"
func f() { fixtures.HermeticGitEnv(); fixtures.Run() }`, 1},
		{"FollowsAnImportAlias", `package p
import forge "example.com/repos"
func f() { forge.Copy(); repos.Copy() }`, 1},
		{"SkipsAReferenceThatIsNoCall", `package p
import "example.com/fixtures"
var run = fixtures.Run`, 0},
		{"CountsALoopOnce", `package p
import "example.com/repos"
func f() { for range 3 { repos.Copy() } }`, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := callSites(tt.name+".go", []byte(tt.src), importPaths, exempt)
			if err != nil {
				t.Fatalf("callSites() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("callSites() = %d; want %d", got, tt.want)
			}
		})
	}
}
