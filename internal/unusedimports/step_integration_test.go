// step_integration_test.go drives Step.Run over a real git repository and the real `dotnet format`.
// It covers the removal that is kept and carried, the one that is put back, and the cases that run no program.

package unusedimports_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gatecli"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/sourceformat"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/unusedimports"
)

// usingStringBuilder opens each C# file of the fixture: System.Text is used, and System.Net.Http is not.
const usingStringBuilder = "using System.Net.Http;\nusing System.Text;\n\n"

// csharpClass returns the source of a class that needs System.Text alone, opened by usings.
func csharpClass(name, usings string) string {
	return usings + "namespace Lib;\n\npublic class " + name + "\n{\n    public StringBuilder Text = new StringBuilder();\n}\n"
}

// newBranch returns a hub whose prime worktree's base commit holds one C# project with the file Old.cs.
// The branch's one commit adds New.cs and Kept.cs beside it; every C# file holds an unused using directive.
func newBranch(t *testing.T) (h *hubforge.Hub, base string) {
	t.Helper()
	version, err := execkit.Command("dotnet", "--version").Output()
	if err != nil {
		t.Fatalf("dotnet --version: %v", err)
	}
	major, _, _ := strings.Cut(strings.TrimSpace(string(version)), ".")
	h = hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	root := h.PrimeWorktree()
	plankit.WriteTree(t, root, map[string]string{
		"Lib/Lib.csproj": "<Project Sdk=\"Microsoft.NET.Sdk\">\n  <PropertyGroup>\n    <TargetFramework>net" + major + ".0</TargetFramework>\n  </PropertyGroup>\n</Project>\n",
		"Lib/Old.cs":     csharpClass("Old", usingStringBuilder),
		"Lib/.gitignore": "bin/\nobj/\n",
	})
	gitkit.Git(t, root, "add", "-A")
	gitkit.Git(t, root, "commit", "-q", "-m", "base")
	base = gitkit.RevParse(t, root, "HEAD")
	plankit.WriteTree(t, root, map[string]string{
		"Lib/New.cs":  csharpClass("New", usingStringBuilder),
		"Lib/Kept.cs": csharpClass("Kept", usingStringBuilder),
	})
	gitkit.Git(t, root, "add", "-A")
	gitkit.Git(t, root, "commit", "-q", "-m", "add New and Kept")
	return h, base
}

func TestStepRun(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	if _, err := exec.LookPath("dotnet"); err != nil {
		t.Skip("dotnet is not on PATH")
	}
	removed := csharpClass("New", "using System.Text;\n\n")
	unchanged := csharpClass("New", usingStringBuilder)
	// A build may touch a tracked file, which is no part of the removal.
	const touchOld = "printf '// touched by the build\\n' > Lib/Old.cs"

	tests := []struct {
		name string
		// buildCommand is the command of the dotnet build, empty for a hub that declares none.
		buildCommand string
		// tierBuild is the command of a dotnet tier's own build, empty for a hub with no such tier.
		tierBuild string
		// edit leaves an uncommitted edit in the worktree before the run.
		edit       bool
		wantBuilds int
		wantNew    string
		wantCommit bool
		// wantNote is held by the one note the run answers, empty for a run with none.
		wantNote string
	}{
		{name: "ARemovalThatBuilds_IsCommittedAndCarriesThePass", buildCommand: touchOld, wantBuilds: 1, wantNew: removed, wantCommit: true},
		{name: "ARemovalThatDoesNotBuild_IsPutBackWithANote", buildCommand: touchOld + "; exit 1", wantBuilds: 1, wantNew: unchanged, wantNote: "Lib/New.cs were put back, since the worktree was not built without them: gate.languages.dotnet.build exited 1"},
		{name: "ARemovalATiersOwnBuildRefuses_IsPutBackWithANoteNamingIt", buildCommand: touchOld, tierBuild: "exit 1", wantBuilds: 2, wantNew: unchanged, wantNote: "gate.tiers.tier1.build exited 1"},
		{name: "AHubWithNoBuild_RemovesNothing", wantNew: unchanged, wantNote: "the hub declares no gate.languages.dotnet.build"},
		{name: "ADirtyWorktree_IsLeftAlone", buildCommand: touchOld, edit: true, wantNew: unchanged},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, base := newBranch(t)
			root := h.PrimeWorktree()
			head, tree := gitkit.RevParse(t, root, "HEAD"), gitkit.RevParse(t, root, "HEAD^{tree}")
			if tt.edit {
				plankit.WriteTree(t, root, map[string]string{"notes.txt": "x\n"})
			}
			status := gitkit.GitStatusPorcelain(t, root)
			builds := 0
			cfg := gateslot.Config{Slots: 1, Scoper: "dotnet", Build: gateslot.BuildStep{Command: tt.buildCommand, TimeoutMin: 1, Language: "dotnet"}}
			if tt.tierBuild != "" {
				cfg.Tiers = map[string]gateslot.Tier{"tier1": {Build: gateslot.BuildStep{Command: tt.tierBuild, TimeoutMin: 1, Tier: "tier1"}}}
			}
			step := unusedimports.Step{
				Root: root, GateDir: t.TempDir(), Languages: langtable.Shipped(),
				Leave:  func(file string) bool { return file == "Lib/Kept.cs" },
				Builds: cfg.LanguageBuilds,
				Build: func(ctx context.Context, step gateslot.BuildStep, out io.Writer) error {
					builds++
					return gatecli.BuildWorktree(ctx, h.Location, cfg, step, "test build", out)
				},
			}

			notes, err := step.Run(context.Background(), base)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}

			if (tt.wantNote == "") != (len(notes) == 0) || len(notes) > 1 || !strings.Contains(strings.Join(notes, ""), tt.wantNote) {
				t.Errorf("Run() notes = %q; want one holding %q, or none for an empty one", notes, tt.wantNote)
			}
			if builds != tt.wantBuilds {
				t.Errorf("the build ran %d times; want %d", builds, tt.wantBuilds)
			}
			for file, want := range map[string]string{
				"Lib/New.cs": tt.wantNew, "Lib/Kept.cs": csharpClass("Kept", usingStringBuilder), "Lib/Old.cs": csharpClass("Old", usingStringBuilder),
			} {
				if got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file))); err != nil || string(got) != want {
					t.Errorf("%s = %q, %v; want %q", file, got, err, want)
				}
			}
			if got := gitkit.GitStatusPorcelain(t, root); got != status {
				t.Errorf("git status after Run = %q; want it as before, %q", got, status)
			}
			if !tt.wantCommit {
				if got := gitkit.RevParse(t, root, "HEAD"); got != head {
					t.Errorf("HEAD = %q; want it unmoved at %q", got, head)
				}
				return
			}
			if subject := strings.TrimSpace(gitkit.Git(t, root, "log", "-1", "--format=%s")); subject != unusedimports.CommitMessage {
				t.Errorf("HEAD's subject = %q; want %q", subject, unusedimports.CommitMessage)
			}
			if got := sourceformat.TreesFormattedInto(step.GateDir, gitkit.RevParse(t, root, "HEAD^{tree}")); !slices.Equal(got, []string{tree}) {
				t.Errorf("TreesFormattedInto(HEAD's tree) = %v; want the tree before the removal, [%s]", got, tree)
			}
		})
	}
}
