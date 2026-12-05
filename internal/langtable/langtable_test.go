// langtable_test.go covers the shipped table's rows and the parser's refusals.

package langtable_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestShipped_RowsKeepTheGateFactsOfEachLanguage pins the gate facts of each shipped row:
// its scope, own and card as diff, test unit, red-first, shared build, farm language, build cache, extras and narrowing.
func TestShipped_RowsKeepTheGateFactsOfEachLanguage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		want langtable.Gate
	}{
		{"go", langtable.Gate{
			Scope: langtable.ScopeGoPackages, RedFirst: langtable.RedFirstGoOverlay, FarmLanguage: "go",
			BuildCache: langtable.BuildCacheGo, Extras: langtable.ExtrasGo,
			Narrowing: &langtable.Narrowing{Extension: ".go", FixtureDir: "testdata"},
		}},
		{"none", langtable.Gate{Scope: langtable.ScopeWhole, OwnAsDiff: true, RedFirst: langtable.RedFirstNone, FarmLanguage: "go"}},
		{"dotnet", langtable.Gate{
			Scope: langtable.ScopeDotnetProjects, OwnAsDiff: true, TestUnit: "test class",
			RedFirst: langtable.RedFirstDotnetCheckout, RedFirstSharedBuild: true, FarmLanguage: "dotnet",
		}},
		{"python", langtable.Gate{
			Scope: langtable.ScopePythonTestFiles, OwnAsDiff: true, CardAsDiff: true, TestUnit: "test file", RedFirst: langtable.RedFirstNone,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			row, ok := langtable.Shipped().Lookup(tt.name)
			if !ok {
				t.Fatalf("Shipped().Lookup(%q) found no row; want one", tt.name)
			}
			if diff := cmp.Diff(tt.want, row.Gate); diff != "" {
				t.Errorf("Shipped().Lookup(%q).Gate mismatch (-want +got):\n%s", tt.name, diff)
			}
		})
	}
}

// TestShipped_FilesFactsFeedTheSitesThatReadEveryRow pins the files facts read across every row.
// The shell guard, the landing's fixer cap and the Go package sites read them.
func TestShipped_FilesFactsFeedTheSitesThatReadEveryRow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var shellGuard, buildNames, buildExtensions []string
	for _, row := range langtable.Shipped().Rows() {
		shellGuard = append(shellGuard, row.Files.ShellGuardExtensions...)
		buildNames = append(buildNames, row.Files.BuildConfig.BaseNames...)
		buildExtensions = append(buildExtensions, row.Files.BuildConfig.Extensions...)
	}
	checks := []struct {
		what      string
		got, want []string
	}{
		{"shell guard extensions", shellGuard, []string{".go", ".mod", ".sum", ".cs", ".csproj", ".sln", ".props", ".targets", ".py"}},
		{"build config base names", buildNames, []string{"go.mod", "go.sum", "go.work"}},
		{"build config extensions", buildExtensions, []string{".csproj", ".sln", ".props", ".targets"}},
		{"source extensions of go-packages", langtable.Shipped().SourceExtensionsOf(langtable.ScopeGoPackages), []string{".go"}},
	}
	for _, check := range checks {
		if diff := cmp.Diff(check.want, check.got); diff != "" {
			t.Errorf("shipped %s mismatch (-want +got):\n%s", check.what, diff)
		}
	}
	if got, want := langtable.Shipped().Names(), []string{"go", "none", "dotnet", "python"}; !cmp.Equal(got, want) {
		t.Errorf("Shipped().Names() = %v; want %v", got, want)
	}
}

// validRow is one row the parser takes, which each refusal case breaks in one place.
const validRow = `  - name: extra
    files:
      source_extensions: [.ex]
      shell_guard_extensions: [.ex]
    gate:
      scope: whole
      red_first: none
      build_cache: none
      extras: none
`

// TestParse_RefusesAMalformedTable pins each refusal of the parser, and that a well-formed extra row parses.
func TestParse_RefusesAMalformedTable(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		file    string
		wantErr string
	}{
		{"AWellFormedRowParses", "languages:\n" + validRow, ""},
		{"AnUnknownTopLevelKey", "flavours: []\nlanguages:\n" + validRow, "field flavours not found"},
		{"ARowKeyNamingATestCommand", "languages:\n" + validRow + "      command: go test ./...\n", "field command not found"},
		{"ARowKeyNamingACounter", "languages:\n" + validRow + "      counter: go-json\n", "field counter not found"},
		{"ARowKeyNamingAResultFormat", "languages:\n" + validRow + "      results: junit\n", "field results not found"},
		{"ADuplicateRowName", "languages:\n" + validRow + strings.ReplaceAll(validRow, ".ex", ".ey"), `row "extra" appears twice`},
		{"AnUndeclaredScopeKind", "languages:\n" + strings.Replace(validRow, "scope: whole", "scope: rust-crates", 1), `its scope kind "rust-crates" is no kind lym declares`},
		{"AnUndeclaredRedFirstKind", "languages:\n" + strings.Replace(validRow, "red_first: none", "red_first: overlay", 1), `its red_first kind "overlay"`},
		{"AnUndeclaredBuildCacheKind", "languages:\n" + strings.Replace(validRow, "build_cache: none", "build_cache: cargo", 1), `its build_cache kind "cargo"`},
		{"AnUndeclaredExtrasKind", "languages:\n" + strings.Replace(validRow, "extras: none", "extras: rust", 1), `its extras kind "rust"`},
		{"AMissingKind", "languages:\n" + strings.Replace(validRow, "      extras: none\n", "", 1), `its extras kind ""`},
		{"ASharedSourceExtension", "languages:\n" + validRow + strings.Replace(validRow, "name: extra", "name: other", 1), `rows "extra" and "other" both name the source extension .ex`},
		{"AnUppercaseExtension", "languages:\n" + strings.Replace(validRow, "[.ex]\n    gate", "[.EX]\n    gate", 1), `extension ".EX"`},
		{"AnExtensionWithNoDot", "languages:\n" + strings.Replace(validRow, "source_extensions: [.ex]", "source_extensions: [ex]", 1), `extension "ex"`},
		{"AnExtensionWithARegexCharacter", "languages:\n" + strings.Replace(validRow, "source_extensions: [.ex]", "source_extensions: [.e+x]", 1), `extension ".e+x"`},
		{"ARowWithNoName", "languages:\n" + strings.Replace(validRow, "name: extra", "name: \"\"", 1), "a row has no name"},
		{"NoRow", "languages: []\n", "no row"},
		{"TwoYAMLDocuments", "languages:\n" + validRow + "---\nlanguages:\n" + validRow, "more than one YAML document"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			table, err := langtable.Parse([]byte(tt.file))
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Parse() error = %v; want nil", err)
				}
				want := langtable.Row{Name: "extra", Files: langtable.Files{SourceExtensions: []string{".ex"}, ShellGuardExtensions: []string{".ex"}}}
				if diff := cmp.Diff(want, table.Rows()[0], cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("Parse() row mismatch (-want +got):\n%s", diff)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Parse() error = %v; want one containing %q", err, tt.wantErr)
			}
		})
	}
}
