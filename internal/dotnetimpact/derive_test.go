// derive_test.go covers DeriveCards over fixture trees on disk.

package dotnetimpact

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDeriveCards(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		extra map[string]string
		// lock names a file, relative to the worktree, that the row makes unreadable.
		lock  string
		seeds []planparser.Seed
		// want is the expected Scope; "{worktree}" in its Fallback stands for the worktree path.
		want Scope
	}{
		{
			name:  "MemberGlyphSeed_SelectsOwnersTestClass",
			seeds: []planparser.Seed{{Ref: "Circle.Area", Names: []string{"Circle", "Area"}}},
			want:  circleScope(),
		},
		{
			name:  "FileSeed_SelectsTestClass",
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want:  circleScope(),
		},
		{
			name: "TestAttributesOfOtherLibrariesAndTheProject_SelectTheirClasses",
			extra: map[string]string{
				"cs/Lib.Tests/HostTests.cs": "namespace Lib.Tests;\n" +
					"class SkippableTests { [SkippableFact] void M() { new Circle(); } }\n" +
					"class StaTests { [StaFact] void M() { new Circle(); } }\n" +
					"class RetryTests { [RetryTheory(3)] void M(int x) { new Circle(); } }\n" +
					"class UiTests { [UITestMethod] void M() { new Circle(); } }\n" +
					"class DockerTests { [Docker] void M() { new Circle(); } }\n" +
					"class SmokeTests { [SmokeAttribute] void M() { new Circle(); } }\n" +
					"class Helper { [Obsolete] void M() { new Circle(); } }\n",
				"cs/Lib.Tests/DockerAttribute.cs": "namespace Lib.Tests; class DockerAttribute : FactAttribute { }",
				"cs/Lib.Tests/SmokeAttribute.cs":  "namespace Lib.Tests; class SmokeAttribute : DockerAttribute { }",
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want: Scope{Projects: []Project{{
				Path: "Lib.Tests/Lib.Tests.csproj",
				Terms: []string{
					"FullyQualifiedName~Lib.Tests.CircleTests",
					"FullyQualifiedName~Lib.Tests.DockerTests",
					"FullyQualifiedName~Lib.Tests.RetryTests",
					"FullyQualifiedName~Lib.Tests.SkippableTests",
					"FullyQualifiedName~Lib.Tests.SmokeTests",
					"FullyQualifiedName~Lib.Tests.StaTests",
					"FullyQualifiedName~Lib.Tests.UiTests",
				},
			}}},
		},
		{
			name: "RazorComponent_PassesTheTypesItNamesOn",
			extra: map[string]string{
				"cs/Lib/Counter.razor":        "@inject Circle Shape\n<p title=\"it's @Shape\">Don't @(new Circle())</p>\n",
				"cs/Lib.Tests/CircleTests.cs": "namespace Lib.Tests; class CircleTests : BunitContext { [Fact] public void M() { Render<Counter>(); } }",
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want:  circleScope(),
		},
		{
			name:  "FileOfTopLevelStatements_Whole",
			extra: map[string]string{"cs/Lib/Program.cs": "Run();"},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Program.cs", File: "cs/Lib/Program.cs"}},
			want:  Scope{Whole: true, Fallback: "cs/Lib/Program.cs declares no type"},
		},
		{
			name: "InertSeedDroppedBesideRealOne",
			seeds: []planparser.Seed{
				{Ref: "docs/readme.md", File: "docs/readme.md"},
				{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"},
			},
			want: circleScope(),
		},
		{
			name:  "AllInertSeeds_EmptyScope",
			seeds: []planparser.Seed{{Ref: "docs/readme.md", File: "docs/readme.md"}},
			want:  Scope{},
		},
		{
			name: "BinAndObjAreNotScanned",
			extra: map[string]string{
				"cs/Lib.Tests/obj/Gen.cs":       "[TestFixture] class GenTests { [Test] void M() { new Circle(); } }",
				"cs/Lib.Tests/bin/Other.csproj": "<Project />",
			},
			seeds: []planparser.Seed{{Ref: "Circle", Names: []string{"Circle"}}},
			want:  circleScope(),
		},
		{
			name:  "NonInertJsonFile_Whole",
			seeds: []planparser.Seed{{Ref: "cs/appsettings.json", File: "cs/appsettings.json"}},
			want:  Scope{Whole: true, Fallback: "cs/appsettings.json is neither inert nor a .cs file"},
		},
		{
			name:  "DeletedCsFile_Whole",
			seeds: []planparser.Seed{{Ref: "cs/Lib/Gone.cs", File: "cs/Lib/Gone.cs"}},
			want:  Scope{Whole: true, Fallback: "cs/Lib/Gone.cs is absent from the working tree and names no type"},
		},
		{
			name:  "CsFileOutsideDir_Whole",
			seeds: []planparser.Seed{{Ref: "Outside.cs", File: "Outside.cs"}},
			want:  Scope{Whole: true, Fallback: "Outside.cs lies outside cs"},
		},
		{
			name:  "EmptySeed_Whole",
			seeds: []planparser.Seed{{Ref: "cs/Lib"}},
			want:  Scope{Whole: true, Fallback: "cs/Lib names neither a file nor a type"},
		},
		{
			name:  "UnreadableCsFile_Whole",
			extra: map[string]string{"cs/Lib/Locked.cs": "class Locked { }"},
			lock:  "cs/Lib/Locked.cs",
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want:  Scope{Whole: true, Fallback: "scan failed: open {worktree}/cs/Lib/Locked.cs: permission denied"},
		},
	}
	for _, tt := range tests {
		// A mode-0 file stays readable on Windows, so Windows generates no subtest for a lock row.
		if tt.lock != "" && runtime.GOOS == "windows" {
			continue
		}
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.lock != "" && os.Geteuid() == 0 {
				t.Skip("a mode-0 file stays readable to root")
			}
			files := csTree()
			for rel, content := range tt.extra {
				files[rel] = content
			}
			worktree := plankit.Repo(t, files)
			if tt.lock != "" {
				if err := os.Chmod(filepath.Join(worktree, filepath.FromSlash(tt.lock)), 0); err != nil {
					t.Fatalf("Chmod(%s) failed: %v", tt.lock, err)
				}
			}
			tt.want.Fallback = strings.ReplaceAll(tt.want.Fallback, "{worktree}", filepath.ToSlash(worktree))

			got, err := DeriveCards(context.Background(), worktree, treeDir, tt.seeds, isMarkdown)
			if err != nil {
				t.Fatalf("DeriveCards() error = %v; want nil", err)
			}
			got.Fallback = filepath.ToSlash(got.Fallback)
			if diff := cmp.Diff(tt.want, got, cmpopts.IgnoreUnexported(Project{})); diff != "" {
				t.Errorf("DeriveCards() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
