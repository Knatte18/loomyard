// nugetconfiguration_test.go covers reading the MSBuild properties that a run's dotnet commands set.

package farmcaller_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestRestoreOptionsReadsThePropertiesOfEveryDotnetCommand(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	release := [][]string{{"-p:Configuration=Release"}}
	quotedList := [][]string{{`-p:TargetFrameworks="net8.0;net10.0"`}}
	tests := []struct {
		name string
		// text is the command's shell text, and raw the arguments that follow it as they are.
		text string
		raw  []string
		want [][]string
	}{
		{"ASemicolonInARawArgumentSeparatesProperties", "dotnet test", []string{"-p:Note=1;RunSlowTests=true"},
			[][]string{{"-p:Note=1;RunSlowTests=true"}}},
		{"ABarInARawArgumentEndsNoCommand", "dotnet test", []string{"--filter", "A|B", "-c", "Release"}, release},
		{"AQuotedCommandIsRead", `bash -c "dotnet test App.csproj -c Release"`, nil, release},
		{"ASubstitutionHidesNoOptionAndGivesNone", "dotnet test -p:V=$(cd x; git describe --match=v1) -c Release", nil, release},
		{"APairOfBackslashesEscapesNoQuote", `dotnet test "-p:Dir=C:\\" -c Release`, nil,
			[][]string{{`-p:Dir=C:\\`, "-p:Configuration=Release"}}},
		{"ACommandInASubstitutionIsRead", "echo $(cd x; dotnet test -c Release)", nil, release},
		{"AQuotedListStaysWhole", `dotnet test '-p:TargetFrameworks="net8.0;net10.0"'`, nil, quotedList},
		{"AnEscapedQuoteEndsNoQuotation", `dotnet test "-p:TargetFrameworks=\"net8.0;net10.0\""`, nil, quotedList},
		{"AnEscapedBarEndsNoCommand", `dotnet test --filter A\|B -c Release`, nil, release},
		{"AContinuationTiedToAWordHidesNoOption", `dotnet test App.sln\ -c Release`, nil, release},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			words := append(strings.Fields(tt.text), tt.raw...)
			commands := []farmcaller.RunCommand{{Dir: t.TempDir(), Words: words, RawWords: len(tt.raw)}}

			got := farmcaller.RestoreOptions(netkit.ShippedFarmLanguages(), "dotnet", commands)

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("RestoreOptions(%q, raw %q) = %q; want %q", tt.text, tt.raw, got, tt.want)
			}
		})
	}
}
